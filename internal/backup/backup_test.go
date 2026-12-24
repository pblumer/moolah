package backup

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

// memory is a Store; how the real one behaves is tested with it in
// internal/storage/sqlite.
type memory struct {
	r      *Record
	events []string
}

var errOther = errors.New("not the administrator")

func (m *memory) Backups(context.Context) (*Record, error) {
	if m.r == nil {
		return nil, nil
	}
	c := *m.r
	c.Files = slices.Clone(c.Files)
	return &c, nil
}

func (m *memory) BackupsFor(ctx context.Context, person string) (*Record, error) {
	if person != "anna" {
		return nil, errOther
	}
	return m.Backups(ctx)
}

func (m *memory) SaveBackupPlan(_ context.Context, person string, p Plan) error {
	if m.r == nil {
		m.r = &Record{}
	}
	if m.r.Folder != p.Folder {
		m.r.Succeeded = time.Time{}
	}
	m.r.Plan, m.r.Failed, m.r.Failure = p, time.Time{}, ""
	return nil
}

func (m *memory) StartBackup(_ context.Context, f File) error {
	m.r.Files = append(m.r.Files, f)
	return nil
}

func (m *memory) FinishBackup(_ context.Context, person string, f File) error {
	for i := range m.r.Files {
		if m.r.Files[i].path() == f.path() {
			m.r.Files[i] = f
			m.r.Succeeded, m.r.Failed, m.r.Failure = f.Made, time.Time{}, ""
			m.events = append(m.events, person+" made")
			return nil
		}
	}
	return errors.New("not started")
}

func (m *memory) FailBackup(_ context.Context, person string, at time.Time, why Reason) error {
	if m.r.Failure != why {
		m.r.Failed, m.r.Failure = at, why
		m.events = append(m.events, person+" "+string(why))
	}
	return nil
}

func (m *memory) ForgetBackup(_ context.Context, f File) error {
	m.r.Files = slices.DeleteFunc(m.r.Files, func(o File) bool { return o.path() == f.path() })
	return nil
}

// bench is a service with a clock that the test sets.
type bench struct {
	*Service
	*memory
	t      *testing.T
	clock  time.Time
	folder string
	fail   error // of the next backups
}

func newBench(t *testing.T) *bench {
	b := &bench{t: t, memory: &memory{}, clock: time.Date(2026, 1, 1, 19, 0, 0, 0, time.UTC), folder: t.TempDir()}
	b.Service = NewService(b.memory, t.TempDir(), func(_ context.Context, path string) error {
		if b.fail != nil {
			return b.fail
		}
		return os.WriteFile(path, []byte(path), 0o600)
	})
	b.now = func() time.Time { return b.clock }
	return b
}

func (b *bench) plan(days, keep int) {
	b.t.Helper()
	if err := b.Save(b.t.Context(), "anna", Plan{b.folder, days, keep}); err != nil {
		b.t.Fatal(err)
	}
}

// names lists the days of the backups in the folder, and other files.
func (b *bench) names() string {
	b.t.Helper()
	entries, err := os.ReadDir(b.folder)
	if err != nil {
		b.t.Fatal(err)
	}
	var out []string
	for _, e := range entries {
		name := e.Name()
		if strings.HasPrefix(name, "moolah-202601") && strings.HasSuffix(name, ".backup") {
			name = name[13:15]
		}
		out = append(out, name)
	}
	return strings.Join(out, " ")
}

func (b *bench) status() Status {
	b.t.Helper()
	s, err := b.Status(b.t.Context(), "anna")
	if err != nil {
		b.t.Fatal(err)
	}
	return s
}

const day = 24 * time.Hour

func TestSchedule(t *testing.T) {
	t.Parallel()
	b := newBench(t)
	if !b.regular(t.Context()) || b.names() != "" || b.status().Record != nil {
		t.Fatal("a backup without a plan")
	}
	b.plan(1, 3)
	// A photo and a backup of somebody else, older than all of ours.
	for _, name := range []string{"moolah-20250101T000000.000Z.backup", "photo.jpg"} {
		if err := os.WriteFile(filepath.Join(b.folder, name), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	const foreign = "moolah-20250101T000000.000Z.backup "
	for i, c := range []struct {
		after time.Duration
		want  string
	}{
		{0, "01"},                 // the first one at once
		{10 * time.Hour, "01"},    // not due yet
		{13 * time.Hour, "01 02"}, // a bit earlier than yesterday
		{day, "01 02 03"},
		{day, "02 03 04"},       // three are kept
		{5 * day, "03 04 09"},   // the program was not running
		{time.Hour, "03 04 09"}, // not due
	} {
		b.clock = b.clock.Add(c.after)
		if !b.regular(t.Context()) {
			t.Fatal(i, "failed")
		}
		if got := b.names(); got != foreign+c.want+" photo.jpg" {
			t.Errorf("%d: %q, want %q", i, got, c.want)
		}
	}

	// The clock was wrong and is set back. The new backup stays, although it
	// looks like the oldest.
	b.clock = b.clock.Add(-40 * day)
	b.regular(t.Context())
	if s := b.status(); len(s.Files) != 3 || !s.Files[2].exists() || s.Succeeded != b.clock {
		t.Error(s.Record)
	}

	b = newBench(t)
	b.plan(0, 3)
	if !b.regular(t.Context()) || b.names() != "" || !b.status().Next.IsZero() {
		t.Error("a regular backup although nobody wants them")
	}
}

func TestStatus(t *testing.T) {
	t.Parallel()
	b := newBench(t)
	b.plan(7, 2)
	b.regular(t.Context())
	made := b.clock
	if s := b.status(); s.Overdue || s.Succeeded != made || s.Next != made.Add(7*day) || len(s.Files) != 1 || !s.SameDisk {
		t.Errorf("%+v", s)
	}
	b.clock = made.Add(7*day + patience)
	if s := b.status(); s.Overdue || s.Next != b.clock {
		t.Errorf("%+v", s)
	}
	b.clock = b.clock.Add(time.Second)
	if s := b.status(); !s.Overdue {
		t.Errorf("%+v", s)
	}
	b.fail = fmt.Errorf("write: %w", errDiskFull)
	if b.regular(t.Context()) {
		t.Error("the failure is not noticed")
	}
	first := b.clock
	b.clock = b.clock.Add(2 * time.Hour)
	b.regular(t.Context())
	if s := b.status(); s.Failure != Full || s.Failed != first || s.Succeeded != made || len(s.Files) != 1 {
		t.Errorf("%+v", s.Record)
	}
	b.fail = nil
	b.regular(t.Context())
	if s := b.status(); s.Failure != "" || s.Overdue || len(s.Files) != 2 {
		t.Errorf("%+v", s.Record)
	}
	if want := []string{" made", " disk_full", " made"}; !slices.Equal(b.events, want) {
		t.Errorf("%q", b.events)
	}
	if _, err := b.Status(t.Context(), "bea"); !errors.Is(err, errOther) {
		t.Error(err)
	}
}

// TestFailuresKeepBackups checks that nothing is removed unless there is a
// new, good backup.
func TestFailuresKeepBackups(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		change func(b *bench)
		want   Reason
	}{
		"disk full":   {func(b *bench) { b.fail = &os.PathError{Op: "write", Err: errDiskFull} }, Full},
		"no room":     {func(b *bench) { b.fail = ErrFull }, Full},
		"damaged":     {func(b *bench) { b.fail = ErrDamaged }, Damaged},
		"refused":     {func(b *bench) { b.fail = os.ErrPermission }, Refused},
		"read-only":   {func(b *bench) { b.fail = &os.PathError{Op: "open", Err: errWriteProtected} }, Refused},
		"other":       {func(b *bench) { b.fail = errors.New("x") }, Unknown},
		"interrupted": {func(b *bench) { b.fail = context.Canceled }, ""},
	} {
		b := newBench(t)
		b.plan(1, 2)
		for range 2 {
			b.regular(t.Context())
			b.clock = b.clock.Add(day)
		}
		c.change(b)
		ctx, cancel := context.WithCancel(t.Context())
		if c.want == "" {
			cancel()
		}
		for range 5 {
			_ = b.one(ctx, "")
			b.clock = b.clock.Add(day)
		}
		cancel()
		if got := b.names(); got != "01 02" || b.r.Failure != c.want {
			t.Errorf("%s: %q %q", name, got, b.r.Failure)
		}
	}
}

// TestLostFolder unplugs the disk with the backups.
func TestLostFolder(t *testing.T) {
	t.Parallel()
	b := newBench(t)
	b.plan(1, 2)
	b.regular(t.Context())
	away := b.folder + "-away"
	if err := os.Rename(b.folder, away); err != nil {
		t.Fatal(err)
	}
	b.clock = b.clock.Add(day)
	b.regular(t.Context())
	if b.r.Failure != Missing {
		t.Error(b.r.Failure)
	}
	// The place for the disk is still there, but empty.
	if err := os.Mkdir(b.folder, 0o700); err != nil {
		t.Fatal(err)
	}
	b.regular(t.Context())
	if b.r.Failure != Other || b.names() != "" {
		t.Error(b.r.Failure, b.names())
	}
	if err := errors.Join(os.Remove(b.folder), os.Rename(away, b.folder)); err != nil {
		t.Fatal(err)
	}
	b.regular(t.Context())
	if b.r.Failure != "" || b.names() != "01 02" {
		t.Error(b.r.Failure, b.names())
	}

	// Somebody cleared the folder and confirms it.
	for _, f := range b.r.Files {
		if err := os.Remove(f.path()); err != nil {
			t.Fatal(err)
		}
	}
	b.clock = b.clock.Add(day)
	b.regular(t.Context())
	if b.r.Failure != Other {
		t.Error(b.r.Failure)
	}
	b.plan(1, 2)
	b.regular(t.Context())
	if b.r.Failure != "" || b.names() != "03" {
		t.Error(b.r.Failure, b.names())
	}
}

// TestForeignFiles replaces, moves and links files that the program would
// otherwise remove.
func TestForeignFiles(t *testing.T) {
	t.Parallel()
	b := newBench(t)
	b.plan(1, 3)
	for range 3 {
		b.regular(t.Context())
		b.clock = b.clock.Add(day)
	}
	replaced, moved := b.r.Files[0].path(), b.r.Files[1].path()
	if err := os.WriteFile(replaced, []byte("something else"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(moved, filepath.Join(b.folder, "mine")); err != nil {
		t.Fatal(err)
	}
	b.plan(1, 1)
	b.regular(t.Context())
	if got := b.names(); got != "mine 01 04" {
		t.Error(got)
	}
	if len(b.r.Files) != 1 {
		t.Error(b.r.Files)
	}

	// Files in an earlier folder stay, and count again when it comes back.
	first := b.folder
	b.folder = t.TempDir()
	b.plan(1, 1)
	b.regular(t.Context())
	if got := b.names(); got != "04" || len(b.r.Files) != 2 || len(b.status().Files) != 1 {
		t.Error(got, b.r.Files)
	}
	b.folder = first
	if got := b.names(); got != "mine 01 04" {
		t.Error(got)
	}
}

// TestInterrupted starts with what a program leaves behind that was killed.
func TestInterrupted(t *testing.T) {
	t.Parallel()
	b := newBench(t)
	b.plan(1, 5)
	half := File{Folder: b.folder, Name: "moolah-20260101T000000.000Z.backup", Started: b.clock}
	whole := File{Folder: b.folder, Name: "moolah-20260102T000000.000Z.backup", Started: b.clock}
	b.r.Files = []File{half, whole}
	for _, path := range []string{half.path() + ".partial", whole.path()} {
		if err := os.WriteFile(path, []byte("abc"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	b.clock = b.clock.Add(3 * day)
	if !b.regular(t.Context()) || b.names() != "02 04" || len(b.r.Files) != 2 || b.r.Files[0].Size != 3 {
		t.Error(b.names(), b.r.Files)
	}
}

func TestSave(t *testing.T) {
	t.Parallel()
	b := newBench(t)
	file := filepath.Join(b.folder, "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	below := filepath.Join(b.data, "backups")
	if err := os.Mkdir(below, 0o700); err != nil {
		t.Fatal(err)
	}
	cases := map[string]struct {
		Plan
		want error
	}{
		"interval": {Plan{b.folder, 2, 3}, ErrInvalid}, "none": {Plan{b.folder, 1, 0}, ErrInvalid}, "too many": {Plan{b.folder, 1, 366}, ErrInvalid},
		"empty": {Plan{"", 1, 3}, ErrPath}, "relative": {Plan{"backups", 1, 3}, ErrPath}, "home": {Plan{"~/backups", 1, 3}, ErrPath},
		"zero": {Plan{b.folder + "\x00", 1, 3}, ErrInvalid}, "missing": {Plan{filepath.Join(b.folder, "x"), 1, 3}, ErrMissing},
		"file": {Plan{file, 1, 3}, ErrMissing}, "data": {Plan{b.data, 1, 3}, ErrInside}, "below the data": {Plan{below, 1, 3}, ErrInside},
	}
	link := filepath.Join(b.folder, "link")
	if os.Symlink(below, link) == nil { // Windows may not allow this
		cases["link to the data"] = struct {
			Plan
			want error
		}{Plan{link, 1, 3}, ErrInside}
	}
	if locked := t.TempDir(); os.Chmod(locked, 0o500) == nil {
		if f, err := os.Create(filepath.Join(locked, "x")); err == nil { // Windows, or root
			_ = f.Close()
		} else {
			cases["read-only"] = struct {
				Plan
				want error
			}{Plan{locked, 1, 3}, ErrRefused}
		}
	}
	for name, c := range cases {
		if err := b.Save(t.Context(), "anna", c.Plan); !errors.Is(err, c.want) || b.r != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	if err := b.Save(t.Context(), "bea", Plan{b.folder, 1, 3}); !errors.Is(err, errOther) {
		t.Error(err)
	}
	if err := b.Save(t.Context(), "anna", Plan{" " + b.folder + string(filepath.Separator), 1, 3}); err != nil || b.r.Folder != b.folder {
		t.Error(err, b.r)
	}
	entries, _ := os.ReadDir(b.data)
	if left := b.names(); strings.Contains(left, "test") || len(entries) != 1 {
		t.Error("left behind:", left, entries)
	}
}

// TestRun lets the service run by itself and asks for backups.
func TestRun(t *testing.T) {
	t.Parallel()
	b := newBench(t)
	entered, proceed := make(chan struct{}), make(chan struct{})
	b.write = func(_ context.Context, path string) error {
		entered <- struct{}{}
		<-proceed
		return os.WriteFile(path, nil, 0o600)
	}
	if err := b.Start(t.Context(), "anna"); !errors.Is(err, ErrNoPlan) {
		t.Fatal(err)
	}
	b.plan(0, 3)
	if err := b.Start(t.Context(), "bea"); !errors.Is(err, errOther) {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	ended := make(chan struct{})
	go func() { b.Run(ctx); close(ended) }()
	if err := b.Start(t.Context(), "anna"); err != nil {
		t.Fatal(err)
	}
	<-entered
	if err := b.Start(t.Context(), "anna"); !errors.Is(err, ErrRunning) {
		t.Error(err)
	}
	if !b.running.Load() {
		t.Error("not running")
	}
	proceed <- struct{}{}
	for b.running.Load() {
		time.Sleep(time.Millisecond)
	}
	cancel()
	<-ended
	if got := b.names(); got != "01" || !reflect.DeepEqual(b.events, []string{"anna made"}) {
		t.Error(got, b.events)
	}
}

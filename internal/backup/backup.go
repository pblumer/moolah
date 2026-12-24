// Package backup makes regular backups while the program runs, keeps as many
// as the administrator wants and says when one is missing. How a backup is
// written and verified is the business of package instance.
package backup

import (
	"context"
	"errors"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/pblumer/moolah/internal/branding"
)

const (
	// slack lets somebody who opens the program at about the same time every
	// day have a backup every day.
	slack = 4 * time.Hour
	// patience is how late a backup may be before the administrator sees it.
	patience = time.Hour
	// retry is the time between two attempts that fail.
	retry = time.Hour
	// pause is how often the clock is read. A timer for the next backup would
	// stand still while the computer sleeps.
	pause = time.Minute

	maxKeep = 365
	maxPath = 4096
)

// Intervals are the possible numbers of days between backups. With 0 there is
// one only when somebody asks for it.
var Intervals = []int{0, 1, 7, 30}

var (
	ErrInvalid = errors.New("the interval or number of backups is not possible")
	ErrRunning = errors.New("a backup is already running")
	ErrNoPlan  = errors.New("no folder for backups was chosen")
	ErrInside  = errors.New("the folder for backups is inside the data directory")
	ErrPath    = errors.New("the folder for backups needs its whole path")

	// These are reasons why a backup failed.
	ErrMissing = errors.New("the folder for backups does not exist")
	ErrRefused = errors.New("the folder for backups cannot be written to")
	ErrOther   = errors.New("none of the earlier backups is in the folder")
	ErrFull    = errors.New("the disk is full")
	ErrDamaged = errors.New("the data is damaged")
)

// Reason is the stored form of why a backup failed.
type Reason string

const (
	Missing Reason = "folder_missing"
	Refused Reason = "folder_refused"
	Other   Reason = "folder_other"
	Full    Reason = "disk_full"
	Damaged Reason = "data_damaged"
	Unknown Reason = "unknown"
)

func reasonOf(err error) Reason {
	switch {
	case errors.Is(err, ErrMissing):
		return Missing
	case errors.Is(err, ErrFull), diskFull(err):
		return Full
	case errors.Is(err, ErrDamaged):
		return Damaged
	case errors.Is(err, ErrOther):
		return Other
	case errors.Is(err, ErrRefused), errors.Is(err, fs.ErrPermission), errors.Is(err, syscall.EROFS):
		return Refused
	}
	return Unknown
}

// Plan is what the administrator chose.
type Plan struct {
	Folder string
	Days   int
	Keep   int
}

// File is a backup this instance wrote.
type File struct {
	Folder, Name string
	Started      time.Time
	Made         time.Time // zero while it is not finished
	Size         int64
}

func (f File) path() string { return filepath.Join(f.Folder, f.Name) }

// Record is what is stored about backups.
type Record struct {
	Plan
	Succeeded time.Time // zero if never in this folder
	Failed    time.Time // since when it fails; zero if the last one succeeded
	Failure   Reason
	Files     []File // of all folders, oldest first
}

// Store keeps the record. Methods with a person need the administrator;
// without one, the program itself acts.
type Store interface {
	// Backups returns nil if no folder was chosen.
	Backups(ctx context.Context) (*Record, error)
	BackupsFor(ctx context.Context, person string) (*Record, error)
	SaveBackupPlan(ctx context.Context, person string, p Plan) error
	StartBackup(ctx context.Context, f File) error
	FinishBackup(ctx context.Context, person string, f File) error
	FailBackup(ctx context.Context, person string, at time.Time, why Reason) error
	ForgetBackup(ctx context.Context, f File) error
}

// Service makes the backups of one instance, one at a time.
type Service struct {
	store   Store
	write   func(ctx context.Context, path string) error
	data    string // the data directory
	now     func() time.Time
	running atomic.Bool
	asked   chan string   // the person who wants a backup now
	changed chan struct{} // the plan is another one
}

// NewService uses write to make and verify one backup in a new file.
func NewService(store Store, dataDirectory string, write func(ctx context.Context, path string) error) *Service {
	return &Service{store: store, write: write, data: dataDirectory, now: time.Now,
		asked: make(chan string, 1), changed: make(chan struct{}, 1)}
}

// Status is what the administrator sees.
type Status struct {
	*Record // nil if no folder was chosen; Files are those in the folder
	Running bool
	Next    time.Time // at the latest; zero without regular backups
	Overdue bool
	// SameDisk is true if the folder is known to be on the disk of the data.
	SameDisk bool
}

// Status tells the administrator how the backups are.
func (s *Service) Status(ctx context.Context, person string) (Status, error) {
	running := s.running.Load() // before reading, so that a finished one is seen
	r, err := s.store.BackupsFor(ctx, person)
	if err != nil || r == nil {
		return Status{}, err
	}
	r.Files = slices.DeleteFunc(r.Files, func(f File) bool { return f.Folder != r.Folder || f.Made.IsZero() })
	out := Status{Record: r, Running: running, SameDisk: sameDisk(r.Folder, s.data)}
	if r.Days > 0 {
		now := s.now()
		out.Next = now
		if !r.due(now) {
			out.Next = r.Succeeded.Add(r.interval())
		}
		out.Overdue = !running && !r.Succeeded.IsZero() && now.Sub(r.Succeeded) > r.interval()+patience
	}
	return out, nil
}

func (p Plan) interval() time.Duration { return time.Duration(p.Days) * 24 * time.Hour }

func (r *Record) due(now time.Time) bool {
	if r.Days == 0 {
		return false
	}
	since := now.Sub(r.Succeeded)
	// The last one can lie in the future if the clock was wrong.
	return since >= r.interval()-slack || since < -slack
}

// Save chooses the folder, the interval and how many to keep. If regular
// backups are wanted and none is in the folder yet, the first one follows at
// once.
func (s *Service) Save(ctx context.Context, person string, p Plan) error {
	known, err := s.store.BackupsFor(ctx, person)
	if err != nil {
		return err
	}
	if !slices.Contains(Intervals, p.Days) || p.Keep < 1 || p.Keep > maxKeep || len(p.Folder) > maxPath || strings.ContainsRune(p.Folder, 0) {
		return ErrInvalid
	}
	p.Folder = strings.TrimSpace(p.Folder)
	if !filepath.IsAbs(p.Folder) {
		return ErrPath
	}
	p.Folder = filepath.Clean(p.Folder)
	if err := checkFolder(p.Folder); err != nil {
		return err
	}
	if inside(p.Folder, s.data) {
		return ErrInside
	}
	if err := s.store.SaveBackupPlan(ctx, person, p); err != nil {
		return err
	}
	// Somebody who chooses the folder again knows what is in it.
	if known != nil {
		for _, f := range known.Files {
			if f.Folder == p.Folder && !f.Made.IsZero() && !f.exists() {
				if err := s.store.ForgetBackup(ctx, f); err != nil {
					return err
				}
			}
		}
	}
	select {
	case s.changed <- struct{}{}:
	default:
	}
	return nil
}

// checkFolder writes a file to find out whether that is possible.
func checkFolder(folder string) error {
	if err := folderExists(folder); err != nil {
		return err
	}
	f, err := os.CreateTemp(folder, "."+branding.Command+"-test-*")
	if err != nil {
		return errors.Join(ErrRefused, err)
	}
	return errors.Join(f.Close(), os.Remove(f.Name()))
}

func folderExists(folder string) error {
	info, err := os.Stat(folder)
	switch {
	case errors.Is(err, fs.ErrPermission):
		return errors.Join(ErrRefused, err)
	case err != nil:
		return errors.Join(ErrMissing, err)
	case !info.IsDir():
		return ErrMissing
	}
	return nil
}

// inside compares the folders themselves, so that links do not hide one.
func inside(folder, data string) bool {
	parent, err := os.Stat(data)
	if err != nil {
		return false
	}
	if real, err := filepath.EvalSymlinks(folder); err == nil {
		folder = real
	}
	for {
		if info, err := os.Stat(folder); err == nil && os.SameFile(info, parent) {
			return true
		}
		up := filepath.Dir(folder)
		if up == folder {
			return false
		}
		folder = up
	}
}

// Start asks for a backup now and does not wait for it: on a slow disk it
// takes longer than a request may. Status tells how it went.
func (s *Service) Start(ctx context.Context, person string) error {
	r, err := s.store.BackupsFor(ctx, person)
	if err != nil {
		return err
	}
	if r == nil {
		return ErrNoPlan
	}
	if !s.running.CompareAndSwap(false, true) {
		return ErrRunning
	}
	s.asked <- person // has room, because running was false
	return nil
}

// Run makes the backups until ctx ends, which also interrupts a running one.
func (s *Service) Run(ctx context.Context) {
	ticker := time.NewTicker(pause)
	defer ticker.Stop()
	var failed time.Time
	for {
		if at := s.now(); at.Sub(failed.Round(0)) >= retry || at.Before(failed.Round(0)) {
			failed = time.Time{}
		}
		if failed.IsZero() && !s.regular(ctx) {
			failed = s.now()
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		case <-s.changed:
			failed = time.Time{}
		case person := <-s.asked:
			s.report(ctx, s.one(ctx, person))
			s.running.Store(false)
		}
	}
}

// regular makes a backup if one is due, and returns false if that failed.
func (s *Service) regular(ctx context.Context) bool {
	r, err := s.store.Backups(ctx)
	if err != nil {
		return s.report(ctx, err)
	}
	if r == nil || !r.due(s.now()) || !s.running.CompareAndSwap(false, true) {
		return true
	}
	defer s.running.Store(false)
	err = s.one(ctx, "")
	// Looking for a disk that comes and goes costs nothing, so there is no
	// need to wait, nor to say every minute that it is not there.
	if why := reasonOf(err); err != nil && (why == Missing || why == Other) {
		if r.Failure != why {
			s.report(ctx, err)
		}
		return true
	}
	return s.report(ctx, err)
}

// report writes down what went wrong for whoever started the program.
func (s *Service) report(ctx context.Context, err error) bool {
	if err != nil && ctx.Err() == nil { // else the program ends, which is no failure
		log.Printf("backup: %s", strings.ReplaceAll(err.Error(), "\n", ": "))
	}
	return err == nil
}

// one makes a backup and records how it went.
func (s *Service) one(ctx context.Context, person string) error {
	err := s.make(ctx, person)
	if err == nil || ctx.Err() != nil { // the program ends; the next start tries again
		return errors.Join(err, ctx.Err())
	}
	return errors.Join(err, s.store.FailBackup(ctx, person, s.now(), reasonOf(err)))
}

func (s *Service) make(ctx context.Context, person string) error {
	r, err := s.store.Backups(ctx)
	if err != nil {
		return err
	}
	if r == nil {
		return ErrNoPlan
	}
	if err := folderExists(r.Folder); err != nil {
		return err
	}
	earlier, err := s.settle(ctx, r)
	if err != nil {
		return err
	}
	at := s.now().UTC()
	f := File{Folder: r.Folder, Name: branding.Command + "-" + at.Format("20060102T150405.000Z") + ".backup", Started: at}
	if err := s.store.StartBackup(ctx, f); err != nil {
		return err
	}
	if err := s.write(ctx, f.path()); err != nil {
		if ctx.Err() == nil {
			err = errors.Join(err, s.store.ForgetBackup(ctx, f))
		}
		return err
	}
	info, err := os.Lstat(f.path())
	if err != nil {
		return err
	}
	f.Made, f.Size = s.now(), info.Size()
	if err := s.store.FinishBackup(ctx, person, f); err != nil {
		return err
	}
	s.thin(ctx, earlier, r.Keep-1)
	return nil
}

// settle finds out which of the own backups are in the folder, oldest first,
// and clears up what an interrupted one left behind.
func (s *Service) settle(ctx context.Context, r *Record) ([]File, error) {
	var here, gone []File
	for _, f := range r.Files {
		switch {
		case f.Folder != r.Folder:
		case !f.Made.IsZero() && f.exists():
			here = append(here, f)
		case !f.Made.IsZero():
			gone = append(gone, f)
		default:
			// It gets its name only after it was verified.
			if info, err := os.Lstat(f.path()); err == nil && info.Mode().IsRegular() {
				f.Made, f.Size = info.ModTime(), info.Size()
				if err := s.store.FinishBackup(ctx, "", f); err != nil {
					return nil, err
				}
				here = append(here, f)
				continue
			}
			if err := os.Remove(f.path() + ".partial"); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return nil, err
			}
			if err := s.store.ForgetBackup(ctx, f); err != nil {
				return nil, err
			}
		}
	}
	// The place where a disk belongs can exist without the disk.
	if len(gone) > 0 && len(here) == 0 {
		return nil, ErrOther
	}
	for _, f := range gone {
		if err := s.store.ForgetBackup(ctx, f); err != nil {
			return nil, err
		}
	}
	return here, nil
}

// exists reports whether the file is still the one that was written. If
// somebody put another one there, it is not ours any more.
func (f File) exists() bool {
	info, err := os.Lstat(f.path())
	return err == nil && info.Mode().IsRegular() && info.Size() == f.Size
}

// thin removes the oldest files until as many as wanted are left. The new
// backup is good in any case, so a file that cannot be removed waits for the
// next time.
func (s *Service) thin(ctx context.Context, files []File, keep int) {
	for _, f := range files[:max(0, len(files)-keep)] {
		if !f.exists() {
			continue
		}
		if err := os.Remove(f.path()); err != nil {
			s.report(ctx, err)
			continue
		}
		s.report(ctx, s.store.ForgetBackup(ctx, f))
	}
}

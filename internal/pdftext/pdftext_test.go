package pdftext

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestMain(m *testing.M) {
	if len(os.Args) == 2 && os.Args[1] == command && len(os.Getenv("PATH")+os.Getenv("HOME")+os.Getenv("USERPROFILE")) > 0 {
		panic("the environment was passed on")
	}
	RunIfAsked()
	// Otherwise the race detector waits a second at the end of each process.
	environment = append(environment, "GORACE=atexit_sleep_ms=0")
	os.Exit(m.Run())
}

const dir = "../../testdata/pdf/"

func file(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(dir + name)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func texts(d Document) (lines []string) {
	for _, p := range d.Pages {
		for _, l := range p.Lines {
			var cells []string
			for _, c := range l.Cells() {
				cells = append(cells, c.Text)
			}
			lines = append(lines, strings.Join(cells, "|"))
		}
	}
	return lines
}

// wanted are the rows that generate.py wrote down without this program.
func wanted(t *testing.T) (lines []string) {
	t.Helper()
	var rows [][]string
	if err := json.Unmarshal(file(t, "expected.json"), &rows); err != nil {
		t.Fatal(err)
	}
	for _, row := range rows {
		lines = append(lines, strings.Join(slices.DeleteFunc(row, func(c string) bool { return c == "" }), "|"))
	}
	return lines
}

func missing(want, got []string) (n int) {
	for _, w := range want {
		if !slices.Contains(got, w) {
			n++
		}
	}
	return n
}

func TestRead(t *testing.T) {
	want := wanted(t)
	for _, name := range []string{"browser", "ghostscript", "objectstreams", "restricted", "rotated", "standardfont"} {
		d, err := Read(t.Context(), file(t, name+".pdf"))
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if n := missing(want, texts(d)); n > 0 {
			t.Errorf("%s: %d rows are missing: %q", name, n, texts(d))
		}
		if p := d.Pages[0]; p.Width < 590 || p.Width > 615 || p.Height < 780 || p.Height > 845 {
			t.Errorf("%s: %v x %v", name, p.Width, p.Height)
		}
	}
}

func TestParts(t *testing.T) {
	for name, want := range map[string][]string{
		"forms":  {"Page 10.00", "Form 20.00", "Inner 30.00"},
		"hidden": {"Shown 10.00"},
		"white":  {"Shown 10.00", "White 99.00", "Outside 99.00"}, // a known limit
	} {
		d, err := Read(t.Context(), file(t, name+".pdf"))
		if err != nil || !slices.Equal(texts(d), want) {
			t.Errorf("%s: %q %v", name, texts(d), err)
		}
	}
}

// turned writes a page with a line in each of the given directions.
func turned(matrices ...string) []byte {
	content := ""
	for i, m := range matrices {
		content += "BT /F 10 Tf " + m + " Tm (Line " + strconv.Itoa(i) + ") Tj ET\n"
	}
	return document("<</Type/Page/Parent 2 0 R/MediaBox[10 20 210 320]/Contents 4 0 R/Resources<</Font<</F 5 0 R>>>>>>",
		"<</Length "+strconv.Itoa(len(content))+">>\nstream\n"+content+"\nendstream", "<</Type/Font/Subtype/Type1/BaseFont/Helvetica>>")
}

// document numbers the objects from 3, the only page.
func document(objects ...string) []byte {
	var b strings.Builder
	b.WriteString("%PDF-1.7\n")
	var at []int
	for i, o := range append([]string{"<</Type/Catalog/Pages 2 0 R>>", "<</Type/Pages/Kids[3 0 R]/Count 1>>"}, objects...) {
		at = append(at, b.Len())
		b.WriteString(strconv.Itoa(i+1) + " 0 obj\n" + o + "\nendobj\n")
	}
	start := b.Len()
	b.WriteString("xref\n0 " + strconv.Itoa(len(at)+1) + "\n0000000000 65535 f \n")
	for _, n := range at {
		s := strconv.Itoa(n)
		b.WriteString(strings.Repeat("0", 10-len(s)) + s + " 00000 n \n")
	}
	b.WriteString("trailer\n<</Size " + strconv.Itoa(len(at)+1) + "/Root 1 0 R>>\nstartxref\n" + strconv.Itoa(start) + "\n%%EOF\n")
	return []byte(b.String())
}

func TestTurned(t *testing.T) {
	for _, c := range []struct {
		name, matrix string
		x, y, width  float64
	}{
		{"upright", "1 0 0 1 60 100", 50, 80, 200},
		{"left", "0 1 -1 0 60 100", 80, 150, 300},
		{"upside down", "-1 0 0 -1 60 100", 150, 220, 200},
		{"right", "0 -1 1 0 60 100", 220, 50, 300},
	} {
		d, err := Read(t.Context(), turned(c.matrix))
		if err != nil || len(d.Pages[0].Lines) != 1 {
			t.Errorf("%s: %v %v", c.name, d, err)
			continue
		}
		p := d.Pages[0]
		l := p.Lines[0]
		if l.Cells()[0].Text != "Line 0" || l.Cells()[0].X0 != c.x || l.Y != c.y || p.Width != c.width || d.Turned != 0 {
			t.Errorf("%s: %+v", c.name, d)
		}
	}
	d, err := Read(t.Context(), turned("1 0 0 1 60 100", "1 0 0 1 60 150", "0 1 -1 0 20 100", "0.7 0.7 -0.7 0.7 100 100"))
	if err != nil || !slices.Equal(texts(d), []string{"Line 1", "Line 0"}) || d.Turned != 12 {
		t.Errorf("%+v %v", d, err)
	}
}

func TestRefused(t *testing.T) {
	var u UnknownError
	if _, err := Read(t.Context(), file(t, "unreadable.pdf")); !errors.As(err, &u) || u.Unknown != 2816 || u.Glyphs != 2816 {
		t.Errorf("unreadable: %v", err)
	}
	page := "<</Type/Page/Parent 2 0 R/MediaBox[0 0 200 300]/Contents 4 0 R/Resources<</Font<</F 9 0 R>>>>>>"
	for name, c := range map[string]struct {
		data []byte
		want error
		part string
	}{
		"password":  {file(t, "password.pdf"), ErrPassword, ""},
		"scan":      {file(t, "scan.pdf"), ErrNoText, ""},
		"large":     {make([]byte, MaxBytes+1), ErrTooLarge, ""},
		"empty":     {nil, ErrDamaged, ""},
		"text":      {[]byte("Datum;Betrag"), ErrDamaged, ""},
		"cut":       {file(t, "browser.pdf")[:50_000], ErrDamaged, ""},
		"no font":   {document(page, "<</Length 0>>\nstream\n\nendstream"), ErrDamaged, "page 1, " + detailMissing},
		"not zlib":  {document(strings.Replace(page, "9 0 R", "5 0 R", 1), "<</Length 4/Filter/FlateDecode>>\nstream\nabcd\nendstream", "<</Type/Font/Subtype/Type1/BaseFont/Helvetica>>"), ErrDamaged, "page 1, " + detailStream},
		"pages":     {bytes.Replace(turned("1 0 0 1 60 100"), []byte("/Count 1>>"), []byte("/Count 201>>"), 1), ErrPages, ""},
		"no memory": {file(t, "hostile/deep-states.pdf"), ErrLimit, ""},
	} {
		d, err := Read(t.Context(), c.data)
		if !errors.Is(err, c.want) || !strings.Contains(err.Error(), c.part) || len(d.Pages) > 0 {
			t.Errorf("%s: %v, %d pages", name, err, len(d.Pages))
		}
	}
}

func TestHostile(t *testing.T) {
	files, _ := filepath.Glob(dir + "hostile/*.pdf")
	if len(files) != 19 {
		t.Fatal(len(files), "files")
	}
	for _, f := range files {
		start := time.Now()
		_, err := Read(t.Context(), file(t, "hostile/"+filepath.Base(f)))
		t.Logf("%-20s %v %v", filepath.Base(f), time.Since(start).Round(time.Millisecond), err)
		var u UnknownError
		if err != nil && !errors.As(err, &u) && !errors.Is(err, ErrDamaged) && !errors.Is(err, ErrLimit) && !errors.Is(err, ErrNoText) && !errors.Is(err, ErrPages) {
			t.Errorf("%s: %v", f, err)
		}
	}
}

// damage changes bytes at random, always the same ones for a number.
func damage(good []byte, i int) []byte {
	r := rand.New(rand.NewPCG(12, uint64(i)))
	data := slices.Clone(good)
	for range 1 + r.IntN(20) {
		data[r.IntN(len(data))] = byte(r.IntN(256))
	}
	if i%10 == 0 {
		data = data[:r.IntN(len(data))]
	}
	return data
}

// endless is a damaged file for which the library never returns.
const endless = 16

// TestDamaged checks that rows are not lost without an error. DAMAGED sets how
// many files are tried.
func TestDamaged(t *testing.T) {
	count := 60
	if n, err := strconv.Atoi(os.Getenv("DAMAGED")); err == nil {
		count = n
	}
	var good [][]byte
	for _, name := range []string{"objectstreams", "standardfont", "ghostscript", "restricted"} {
		good = append(good, file(t, name+".pdf"))
	}
	want := wanted(t)
	read, lost, limit := 0, 0, 0
	for i := range count {
		if i == endless {
			continue
		}
		d, err := Read(t.Context(), damage(good[i%len(good)], i))
		switch {
		case errors.Is(err, ErrLimit):
			limit++
		case err == nil && missing(want, texts(d)) > 0:
			lost++
		case err == nil:
			read++
		}
	}
	t.Logf("%d files: %d right, %d with other rows, %d over a limit", count, read, lost, limit)
	if read == 0 || lost*500 > count {
		t.Error("too many files lose rows without an error, or none is read")
	}
}

func TestEnds(t *testing.T) {
	data := damage(file(t, "objectstreams.pdf"), endless)
	// If this program is gone, nobody else ends the process.
	alone := exec.Command(os.Args[0], command)
	alone.Env, alone.Stdin = environment, bytes.NewReader(data)
	if err := alone.Start(); err != nil {
		t.Fatal(err)
	}
	watchdog := time.AfterFunc(3*maxTime, func() { _ = alone.Process.Kill() })
	defer watchdog.Stop()
	defer func() {
		if _ = alone.Wait(); alone.ProcessState.ExitCode() != exitLimit {
			t.Errorf("the process did not end itself: %v", alone.ProcessState)
		}
	}()
	t.Run("over the limit", func(t *testing.T) {
		start := time.Now()
		_, err := Read(t.Context(), data)
		if took := time.Since(start); !errors.Is(err, ErrLimit) || took < maxTime || took > maxTime+5*time.Second {
			t.Errorf("%v after %v", err, took)
		}
	})
	t.Run("canceled", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		start := time.Now()
		_, err := Read(ctx, data)
		if took := time.Since(start); !errors.Is(err, context.DeadlineExceeded) || took > 5*time.Second {
			t.Errorf("%v after %v", err, took)
		}
	})
	// The next file can be read at once.
	if _, err := Read(t.Context(), file(t, "forms.pdf")); err != nil {
		t.Error(err)
	}
}

// TestAnswer checks that the other process is not trusted.
func TestAnswer(t *testing.T) {
	good := Page{Lines: []Line{{Words: []Word{{Text: "a"}}}}}
	for name, a := range map[string]answer{
		"nothing":    {},
		"pages":      {Document: Document{Pages: slices.Repeat([]Page{good}, maxPages+1)}},
		"no words":   {Document: Document{Pages: []Page{{Lines: []Line{{}}}}}},
		"empty word": {Document: Document{Pages: []Page{{Lines: []Line{{Words: []Word{{}}}}}}}},
		"control":    {Document: Document{Pages: []Page{{Lines: []Line{{Words: []Word{{Text: "a\x1b[2J"}}}}}}}},
		"problem":    {Problem: "Anna Muster", Document: Document{Pages: []Page{good}}},
		"detail":     {Problem: damaged, Detail: "Anna Muster", Page: 1},
	} {
		d, err := a.check()
		if !errors.Is(err, ErrDamaged) || strings.Contains(err.Error(), "Anna") || len(d.Pages) > 0 {
			t.Errorf("%s: %v %v", name, d, err)
		}
	}
	if d, err := (answer{Document: Document{Pages: []Page{good}}}).check(); err != nil || len(d.Pages) != 1 {
		t.Error(d, err)
	}
	b := &limitedBuffer{}
	if n, err := b.Write(make([]byte, maxOutput+1)); n != 0 || err == nil || !b.full {
		t.Error(n, err, b.full)
	}
}

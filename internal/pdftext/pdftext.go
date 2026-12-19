// Package pdftext reads lines of cells from PDF files. The library for this
// runs in a process of its own, because it cannot be stopped otherwise and
// because the files are not trusted. See ADR-0012.
package pdftext

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"time"
	"unicode"
)

// Limits of one file.
const (
	MaxBytes = 20 << 20

	maxPages  = 200
	maxGlyphs = 500_000
	maxOutput = 64 << 20
	maxMemory = 256 << 20
	maxTime   = 10 * time.Second
)

// Errors concern the whole file and never quote it.
var (
	ErrTooLarge = fmt.Errorf("the file is larger than %d MB", MaxBytes>>20)
	ErrPassword = errors.New("the PDF file is protected with a password")
	ErrNoText   = errors.New("the PDF file contains no readable text; scanned pages are not supported")
	ErrPages    = fmt.Errorf("the PDF file has more than %d pages", maxPages)
	ErrLimit    = errors.New("the PDF file needs too much time or memory")
	ErrDamaged  = errors.New("the PDF file is damaged or not supported")
)

// UnknownError tells that the file does not say which letters are meant.
type UnknownError struct{ Unknown, Glyphs int }

func (e UnknownError) Error() string {
	return fmt.Sprintf("the PDF file does not tell the meaning of %d of its %d letters", e.Unknown, e.Glyphs)
}

// Word is a text without gaps. Positions are in points from the left.
type Word struct {
	Text           string
	X0, X1, Height float64
}

// Line has at least one word. Y is in points from the lower edge.
type Line struct {
	Y     float64
	Words []Word
}

// Cell has the words without larger gaps between them.
type Cell struct {
	Text   string
	X0, X1 float64
}

// Cells returns the words in groups. Columns that are close to each other end
// in the same cell.
func (l Line) Cells() (cells []Cell) {
	for _, w := range l.Words {
		last := len(cells) - 1
		if last < 0 || w.X0-cells[last].X1 > cellGap*w.Height {
			cells = append(cells, Cell{w.Text, w.X0, w.X1})
			continue
		}
		cells[last].Text += " " + w.Text
		cells[last].X1 = w.X1
	}
	return cells
}

// Page has its lines from top to bottom. It is turned so that most of its
// letters run from left to right.
type Page struct {
	Width, Height float64
	Lines         []Line
}

// Document is the visible text of a file. Text can still be white, covered or
// outside of the page.
type Document struct {
	Pages []Page
	// Turned counts the letters that are left out of the lines because they run
	// in another direction than most of their page. Invisible ones are left out
	// too.
	Turned int
}

// answer is what the other process writes.
type answer struct {
	Document Document
	Problem  problem
	Detail   string // one of the fixed words of this package
	Page     int
	Unknown  int
	Glyphs   int
}

type problem string

const (
	password problem = "password"
	noText   problem = "no text"
	tooLong  problem = "pages"
	tooMuch  problem = "limit"
	damaged  problem = "damaged"
	unknown  problem = "unknown"
)

// command makes this executable read a file instead of its usual work.
const command = "read-pdf"

// environment is empty, so nothing of this process is passed on. Nil would
// pass on everything.
var environment = []string{}

// one is the only process at a time.
var one = make(chan struct{}, 1)

// Read returns the text of a file. The executable has to call RunIfAsked
// first of all.
func Read(ctx context.Context, data []byte) (Document, error) {
	if len(data) > MaxBytes {
		return Document{}, ErrTooLarge
	}
	select {
	case one <- struct{}{}:
		defer func() { <-one }()
	case <-ctx.Done():
		return Document{}, ctx.Err()
	}
	executable, err := os.Executable()
	if err != nil {
		return Document{}, err
	}
	// The process also ends itself, but an endless loop could prevent that.
	limited, cancel := context.WithTimeout(ctx, maxTime+2*time.Second)
	defer cancel()
	cmd := exec.CommandContext(limited, executable, command)
	cmd.Env = environment
	cmd.Dir = os.TempDir()
	out := &limitedBuffer{}
	cmd.Stdin, cmd.Stdout = bytes.NewReader(data), out
	cmd.WaitDelay = time.Second
	err = cmd.Run()
	var exit *exec.ExitError
	switch {
	case ctx.Err() != nil:
		return Document{}, ctx.Err()
	case limited.Err() != nil, out.full, errors.As(err, &exit) && exit.ExitCode() == exitLimit:
		return Document{}, ErrLimit
	case errors.As(err, &exit):
		return Document{}, ErrDamaged // it crashed
	case err != nil:
		return Document{}, fmt.Errorf("read the PDF file in another process: %w", err)
	}
	var a answer
	if err := json.Unmarshal(out.Bytes(), &a); err != nil {
		return Document{}, ErrDamaged
	}
	return a.check()
}

// check does not trust the other process.
func (a answer) check() (Document, error) {
	switch a.Problem {
	case "":
	case password:
		return Document{}, ErrPassword
	case noText:
		return Document{}, ErrNoText
	case tooLong:
		return Document{}, ErrPages
	case tooMuch:
		return Document{}, ErrLimit
	case unknown:
		return Document{}, UnknownError{a.Unknown, a.Glyphs}
	default:
		for _, d := range details {
			if a.Detail == d && a.Page > 0 && a.Page <= maxPages {
				return Document{}, fmt.Errorf("%w: page %d, %s", ErrDamaged, a.Page, d)
			}
		}
		return Document{}, ErrDamaged
	}
	if len(a.Document.Pages) == 0 || len(a.Document.Pages) > maxPages {
		return Document{}, ErrDamaged
	}
	words := 0
	for _, p := range a.Document.Pages {
		for _, l := range p.Lines {
			if words += len(l.Words); len(l.Words) == 0 || words > maxGlyphs {
				return Document{}, ErrDamaged
			}
			for _, c := range l.Words {
				if c.Text == "" || strings.ContainsFunc(c.Text, unreadable) {
					return Document{}, ErrDamaged
				}
			}
		}
	}
	if words == 0 {
		return Document{}, ErrNoText
	}
	return a.Document, nil
}

// unreadable reports characters that stand for no letter: control characters,
// the replacement character and those for private use.
func unreadable(r rune) bool {
	return unicode.IsControl(r) || r == unicode.ReplacementChar || unicode.Is(unicode.Co, r)
}

type limitedBuffer struct {
	bytes.Buffer
	full bool
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	if b.Len()+len(p) > maxOutput {
		b.full = true
		return 0, io.ErrShortWrite
	}
	return b.Buffer.Write(p)
}

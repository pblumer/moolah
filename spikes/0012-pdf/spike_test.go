// Package spike compares libraries that read text from PDF files. Each file is
// read in a process of its own. See ADR-0012.
package spike

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"example.invalid/spike-pdf/layout"
)

// interpret lets PDFium start faster and run slower.
var interpret = os.Getenv("INTERPRET")

// CANDIDATES=seehuhn runs only the recommended one.
var candidates = strings.Split(cmp.Or(os.Getenv("CANDIDATES"), "ledongthuc,seehuhn,pdfium"), ",")

// readable are the files that the recommended library has to read entirely.
var readable = []string{"browser.pdf", "ghostscript.pdf", "objectstreams.pdf", "restricted.pdf", "rotated.pdf", "standardfont.pdf"}

func build(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	cmd := exec.Command("go", "build", "-o", dir+string(os.PathSeparator), "./cmd/...")
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%s", out)
	}
	return dir
}

// read returns "ok", "refused", "limit", "crash" or "timeout".
func read(t *testing.T, dir, candidate string, data []byte, wait time.Duration) (outcome, message string, r layout.Result, took time.Duration, cmd *exec.Cmd) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), wait)
	defer cancel()
	name := filepath.Join(dir, candidate)
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	cmd = exec.CommandContext(ctx, name)
	if candidate == "pdfium" { // compiling it needs more than reading a file
		cmd.Env = append(os.Environ(), "LIMIT_MB=1000", "INTERPRET="+interpret)
	}
	var out, failure bytes.Buffer
	cmd.Stdin, cmd.Stdout, cmd.Stderr = bytes.NewReader(data), &out, &failure
	cmd.WaitDelay = time.Second
	start := time.Now()
	err := cmd.Run()
	took = time.Since(start)
	for line := range strings.SplitSeq(failure.String(), "\n") {
		if line != "" {
			message = fmt.Sprintf("%.110s", line)
			break
		}
	}
	switch {
	case ctx.Err() != nil:
		return "timeout", "", r, took, cmd
	case err == nil:
		if err := json.Unmarshal(out.Bytes(), &r); err != nil {
			t.Fatal(err)
		}
		return "ok", "", r, took, cmd
	case cmd.ProcessState.ExitCode() == 1:
		return "refused", message, r, took, cmd
	case cmd.ProcessState.ExitCode() == 3:
		return "limit", message, r, took, cmd
	}
	return "crash", message, r, took, cmd
}

func rightRows(t *testing.T, r layout.Result) (right int) {
	t.Helper()
	data, err := os.ReadFile("testdata/expected.json")
	if err != nil {
		t.Fatal(err)
	}
	var want [][]string
	if err := json.Unmarshal(data, &want); err != nil {
		t.Fatal(err)
	}
	found := map[string]bool{}
	for _, l := range r.Lines {
		var cells []string
		for _, c := range l.Cells {
			cells = append(cells, c.Text)
		}
		found[strings.Join(cells, "|")] = true
	}
	for _, row := range want {
		if found[strings.Join(slices.DeleteFunc(row, func(c string) bool { return c == "" }), "|")] {
			right++
		}
	}
	return right
}

func TestRead(t *testing.T) {
	dir := build(t)
	files, _ := filepath.Glob("testdata/*.pdf")
	each(t, files, func(f string, data []byte) {
		for _, c := range candidates {
			outcome, message, r, took, cmd := read(t, dir, c, data, 60*time.Second)
			t.Logf("%-18s %-11s %-8s %2d of 60 rows, %4d glyphs, %d hidden, %d unknown, %v, %d MB %s", filepath.Base(f), c, outcome,
				rightRows(t, r), r.Glyphs, r.Hidden, r.Unknown, took.Round(time.Millisecond), memory(cmd.ProcessState), message)
			if c == "seehuhn" && slices.Contains(readable, filepath.Base(f)) && rightRows(t, r) != 60 {
				t.Errorf("%s: rows are missing", f)
			}
			if len(r.Lines) > 0 && len(r.Lines) < 4 {
				t.Logf("%-18s %-11s %v", filepath.Base(f), c, r.Lines)
			}
		}
	})
}

// each runs a few files at the same time; more would disturb the measurement.
func each(t *testing.T, files []string, do func(f string, data []byte)) {
	t.Helper()
	var group sync.WaitGroup
	room := make(chan struct{}, max(1, runtime.NumCPU()/5))
	for _, f := range files {
		data, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		room <- struct{}{}
		group.Go(func() {
			defer func() { <-room }()
			do(f, data)
		})
	}
	group.Wait()
}

func TestHostile(t *testing.T) {
	dir := build(t)
	files, _ := filepath.Glob("testdata/hostile/*.pdf")
	each(t, files, func(f string, data []byte) {
		for _, c := range candidates {
			outcome, message, r, took, cmd := read(t, dir, c, data, 10*time.Second)
			t.Logf("%-20s %-11s %-8s %v, %d MB, %d glyphs %s", filepath.Base(f), c, outcome, took.Round(time.Millisecond), memory(cmd.ProcessState), r.Glyphs, message)
			if c == "seehuhn" && (outcome == "crash" || outcome == "timeout") {
				t.Errorf("%s: %s", f, outcome)
			}
		}
	})
}

// TestDamaged changes bytes of good files at random.
func TestDamaged(t *testing.T) {
	dir := build(t)
	var good [][]byte
	for _, name := range []string{"objectstreams", "standardfont", "ghostscript", "restricted"} {
		data, err := os.ReadFile("testdata/" + name + ".pdf")
		if err != nil {
			t.Fatal(err)
		}
		good = append(good, data)
	}
	count := 1500
	for _, c := range candidates {
		count := count
		if c == "pdfium" {
			count = 60
		}
		outcomes, messages := map[string]int{}, map[string]int{}
		var slowest time.Duration
		var most int64
		var lock sync.Mutex
		var group sync.WaitGroup
		next := make(chan int)
		for range max(1, runtime.NumCPU()/2) {
			group.Go(func() {
				for i := range next {
					r := rand.New(rand.NewPCG(12, uint64(i)))
					data := slices.Clone(good[i%len(good)])
					for range 1 + r.IntN(20) {
						data[r.IntN(len(data))] = byte(r.IntN(256))
					}
					if i%10 == 0 {
						data = data[:r.IntN(len(data))]
					}
					outcome, message, result, took, cmd := read(t, dir, c, data, 10*time.Second)
					right := rightRows(t, result)
					lock.Lock()
					if outcome == "ok" && right < 60 {
						outcome = "ok, but rows missing or changed"
						if result.Glyphs == 0 {
							outcome = "ok, but no text"
						}
					}
					outcomes[outcome]++
					if outcome == "crash" || outcome == "limit" {
						messages[message]++
					}
					slowest, most = max(slowest, took), max(most, memory(cmd.ProcessState))
					lock.Unlock()
				}
			})
		}
		for i := range count {
			next <- i
		}
		close(next)
		group.Wait()
		t.Logf("%s: %v, slowest %v, most memory %d MB", c, outcomes, slowest.Round(time.Millisecond), most)
		if c == "seehuhn" && outcomes["crash"] > 0 {
			t.Error("crashes")
		}
		for m, n := range messages {
			t.Logf("  %d times %s", n, m)
		}
	}
}

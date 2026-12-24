package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// build compiles a small program the way "make release" does.
func build(t *testing.T, folder string, args ...string) {
	t.Helper()
	source := filepath.Join(t.TempDir(), "main.go")
	if err := os.WriteFile(source, []byte("package main\n\nfunc main() {}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	args = append([]string{"build", "-o", filepath.Join(folder, fileName("linux/arm64"))}, args...)
	cmd := exec.Command("go", append(args, source)...)
	cmd.Env = append(os.Environ(), "GOENV=off", "GOFLAGS=", "GOEXPERIMENT=", "CGO_ENABLED=0", "GOOS=linux", "GOARCH=arm64")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
}

func TestExamine(t *testing.T) {
	t.Parallel()
	folder := t.TempDir()
	path := filepath.Join(folder, fileName("linux/arm64"))
	build(t, folder)
	if _, err := examine(path, "linux/arm64"); err == nil || !strings.Contains(err.Error(), "-trimpath") {
		t.Error("built with the names of folders:", err)
	}
	build(t, folder, "-trimpath")
	// The Go of some distributions has settings of its own, which are refused.
	if _, err := examine(path, "linux/arm64"); err != nil && !strings.Contains(err.Error(), "GOEXPERIMENT") {
		t.Error(err)
	}
	if _, err := examine(path, "linux/amd64"); err == nil || !strings.Contains(err.Error(), "GOARCH") {
		t.Error("another architecture:", err)
	}
	if _, err := examine(filepath.Join(folder, "missing"), "linux/amd64"); err == nil {
		t.Error("missing file accepted")
	}
}

func TestSums(t *testing.T) {
	t.Parallel()
	folder := t.TempDir()
	write := func(name, content string) {
		if err := os.WriteFile(filepath.Join(folder, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("b", "abc")
	write("a", "")
	write(checksums, "from an earlier build")
	if err := writeSums(folder, []string{"a", "b"}); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(folder, checksums))
	want := "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855  a\n" +
		"ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad  b\n"
	if err != nil || string(got) != want {
		t.Errorf("%v %s", err, got)
	}
	write("notes.txt", "")
	if err := writeSums(folder, []string{"a", "b"}); err == nil || !strings.Contains(err.Error(), "notes.txt") {
		t.Error("a foreign file belongs to the release:", err)
	}
}

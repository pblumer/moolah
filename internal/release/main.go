// Command release completes a release build: it examines the executables in a
// folder, lists their components, and writes the checksums. "make release"
// runs it.
package main

import (
	"crypto/sha256"
	"debug/buildinfo"
	"encoding/hex"
	"flag"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"runtime/debug"
	"slices"
	"strings"
	"time"

	"github.com/pblumer/moolah/internal/branding"
	"github.com/pblumer/moolah/internal/components"
)

const (
	checksums = "SHA256SUMS"
	list      = branding.Command + "-components.cdx.json"
)

func main() {
	log.SetFlags(0)
	folder := flag.String("folder", "", "folder with the executables")
	fonts := flag.String("fonts", "", "folder with the fonts of the interface")
	version := flag.String("version", "", "version of the program")
	commit := flag.String("commit", "", "commit it was built from")
	date := flag.String("date", "", "date of the commit")
	flag.Parse()
	if err := run(*folder, *fonts, *version, *commit, *date, flag.Args()); err != nil {
		log.Fatal("release: ", err)
	}
}

func run(folder, fonts, version, commit, date string, platforms []string) error {
	when, err := time.Parse(time.RFC3339, date)
	if err != nil {
		return err
	}
	build := components.Build{Version: version, Commit: commit, Date: when,
		Programs: map[string]*debug.BuildInfo{}, Fonts: map[string]string{}}
	want := []string{}
	for _, p := range platforms {
		name := fileName(p)
		want = append(want, name)
		if build.Programs[p], err = examine(filepath.Join(folder, name), p); err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
	}
	files, err := filepath.Glob(filepath.Join(fonts, "*", "*.woff2"))
	if err != nil || len(files) == 0 {
		return fmt.Errorf("no fonts in %s (%v)", fonts, err)
	}
	for _, path := range files {
		if build.Fonts[filepath.ToSlash(path)], err = sum(path); err != nil {
			return err
		}
	}
	text, err := components.Document(build)
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(folder, list), text, 0o644); err != nil {
		return err
	}
	return writeSums(folder, append(want, list))
}

func fileName(platform string) string {
	name := branding.Command + "-" + strings.ReplaceAll(platform, "/", "-")
	if strings.HasPrefix(platform, "windows/") {
		name += ".exe"
	}
	return name
}

// examine reads what the linker wrote into an executable for any system, and
// refuses one that was not built as the instructions promise.
func examine(path, platform string) (*debug.BuildInfo, error) {
	info, err := buildinfo.ReadFile(path)
	if err != nil {
		return nil, err
	}
	goos, goarch, _ := strings.Cut(platform, "/")
	want := map[string]string{"GOOS": goos, "GOARCH": goarch, "CGO_ENABLED": "0", "-trimpath": "true"}
	for _, s := range info.Settings {
		if s.Value == want[s.Key] {
			delete(want, s.Key)
		}
	}
	if len(want) > 0 {
		return nil, fmt.Errorf("not built with %v", want)
	}
	// These depend on the state of the repository or on this computer, so that
	// nobody could build the same file again.
	for _, s := range info.Settings {
		if strings.HasPrefix(s.Key, "vcs") || s.Key == "GOEXPERIMENT" {
			return nil, fmt.Errorf("built with %s=%s", s.Key, s.Value)
		}
	}
	return info, nil
}

// writeSums also refuses files that do not belong to the release.
func writeSums(folder string, names []string) error {
	entries, err := os.ReadDir(folder)
	if err != nil {
		return err
	}
	var text strings.Builder
	for _, e := range entries {
		if e.Name() == checksums {
			continue
		}
		if !slices.Contains(names, e.Name()) {
			return fmt.Errorf("unexpected file %s", e.Name())
		}
		s, err := sum(filepath.Join(folder, e.Name()))
		if err != nil {
			return err
		}
		fmt.Fprintf(&text, "%s  %s\n", s, e.Name()) // the format of sha256sum
	}
	return os.WriteFile(filepath.Join(folder, checksums), []byte(text.String()), 0o644)
}

func sum(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	s := sha256.Sum256(data)
	return hex.EncodeToString(s[:]), nil
}

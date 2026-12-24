package notices

import (
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/pblumer/moolah/internal/components"
)

var platforms = []string{"linux/amd64", "linux/arm64", "darwin/amd64", "darwin/arm64", "windows/amd64", "windows/arm64"}

const header = `This program is free software under the GNU Affero General Public License,
version 3 only (AGPL-3.0-only). It comes without any warranty.
License text: https://www.gnu.org/licenses/agpl-3.0.txt

It contains the components below. SQLite (https://sqlite.org) and the time zone
database (https://www.iana.org/time-zones) are in the public domain.
`

// TestNotices fails if a component was added, removed or updated without
// reviewing its license. "make notices" writes the file.
func TestNotices(t *testing.T) {
	modules := map[string][2]string{} // path to version and directory
	for _, p := range platforms {
		goos, goarch, _ := strings.Cut(p, "/")
		cmd := exec.Command("go", "list", "-deps", "-f",
			"{{with .Module}}{{if not .Main}}{{.Path}}|{{.Version}}|{{.Dir}}{{end}}{{end}}", "../../cmd/moolah")
		cmd.Env = append(os.Environ(), "CGO_ENABLED=0", "GOOS="+goos, "GOARCH="+goarch)
		out, err := cmd.Output()
		if err != nil {
			t.Fatal(p, err)
		}
		for line := range strings.Lines(string(out)) {
			if f := strings.SplitN(strings.TrimSpace(line), "|", 3); len(f) == 3 {
				modules[f[0]] = [2]string{f[1], f[2]}
			}
		}
	}

	var b strings.Builder
	b.WriteString(header)
	section := func(title, spdx, dir string) {
		fmt.Fprintf(&b, "\n%s\n%s (%s)\n\n", strings.Repeat("=", 72), title, spdx)
		// Some projects add a patent grant to the license.
		for _, name := range []string{"LICENSE", "PATENTS"} {
			text, err := os.ReadFile(filepath.Join(dir, name))
			if os.IsNotExist(err) && name != "LICENSE" {
				continue
			}
			if err != nil {
				t.Fatal(err)
			}
			b.WriteString(strings.TrimSpace(strings.ReplaceAll(string(text), "\r\n", "\n")) + "\n")
		}
	}
	// The PDF library and its parts name the fonts, tables and code of others
	// in separate files.
	others := func(title, dir string) {
		err := filepath.WalkDir(dir, func(path string, _ os.DirEntry, err error) error {
			if err != nil || filepath.Dir(path) == dir && filepath.Base(path) == "LICENSE" ||
				!slices.Contains([]string{"LICENSE", "LICENSE.md", "Licenses.txt", "MustRead.html"}, filepath.Base(path)) {
				return err
			}
			text, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			name, err := filepath.Rel(dir, path)
			fmt.Fprintf(&b, "\n%s\n%s, %s\n\n%s\n", strings.Repeat("-", 72), title, filepath.ToSlash(name),
				strings.TrimSpace(strings.ReplaceAll(string(text), "\r\n", "\n")))
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	// The Go distribution is not always installed with its license file; the
	// text is the same as that of golang.org/x/crypto.
	section("Go standard library and runtime", "BSD-3-Clause", modules["golang.org/x/crypto"][1])
	// The fonts of the interface.
	fonts, err := filepath.Glob("../../web/static/fonts/*/latin.woff2")
	if err != nil || len(fonts) == 0 {
		t.Fatal("no fonts", err)
	}
	for _, font := range fonts {
		dir := filepath.Dir(font)
		section("Font "+filepath.Base(dir), "OFL-1.1", dir)
	}
	for _, path := range slices.Sorted(maps.Keys(modules)) {
		if components.Licenses[path] == "" {
			t.Errorf("review the license of %s and add it to the list", path)
		}
		section(path+" "+modules[path][0], components.Licenses[path], modules[path][1])
		if strings.HasPrefix(path, "seehuhn.de/") {
			others(path, modules[path][1])
		}
	}
	section("github.com/ncruces/wasm2go "+components.Wasm2go+", parts contained in the SQLite translation", "MIT", "wasm2go")
	if v := modules[components.Translation][0]; v != components.TranslationReviewed {
		t.Errorf("review the contents of %s %s", components.Translation, v)
	}
	for path := range components.Licenses {
		if _, ok := modules[path]; !ok {
			t.Errorf("%s is no longer used; remove it from the list", path)
		}
	}
	if t.Failed() {
		return
	}
	if os.Getenv("UPDATE_NOTICES") != "" {
		if err := os.WriteFile("NOTICES.txt", []byte(b.String()), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	if strings.ReplaceAll(Text, "\r\n", "\n") != b.String() {
		t.Error(`NOTICES.txt is outdated; run "make notices"`)
	}
}

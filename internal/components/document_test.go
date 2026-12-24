package components

import (
	"database/sql"
	"encoding/json"
	"regexp"
	"runtime/debug"
	"strings"
	"testing"
	"time"

	_ "github.com/ncruces/go-sqlite3/driver"
)

func program(deps ...debug.Module) *debug.BuildInfo {
	info := &debug.BuildInfo{GoVersion: "go1.99.1", Deps: []*debug.Module{{Path: Translation, Version: TranslationReviewed}}}
	for _, d := range deps {
		info.Deps = append(info.Deps, &d)
	}
	return info
}

func TestDocument(t *testing.T) {
	age, sys := debug.Module{Path: "filippo.io/age", Version: "v1.0.0"}, debug.Module{Path: "golang.org/x/sys", Version: "v0.1.0"}
	build := Build{Version: "v1.2.3", Commit: "abc", Date: time.Date(2026, 1, 2, 1, 0, 0, 0, time.FixedZone("", 7200)),
		Programs: map[string]*debug.BuildInfo{"linux/amd64": program(age), "windows/amd64": program(age, sys)},
		Fonts:    map[string]string{"fonts/a.woff2": strings.Repeat("0", 64)}}
	text, err := Document(build)
	if err != nil {
		t.Fatal(err)
	}
	again, err := Document(build)
	if err != nil || string(again) != string(text) {
		t.Error("the same build is described differently", err)
	}
	var doc document
	if err := json.Unmarshal(text, &doc); err != nil {
		t.Fatal(err)
	}
	if !regexp.MustCompile(`^urn:uuid:[0-9a-f]{8}-[0-9a-f]{4}-8[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`).MatchString(doc.Serial) {
		t.Error(doc.Serial)
	}
	if doc.Metadata.Timestamp != "2026-01-01T23:00:00Z" || doc.Metadata.Component.Version != "v1.2.3" {
		t.Errorf("%+v", doc.Metadata)
	}
	var got []string
	for _, c := range doc.Components {
		line := c.Name + " " + c.Version + " " + c.Licenses[0].Expression
		if len(c.Properties) > 0 {
			line += " " + c.Properties[0].Value
		}
		got = append(got, line)
	}
	want := []string{
		"Go standard library and runtime 1.99.1 BSD-3-Clause",
		"SQLite " + SQLite + " blessing " + Translation,
		"github.com/ncruces/wasm2go " + Wasm2go + " MIT " + Translation,
		"filippo.io/age v1.0.0 BSD-3-Clause",
		Translation + " " + TranslationReviewed + " MIT-0",
		"golang.org/x/sys v0.1.0 BSD-3-Clause windows/amd64",
		"fonts/a.woff2  OFL-1.1",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	build.Version = "v1.2.4"
	if other, err := Document(build); err != nil || strings.Contains(string(other), doc.Serial) {
		t.Error("another build has the same number", err)
	}
}

func TestDocumentRefuses(t *testing.T) {
	older := program()
	older.GoVersion = "go1.98"
	for want, programs := range map[string]map[string]*debug.BuildInfo{
		"no executables":                            {},
		"nobody reviewed the license of example":    {"a": program(debug.Module{Path: "example", Version: "v1.0.0"})},
		"nobody reviewed the contents":              {"a": {GoVersion: "go1.99.1"}},
		"is replaced by":                            {"a": program(debug.Module{Path: "filippo.io/age", Replace: &debug.Module{Path: "other"}})},
		"was built with":                            {"a": program(), "b": older},
		"filippo.io/age has the versions v1 and v2": {"a": program(debug.Module{Path: "filippo.io/age", Version: "v1"}), "b": program(debug.Module{Path: "filippo.io/age", Version: "v2"})},
	} {
		if _, err := Document(Build{Programs: programs}); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%v, want %q", err, want)
		}
	}
}

// TestSQLite notices an update of the driver that brings another SQLite.
func TestSQLite(t *testing.T) {
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	var version string
	if err := db.QueryRow("SELECT sqlite_version()").Scan(&version); err != nil || version != SQLite {
		t.Errorf("SQLite %s, the list says %s (%v)", version, SQLite, err)
	}
}

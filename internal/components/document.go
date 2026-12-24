package components

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"maps"
	"runtime/debug"
	"slices"
	"strings"
	"time"

	"github.com/pblumer/moolah/internal/branding"
)

// Build says what the executables were built from.
type Build struct {
	Version string
	Commit  string
	Date    time.Time
	// Programs has what the Go linker wrote into each executable, by platform,
	// such as "linux/amd64".
	Programs map[string]*debug.BuildInfo
	// Fonts has the SHA-256 of each font file, by its path in the source.
	Fonts map[string]string
}

// The parts of CycloneDX 1.6 that are used here, see
// https://cyclonedx.org/docs/1.6/json/.
type document struct {
	Format     string      `json:"bomFormat"`
	Spec       string      `json:"specVersion"`
	Serial     string      `json:"serialNumber,omitempty"`
	Version    int         `json:"version"`
	Metadata   metadata    `json:"metadata"`
	Components []component `json:"components"`
}

type metadata struct {
	Timestamp string    `json:"timestamp"`
	Component component `json:"component"`
}

type component struct {
	Type       string      `json:"type"`
	Ref        string      `json:"bom-ref"`
	Name       string      `json:"name"`
	Version    string      `json:"version,omitempty"`
	Hashes     []hash      `json:"hashes,omitempty"`
	Licenses   []license   `json:"licenses"`
	CPE        string      `json:"cpe,omitempty"`
	PURL       string      `json:"purl,omitempty"`
	References []reference `json:"externalReferences,omitempty"`
	Properties []property  `json:"properties,omitempty"`
}

type hash struct {
	Algorithm string `json:"alg"`
	Content   string `json:"content"`
}

type license struct {
	Expression string `json:"expression"`
}

type reference struct {
	Type    string `json:"type"`
	URL     string `json:"url"`
	Comment string `json:"comment,omitempty"`
}

type property struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// Document lists the components of all executables of a build in the CycloneDX
// format. The same build always gives the same text.
func Document(b Build) ([]byte, error) {
	source := "https://github.com/pblumer/moolah"
	doc := document{Format: "CycloneDX", Spec: "1.6", Version: 1, Metadata: metadata{
		Timestamp: b.Date.UTC().Format(time.RFC3339),
		Component: component{
			Type: "application", Ref: "program", Name: branding.Name, Version: b.Version,
			Licenses:   []license{{"AGPL-3.0-only"}},
			References: []reference{{Type: "vcs", URL: source, Comment: "commit " + b.Commit}},
		},
	}}
	platforms := slices.Sorted(maps.Keys(b.Programs))
	if len(platforms) == 0 {
		return nil, fmt.Errorf("no executables")
	}
	compiler := b.Programs[platforms[0]].GoVersion
	versions, used := map[string]string{}, map[string][]string{}
	for _, p := range platforms {
		info := b.Programs[p]
		if info.GoVersion != compiler {
			return nil, fmt.Errorf("%s was built with %s, others with %s", p, info.GoVersion, compiler)
		}
		for _, m := range info.Deps {
			if m.Replace != nil {
				return nil, fmt.Errorf("%s is replaced by %s, whose license nobody reviewed", m.Path, m.Replace.Path)
			}
			if Licenses[m.Path] == "" {
				return nil, fmt.Errorf("nobody reviewed the license of %s", m.Path)
			}
			if v, ok := versions[m.Path]; ok && v != m.Version {
				return nil, fmt.Errorf("%s has the versions %s and %s", m.Path, v, m.Version)
			}
			versions[m.Path] = m.Version
			used[m.Path] = append(used[m.Path], p)
		}
	}
	if versions[Translation] != TranslationReviewed {
		return nil, fmt.Errorf("nobody reviewed the contents of %s %s", Translation, versions[Translation])
	}

	number := strings.TrimPrefix(compiler, "go")
	doc.Components = append(doc.Components,
		component{Type: "library", Ref: "go", Name: "Go standard library and runtime", Version: number,
			Licenses: []license{{"BSD-3-Clause"}}, PURL: "pkg:golang/std@" + number,
			CPE: "cpe:2.3:a:golang:go:" + number + ":*:*:*:*:*:*:*"},
		component{Type: "library", Ref: "sqlite", Name: "SQLite", Version: SQLite,
			Licenses: []license{{"blessing"}}, PURL: "pkg:github/sqlite/sqlite@version-" + SQLite,
			CPE:        "cpe:2.3:a:sqlite:sqlite:" + SQLite + ":*:*:*:*:*:*:*",
			Properties: []property{{"contained in", Translation}}},
		component{Type: "library", Ref: "wasm2go", Name: "github.com/ncruces/wasm2go", Version: Wasm2go,
			Licenses: []license{{"MIT"}}, PURL: "pkg:golang/github.com/ncruces/wasm2go@" + Wasm2go,
			Properties: []property{{"contained in", Translation}}},
	)
	for _, path := range slices.Sorted(maps.Keys(versions)) {
		purl := "pkg:golang/" + path + "@" + versions[path]
		c := component{Type: "library", Ref: purl, Name: path, Version: versions[path],
			Licenses: []license{{Licenses[path]}}, PURL: purl}
		if len(used[path]) < len(platforms) {
			c.Properties = []property{{"only in", strings.Join(used[path], ", ")}}
		}
		doc.Components = append(doc.Components, c)
	}
	for _, path := range slices.Sorted(maps.Keys(b.Fonts)) {
		doc.Components = append(doc.Components, component{Type: "file", Ref: path, Name: path,
			Hashes: []hash{{"SHA-256", b.Fonts[path]}}, Licenses: []license{{"OFL-1.1"}}})
	}

	// The number has to differ between documents, and be the same when the
	// same build is described again. So it comes from the content (UUID 8).
	text, err := json.Marshal(doc)
	if err != nil {
		return nil, err
	}
	id := sha256.Sum256(text)
	id[6], id[8] = id[6]&0x0f|0x80, id[8]&0x3f|0x80
	doc.Serial = fmt.Sprintf("urn:uuid:%x-%x-%x-%x-%x", id[:4], id[4:6], id[6:8], id[8:10], id[10:16])
	text, err = json.MarshalIndent(doc, "", "  ")
	return append(text, '\n'), err
}

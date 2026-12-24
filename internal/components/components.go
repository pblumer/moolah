// Package components knows what is inside the executable, and describes it for
// others. Only tests and the release build use it.
package components

// Licenses lists the license of every component in the executable. Add a new
// one only after reading its license; it must be compatible with AGPL-3.0-only.
var Licenses = map[string]string{
	"filippo.io/age":                         "BSD-3-Clause",
	"filippo.io/hpke":                        "BSD-3-Clause",
	"github.com/google/jsonschema-go":        "MIT",
	"github.com/modelcontextprotocol/go-sdk": "Apache-2.0 AND MIT",
	"github.com/segmentio/asm":               "MIT",
	"github.com/segmentio/encoding":          "MIT",
	"github.com/yosida95/uritemplate/v3":     "BSD-3-Clause",
	"golang.org/x/oauth2":                    "BSD-3-Clause",
	"golang.org/x/sync":                      "BSD-3-Clause",
	"golang.org/x/time":                      "BSD-3-Clause",
	"github.com/ncruces/go-sqlite3":          "MIT",
	"github.com/ncruces/go-sqlite3-wasm/v6":  "MIT-0",
	"github.com/ncruces/julianday":           "MIT",
	"golang.org/x/crypto":                    "BSD-3-Clause",
	"golang.org/x/sys":                       "BSD-3-Clause",
	"golang.org/x/term":                      "BSD-3-Clause",
	"github.com/xdg-go/stringprep":           "Apache-2.0",
	"golang.org/x/text":                      "BSD-3-Clause",
	"lukechampine.com/adiantum":              "MIT",
	"seehuhn.de/go/dag":                      "BSD-3-Clause",
	"seehuhn.de/go/geom":                     "BSD-3-Clause",
	"seehuhn.de/go/icc":                      "BSD-3-Clause",
	"seehuhn.de/go/jpx":                      "BSD-3-Clause",
	"seehuhn.de/go/membudget":                "BSD-3-Clause",
	"seehuhn.de/go/pdf":                      "BSD-3-Clause",
	"seehuhn.de/go/postscript":               "BSD-3-Clause",
	"seehuhn.de/go/sfnt":                     "BSD-3-Clause",
	"seehuhn.de/go/xmp":                      "BSD-3-Clause",
}

// The SQLite translation also contains code that go list cannot see: SQLite and
// five of its extensions (public domain), and the C library and allocator of
// wasm2go (MIT). Read build/main.c and build/download.sh of a new version
// before changing this.
const (
	Translation         = "github.com/ncruces/go-sqlite3-wasm/v6"
	TranslationReviewed = "v6.8.35500"
	SQLite              = "3.55.0"
	Wasm2go             = "v0.4.25"
)

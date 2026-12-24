// Package connections has no code of its own. Its tests notice when something
// new in the program could connect to another computer, so that somebody looks
// at it before it is released.
package connections

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
)

const module = "github.com/pblumer/moolah"

// reaches lists what can open a connection, or start a program that could.
// Whoever uses a client has to name one of these somewhere.
var reaches = map[string]*regexp.Regexp{
	"net":                        regexp.MustCompile(`^(Dial\w*|Dialer|Lookup\w*|Resolver|DefaultResolver|Resolve\w*|ListenPacket|ListenUDP|ListenMulticastUDP|ListenIP|ListenUnixgram|FileConn|FilePacketConn)$`),
	"net/http":                   regexp.MustCompile(`^(Client|DefaultClient|Get|Head|Post|PostForm|Transport|DefaultTransport|NewFileTransport\w*|ProxyFromEnvironment|ProxyURL)$`),
	"net/http/httputil":          regexp.MustCompile(`^(ReverseProxy|NewSingleHostReverseProxy|NewClientConn|NewProxyClientConn)$`),
	"net/rpc":                    regexp.MustCompile(`.`),
	"net/rpc/jsonrpc":            regexp.MustCompile(`.`),
	"net/smtp":                   regexp.MustCompile(`.`),
	"crypto/tls":                 regexp.MustCompile(`^(Dial\w*|Dialer|Client)$`),
	"log/syslog":                 regexp.MustCompile(`.`),
	"os":                         regexp.MustCompile(`^StartProcess$`),
	"os/exec":                    regexp.MustCompile(`^(Command\w*|Cmd)$`),
	"plugin":                     regexp.MustCompile(`.`),
	"syscall":                    system,
	"golang.org/x/sys/unix":      system,
	"golang.org/x/sys/windows":   system,
	"golang.org/x/net/websocket": regexp.MustCompile(`.`),
	"golang.org/x/oauth2":        regexp.MustCompile(`.`),

	"github.com/modelcontextprotocol/go-sdk/auth":    regexp.MustCompile(`.`),
	"github.com/modelcontextprotocol/go-sdk/oauthex": regexp.MustCompile(`.`),
	"github.com/modelcontextprotocol/go-sdk/mcp":     regexp.MustCompile(`^(NewClient|Client|ClientSession|StreamableClientTransport|SSEClientTransport|CommandTransport)$`),
}

var system = regexp.MustCompile(`^(Connect\w*|Socket\w*|Send\w*|WSA\w*|Raw\w*Syscall\w*|Syscall\w*|Exec|ForkExec|StartProcess|CreateProcess\w*|ShellExecute\w*|NewLazy\w*|LazyDLL|LoadDLL|MustLoadDLL|LoadLibrary\w*)$`)

// own lists the places in this program and how often each names something.
// Before adding one, make sure that it stays on this computer, and add it to
// the threat model.
var own = map[string]int{
	// "moolah mcp" reaches only an instance on this computer: TestMCPEndpoint.
	"cmd/moolah/mcp.go net/http.Client": 2,
	// The optional language model, only on 127.0.0.1: TestLoopbackOnly.
	"internal/localmodel/localmodel.go net.Dialer":         1,
	"internal/localmodel/localmodel.go net/http.Client":    2,
	"internal/localmodel/localmodel.go net/http.Transport": 1,
	// This program itself, to read a PDF.
	"internal/pdftext/pdftext.go os/exec.CommandContext": 1,
}

// others lists the packages of others in the program that could do it. Being
// listed does not mean that the program uses this part of them: the library
// for agents (MCP) also has the side of a client and its sign-in, which the
// program does not use, see reaches. SQLite loads a library of Windows.
var others = []string{
	"github.com/modelcontextprotocol/go-sdk/auth net/http.Client",
	"github.com/modelcontextprotocol/go-sdk/auth net/http.DefaultClient",
	"github.com/modelcontextprotocol/go-sdk/mcp net/http.Client",
	"github.com/modelcontextprotocol/go-sdk/mcp net/http.DefaultClient",
	"github.com/modelcontextprotocol/go-sdk/mcp os/exec.Cmd",
	"github.com/modelcontextprotocol/go-sdk/oauthex net/http.Client",
	"github.com/modelcontextprotocol/go-sdk/oauthex net/http.DefaultClient",
	"github.com/ncruces/go-sqlite3/internal/sqlite3_wrap golang.org/x/sys/windows.NewLazySystemDLL",
	"golang.org/x/oauth2 net/http.Client",
	"golang.org/x/oauth2 net/http.DefaultTransport",
	"golang.org/x/oauth2/internal net/http.Client",
	"golang.org/x/oauth2/internal net/http.DefaultClient",
}

type pkg struct {
	ImportPath, Dir string
	Standard        bool
	GoFiles         []string
	Module          *struct{ Path string }
}

// packages returns everything that is in the program for one system.
func packages(goos string) ([]pkg, error) {
	cmd := exec.Command("go", "list", "-deps", "-json=ImportPath,Dir,Standard,GoFiles,Module", module+"/cmd/moolah")
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0", "GOOS="+goos, "GOARCH=amd64")
	var failed bytes.Buffer
	cmd.Stderr = &failed
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("%w: %s", err, &failed)
	}
	var list []pkg
	for d := json.NewDecoder(bytes.NewReader(out)); ; {
		var p pkg
		if err := d.Decode(&p); errors.Is(err, io.EOF) {
			return list, nil
		} else if err != nil {
			return nil, err
		}
		if !p.Standard {
			list = append(list, p)
		}
	}
}

// named returns what a file names of the packages in reaches.
func named(t *testing.T, content any, file string) []string {
	t.Helper()
	tree, err := parser.ParseFile(token.NewFileSet(), file, content, parser.SkipObjectResolution)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	imported := map[string]string{}
	for _, i := range tree.Imports {
		from, err := strconv.Unquote(i.Path.Value)
		if err != nil {
			t.Fatal(err)
		}
		if reaches[from] == nil {
			continue
		}
		name := path.Base(from)
		if i.Name != nil {
			name = i.Name.Name
		}
		if name == "." {
			out = append(out, from+".*")
		}
		imported[name] = from
	}
	ast.Inspect(tree, func(n ast.Node) bool {
		s, ok := n.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		if x, ok := s.X.(*ast.Ident); ok {
			if from := imported[x.Name]; from != "" && reaches[from].MatchString(s.Sel.Name) {
				out = append(out, from+"."+s.Sel.Name)
			}
		}
		return true
	})
	return out
}

func TestNoNewConnection(t *testing.T) {
	t.Parallel()
	const advice = "\nThe program must not send anything to other computers. Look at each new place, and read the comment at the list in this test."
	names := map[string][]string{} // of files that several systems share
	foundOwn, foundOthers := map[string]int{}, map[string]bool{}
	systems := []string{"linux", "darwin", "windows"}
	lists, failures := make([][]pkg, len(systems)), make([]error, len(systems))
	var wg sync.WaitGroup
	for i, goos := range systems {
		wg.Go(func() { lists[i], failures[i] = packages(goos) })
	}
	wg.Wait()
	if err := errors.Join(failures...); err != nil {
		t.Fatal(err)
	}
	for _, list := range lists {
		here := map[string]int{}
		for _, p := range list {
			if p.Module != nil && p.Module.Path == "golang.org/x/sys" {
				continue // it only offers these calls
			}
			for _, file := range p.GoFiles {
				full := filepath.Join(p.Dir, file)
				if _, known := names[full]; !known {
					names[full] = named(t, nil, full)
				}
				for _, name := range names[full] {
					switch {
					case p.Module != nil && p.Module.Path == module:
						here[strings.TrimPrefix(p.ImportPath, module+"/")+"/"+file+" "+name]++
					case strings.HasPrefix(name, "github.com/") || strings.HasPrefix(name, "golang.org/x/oauth2"):
						// The parts of a library name each other.
					default:
						foundOthers[p.ImportPath+" "+name] = true
					}
				}
			}
		}
		for place, n := range here {
			foundOwn[place] = max(foundOwn[place], n)
		}
	}
	if !maps.Equal(foundOwn, own) {
		t.Errorf("in this program:\n%v\nknown:\n%v%s", foundOwn, own, advice)
	}
	if got := slices.Sorted(maps.Keys(foundOthers)); !slices.Equal(got, others) {
		t.Errorf("in packages of others:\n%s\nknown:\n%s%s", strings.Join(got, "\n"), strings.Join(others, "\n"), advice)
	}
}

// TestNamed checks the test above with code that it has to notice.
func TestNamed(t *testing.T) {
	t.Parallel()
	for code, want := range map[string]string{
		`import "net/http"; var a, _ = http.Get("https://example.com")`:                        "net/http.Get",
		`import web "net/http"; var a = new(web.Client)`:                                       "net/http.Client",
		`import . "net"; var a = Dialer{}`:                                                     "net.*",
		`import "net"; var a = (&net.Dialer{}).DialContext`:                                    "net.Dialer",
		`import "os/exec"; var a = exec.Command("curl")`:                                       "os/exec.Command",
		`import "github.com/modelcontextprotocol/go-sdk/mcp"; var a = mcp.NewClient(nil, nil)`: "github.com/modelcontextprotocol/go-sdk/mcp.NewClient",
		`import "net/http"; var a http.Handler`:                                                "",
	} {
		if got := strings.Join(named(t, "package a\n"+code, "a.go"), " "); got != want {
			t.Errorf("%s: %q", code, got)
		}
	}
}

var (
	// calls are the ways out of a page. The content security policy refuses
	// other addresses for most of them, but not for leaving the page.
	calls   = regexp.MustCompile(`\b(fetch|XMLHttpRequest|WebSocket|WebTransport|EventSource|sendBeacon|RTCPeerConnection|importScripts|window\.open)\b`)
	address = regexp.MustCompile(`(?i)\b(?:https?|wss?|ftp):/*[^\s"'` + "`" + `<>)]*|["'(=]//[a-z0-9][^\s"'` + "`" + `<>)]*`)
)

// TestPages looks for new requests and for addresses elsewhere in the pages.
func TestPages(t *testing.T) {
	t.Parallel()
	known := map[string]int{
		// The one way to the program itself.
		"src/api.ts fetch":  1,
		"src/main.ts fetch": 1,
		// It passes on the requests of the page, and adds none.
		"worker/sw.ts fetch": 3,
		// The example for a language model on this computer.
		"locales/de.json http://127.0.0.1:11434,":  1,
		"locales/en.json http://127.0.0.1:11434,":  1,
		"static/index.html http://127.0.0.1:11434": 1,
	}
	found := map[string]int{}
	for _, dir := range []string{"src", "worker", "static", "locales"} {
		root := filepath.Join("..", "..", "web")
		err := filepath.WalkDir(filepath.Join(root, dir), func(file string, e fs.DirEntry, err error) error {
			if err != nil || e.IsDir() || !slices.Contains([]string{".ts", ".js", ".css", ".html", ".json", ".svg", ".webmanifest"}, filepath.Ext(file)) {
				return err
			}
			content, err := os.ReadFile(file)
			if err != nil {
				return err
			}
			name, err := filepath.Rel(root, file)
			if err != nil {
				return err
			}
			for _, r := range []*regexp.Regexp{calls, address} {
				for _, match := range r.FindAllString(string(content), -1) {
					if match != "http://www.w3.org/2000/svg" { // a name, not an address
						found[filepath.ToSlash(name)+" "+match]++
					}
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if !maps.Equal(found, known) {
		t.Errorf("found:\n%v\nknown:\n%v\nThe pages must not reach other computers.", found, known)
	}
}

// Command history stores the data of the program as it is now, so that later
// versions can prove that they still update it (TestEveryEarlierSchema in
// internal/instance). Run "make history" before adding a migration.
//
// It starts the finished executable, records an invented household over the
// API like a browser would (package household), and stores the database without
// its encryption and compressed.
package main

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"log"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/ncruces/go-sqlite3/driver"
	_ "github.com/ncruces/go-sqlite3/vfs/adiantum"

	"github.com/pblumer/moolah/internal/vault"
	"github.com/pblumer/moolah/test/household"
)

const passphrase = "synthetic passphrase"

func main() {
	log.SetFlags(0)
	binary := flag.String("binary", "", "the executable to run")
	output := flag.String("output", "", "folder for schema-NN.db.gz")
	raw := flag.String("directory", "", "also copy the whole encrypted data directory into this new folder")
	flag.Parse()
	if *binary == "" || *output == "" || flag.NArg() > 0 {
		flag.Usage()
		os.Exit(2)
	}
	if err := run(*binary, *output, *raw); err != nil {
		log.Fatal(err)
	}
}

func run(binary, output, raw string) (err error) {
	work, err := os.MkdirTemp("", "history-*")
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, os.RemoveAll(work)) }()
	secret, data := filepath.Join(work, "passphrase"), filepath.Join(work, "data")
	if err := os.WriteFile(secret, []byte(passphrase), 0o600); err != nil {
		return err
	}
	options := []string{"--data-dir", data, "--passphrase-file", secret}
	if out, err := exec.Command(binary, append([]string{"init"}, options...)...).CombinedOutput(); err != nil {
		return fmt.Errorf("init: %w: %s", err, out)
	}
	schema, err := export(data, "")
	if err != nil {
		return err
	}
	if err := record(binary, options, data, schema); err != nil {
		return err
	}
	if raw != "" {
		if err := os.CopyFS(raw, os.DirFS(data)); err != nil {
			return err
		}
	}
	path := filepath.Join(output, fmt.Sprintf("schema-%02d.db.gz", schema))
	if _, err := export(data, path); err != nil {
		return err
	}
	log.Print(path)
	return nil
}

// export writes the database without encryption to a compressed file, unless
// path is empty, and returns its schema.
func export(data, path string) (schema int, err error) {
	keys, err := os.ReadFile(filepath.Join(data, "instance", "keys.json"))
	if err != nil {
		return 0, err
	}
	v, err := vault.Unlock(keys, passphrase)
	if err != nil {
		return 0, err
	}
	key := v.DatabaseKey()
	source := url.URL{Scheme: "file", Opaque: filepath.ToSlash(filepath.Join(data, "instance", "data.db")),
		RawQuery: url.Values{"vfs": {"adiantum"}, "hexkey": {hex.EncodeToString(key[:])}}.Encode()}
	db, err := driver.Open(source.String())
	if err != nil {
		return 0, err
	}
	defer func() { err = errors.Join(err, db.Close()) }()
	if err := db.QueryRow("SELECT count(*) FROM schema_migration").Scan(&schema); err != nil || path == "" {
		return schema, err
	}
	plain := filepath.Join(data, "plain.db")
	if _, err := db.Exec("VACUUM INTO ?", "file:"+filepath.ToSlash(plain)+"?vfs=os"); err != nil {
		return 0, err
	}
	content, err := os.ReadFile(plain)
	if err != nil {
		return 0, err
	}
	var out bytes.Buffer
	w, err := gzip.NewWriterLevel(&out, gzip.BestCompression)
	if err != nil {
		return 0, err
	}
	if _, err := w.Write(content); err != nil {
		return 0, err
	}
	if err := w.Close(); err != nil {
		return 0, err
	}
	return schema, os.WriteFile(path, out.Bytes(), 0o644)
}

// record runs the server and fills it.
func record(binary string, options []string, data string, schema int) (err error) {
	cmd := exec.Command(binary, append([]string{"serve", "--port", "0"}, options...)...)
	cmd.Stderr = os.Stderr
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	defer func() {
		stopped := cmd.Process.Signal(os.Interrupt)
		if stopped != nil { // Windows
			stopped = cmd.Process.Kill()
		}
		err = errors.Join(err, stopped, cmd.Wait())
	}()
	line, err := bufio.NewReader(stdout).ReadString('\n')
	if err != nil {
		return err
	}
	base := regexp.MustCompile(`http://127\.0\.0\.1:\d+`).FindString(line)
	link, err := os.ReadFile(filepath.Join(data, "setup-link"))
	if err != nil {
		return err
	}
	_, token, _ := strings.Cut(strings.TrimSpace(string(link)), "#setup=")

	return household.Record(base, token, schema, func(household.Call) {})
}

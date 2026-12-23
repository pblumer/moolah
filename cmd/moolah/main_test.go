package main

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"

	"github.com/pblumer/moolah/internal/instance"
	"github.com/pblumer/moolah/internal/vault"
)

func TestMain(m *testing.M) {
	vault.WorkFactor = 8
	instance.RestrictFileModes()
	os.Exit(m.Run())
}

// script answers prompts in order; nil means that there is no terminal.
type script struct {
	answers []func(output string) string
	output  *bytes.Buffer
}

func (s *script) interactive() bool { return s.answers != nil }

func (s *script) secret(string) (string, error) {
	if len(s.answers) == 0 {
		return "", errors.New("unexpected prompt")
	}
	answer := s.answers[0](s.output.String())
	s.answers = s.answers[1:]
	return answer, nil
}

func text(s string) func(string) string { return func(string) string { return s } }

func run(t *testing.T, answers []func(string) string, args ...string) (stdout, stderr string, err error) {
	t.Helper()
	var out, errOut bytes.Buffer
	a := app{stdout: &out, stderr: &errOut, ask: &script{answers: answers, output: &out}}
	err = a.run(t.Context(), args)
	return out.String(), errOut.String(), err
}

func secretFile(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "secret")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestVersion(t *testing.T) {
	out, _, err := run(t, nil, "version")
	if err != nil || !strings.Contains(out, "commit") {
		t.Fatalf("%q %v", out, err)
	}
}

func TestInvalidUsage(t *testing.T) {
	for _, args := range [][]string{
		{"unknown"}, {""}, {"serve", "extra"}, {"serve", "--listen", "0.0.0.0"}, {"--port", "x"},
		{"--listen", "0.0.0.0:7443", "--tls-cert", "a", "--tls-key", "b"}, {"--proxy-port", "7443"}, {"--public-url", ""},
		{"--public-url", "http://a.example"}, {"--public-url", "https://a.example", "--listen", "0.0.0.0:7443"},
		{"--public-url", "https://a.example", "--tls-cert", "a", "--tls-key", "b"},
		{"--public-url", "https://a.example", "--proxy-port", "1", "--listen", "0.0.0.0:7443", "--tls-cert", "a", "--tls-key", "b"},
		{"backup", "--data-dir", "x"}, {"restore", "--data-dir", "x"}, {"init", "--passphrase", "secret"},
		{"structure"}, {"structure", "--data-dir", "x"},
	} {
		_, stderr, err := run(t, nil, args...)
		if !errors.Is(err, errUsage) {
			t.Errorf("%q: err = %v, want usage error", args, err)
		}
		if stderr == "" {
			t.Errorf("%q: no explanation printed", args)
		}
	}
}

var recoveryKey = regexp.MustCompile(`AGE-SECRET-KEY-\S+`)

func TestInteractiveLifecycle(t *testing.T) {
	root := t.TempDir()
	data := filepath.Join(root, "data")
	const pass = "synthetic passphrase"
	last6 := func(output string) string {
		key := recoveryKey.FindString(output)
		return key[len(key)-6:]
	}

	if _, _, err := run(t, []func(string) string{text(pass), text("typo")}, "init", "--data-dir", data); err == nil {
		t.Fatal("different passphrases accepted")
	}
	no := text("no")
	if _, _, err := run(t, []func(string) string{text(pass), text(pass), no, no, no}, "init", "--data-dir", data); err == nil {
		t.Fatal("setup finished without confirmation")
	}
	if ok, _ := instance.IsSetUp(data); ok {
		t.Fatal("unconfirmed setup left an instance")
	}
	out, _, err := run(t, []func(string) string{text(pass), text(pass), no, last6}, "init", "--data-dir", data)
	if err != nil {
		t.Fatal(err)
	}
	key := recoveryKey.FindString(out)

	if _, _, err := run(t, nil, "init", "--data-dir", data); !errors.Is(err, instance.ErrExists) {
		t.Errorf("second init: %v", err)
	}
	file := filepath.Join(root, "a.backup")
	if _, _, err := run(t, []func(string) string{text(pass)}, "backup", "--data-dir", data, "--output", file); err != nil {
		t.Fatal(err)
	}
	if _, _, err := run(t, []func(string) string{text(key), text("second passphrase"), text("second passphrase")},
		"passphrase", "--recovery", "--data-dir", data); err != nil {
		t.Fatal(err)
	}
	if _, _, err := run(t, nil, "serve", "--port", "0", "--data-dir", data, "--passphrase-file", secretFile(t, pass)); !errors.Is(err, vault.ErrWrongSecret) {
		t.Errorf("serve with the old passphrase: %v", err)
	}
	restored := filepath.Join(root, "restored")
	if _, _, err := run(t, []func(string) string{text(pass)}, "restore", "--data-dir", restored, "--input", file); err != nil {
		t.Fatal(err)
	}
	if ok, err := instance.IsSetUp(restored); !ok {
		t.Fatal(err)
	}
}

func TestWithoutTerminal(t *testing.T) {
	data := filepath.Join(t.TempDir(), "data")
	if _, _, err := run(t, nil, "init", "--data-dir", data); err == nil || !strings.Contains(err.Error(), passphraseOption) {
		t.Fatalf("no hint about the option: %v", err)
	}
	if _, _, err := run(t, nil, "init", "--data-dir", data, "--passphrase-file", secretFile(t, "synthetic passphrase\r\n")); err != nil {
		t.Fatal(err)
	}
	for _, command := range []string{"backup", "passphrase"} {
		missing := filepath.Join(t.TempDir(), "missing")
		_, _, err := run(t, nil, command, "--data-dir", missing, "--output", "x")
		if command == "passphrase" {
			_, _, err = run(t, nil, command, "--data-dir", missing)
		}
		if !errors.Is(err, instance.ErrNotSetUp) {
			t.Errorf("%s: %v", command, err)
		}
		if _, err := os.Stat(missing); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s created a directory for a mistyped path", command)
		}
	}
	if _, _, err := run(t, nil, "passphrase", "--data-dir", data,
		"--passphrase-file", secretFile(t, "synthetic passphrase"),
		"--new-passphrase-file", secretFile(t, "second passphrase")); err != nil {
		t.Fatal(err)
	}
}

func TestSecretFile(t *testing.T) {
	if got, err := readSecretFile(secretFile(t, " a b \n\n")); err != nil || got != " a b \n" {
		t.Errorf("%q %v", got, err)
	}
	if _, err := readSecretFile(secretFile(t, strings.Repeat("x", maxSecretBytes+1))); err == nil {
		t.Error("huge file accepted")
	}
	if runtime.GOOS != "windows" {
		path := secretFile(t, "x")
		if err := os.Chmod(path, 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := readSecretFile(path); err == nil {
			t.Error("file readable by others accepted")
		}
	}
}

func TestStructure(t *testing.T) {
	input, report := secretFile(t, "Datum;Betrag\n17.03.2026;4711.00\n"), filepath.Join(t.TempDir(), "report.txt")
	shown, _, err := run(t, nil, "structure", "--input", input)
	if err != nil || !strings.Contains(shown, "[Datum] [Betrag]") || strings.Contains(shown, "4711") {
		t.Fatalf("%q %v", shown, err)
	}
	if _, _, err := run(t, nil, "structure", "--input", input, "--output", report); err != nil {
		t.Fatal(err)
	}
	if written, err := os.ReadFile(report); err != nil || string(written) != shown {
		t.Fatalf("%q %v", written, err)
	}
	if _, _, err := run(t, nil, "structure", "--input", report, "--output", input); err == nil {
		t.Fatal("an existing file was overwritten")
	}
}

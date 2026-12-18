package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"runtime"
	"strings"

	"golang.org/x/term"
)

const maxSecretBytes = 4 << 10

// prompter asks the person at the terminal.
type prompter interface {
	// secret reads a line without showing it.
	secret(prompt string) (string, error)
	// interactive reports whether anybody can answer.
	interactive() bool
}

type terminal struct {
	in  *os.File
	out io.Writer
}

func newTerminal(in *os.File, out io.Writer) terminal { return terminal{in, out} }

func (t terminal) interactive() bool { return term.IsTerminal(int(t.in.Fd())) }

func (t terminal) secret(prompt string) (string, error) {
	_, _ = fmt.Fprint(t.out, prompt+": ")
	line, err := term.ReadPassword(int(t.in.Fd()))
	_, _ = fmt.Fprintln(t.out)
	return string(line), err
}

// readSecret takes a secret from a file, or asks for it. Secrets are never
// accepted as arguments, because other users can see those.
func (a app) readSecret(file, option, prompt string) (string, error) {
	if file != "" {
		return readSecretFile(file)
	}
	if !a.ask.interactive() {
		return "", fmt.Errorf("no terminal to ask for the %s; use %s", strings.ToLower(prompt), option)
	}
	return a.ask.secret(prompt)
}

func (a app) newPassphrase(file, option string) (string, error) {
	return a.newSecret(file, option, "passphrase")
}

// newSecret asks twice, because a typing error would lock the person out.
func (a app) newSecret(file, option, kind string) (string, error) {
	first, err := a.readSecret(file, option, "New "+kind)
	if err != nil || file != "" {
		return first, err
	}
	second, err := a.ask.secret("Repeat the new " + kind)
	if err != nil {
		return "", err
	}
	if first != second {
		return "", errors.New("the two entries differ")
	}
	return first, nil
}

func readSecretFile(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil {
		return "", err
	}
	if runtime.GOOS != "windows" && info.Mode().IsRegular() && info.Mode().Perm()&0o077 != 0 {
		return "", fmt.Errorf("other users can access %s; restrict it with: chmod 600", path)
	}
	data, err := io.ReadAll(io.LimitReader(f, maxSecretBytes+1))
	if err != nil {
		return "", err
	}
	if len(data) > maxSecretBytes {
		return "", fmt.Errorf("%s is too large for a secret", path)
	}
	// Editors add one line ending; anything else belongs to the secret.
	return strings.TrimSuffix(strings.TrimSuffix(string(data), "\n"), "\r"), nil
}

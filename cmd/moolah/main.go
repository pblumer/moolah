// Command moolah runs the local instance.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"

	"golang.org/x/term"

	"github.com/pblumer/moolah/internal/branding"
	"github.com/pblumer/moolah/internal/buildinfo"
	"github.com/pblumer/moolah/internal/instance"
	"github.com/pblumer/moolah/internal/notices"
	"github.com/pblumer/moolah/internal/pdftext"
)

const usage = `Usage: %s [command] [options]

Commands:
  serve       start the application (default)
  init        create a new encrypted data directory
  backup      write an encrypted backup to a new file
  restore     create a data directory from a backup
  check       look for mistakes in the data, without changing it
  compare     tell whether two data directories contain the same
  passphrase  change the passphrase, or reset it with the recovery key
  password    set a new sign-in password for a person
  structure   describe how a statement file is built, without its content
  mcp         connect an MCP client over stdio to a running instance, as an agent
  version     show the version
  licenses    show the licenses of this program and its components

Use "%[1]s COMMAND -h" for the options of a command.
`

var errUsage = errors.New("invalid usage")

// app holds what commands need from their surroundings.
type app struct {
	stdin          io.Reader
	stdout, stderr io.Writer
	ask            prompter
	visible        bool // stdout is a terminal, so secrets do not end in a log
}

func main() {
	pdftext.RunIfAsked()
	instance.RestrictFileModes()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	a := app{stdin: os.Stdin, stdout: os.Stdout, stderr: os.Stderr, ask: newTerminal(os.Stdin, os.Stderr),
		visible: term.IsTerminal(int(os.Stdout.Fd()))}
	switch err := a.run(ctx, os.Args[1:]); {
	case err == nil:
	case errors.Is(err, errUsage):
		os.Exit(2)
	default:
		fmt.Fprintf(os.Stderr, "%s: %v\n", branding.Command, err)
		os.Exit(1)
	}
}

func (a app) run(ctx context.Context, args []string) error {
	command := "serve"
	if len(args) > 0 && (args[0] == "" || args[0][0] != '-') {
		command, args = args[0], args[1:]
	}
	switch command {
	case "serve":
		return a.serve(ctx, args)
	case "init":
		return a.init(ctx, args)
	case "backup":
		return a.backup(ctx, args)
	case "restore":
		return a.restore(ctx, args)
	case "check":
		return a.check(ctx, args)
	case "compare":
		return a.compare(ctx, args)
	case "passphrase":
		return a.passphrase(args)
	case "password":
		return a.password(ctx, args)
	case "structure":
		return a.structure(ctx, args)
	case "mcp":
		return a.mcp(ctx, args)
	case "version":
		a.printf("%s %s\n", branding.Name, buildinfo.String())
		return nil
	case "licenses":
		a.printf("%s", notices.Text)
		return nil
	case "help":
		a.printf(usage, branding.Command)
		return nil
	default:
		_, _ = fmt.Fprintf(a.stderr, "unknown command %q\n\n", command)
		_, _ = fmt.Fprintf(a.stderr, usage, branding.Command)
		return errUsage
	}
}

func (a app) printf(format string, args ...any) { _, _ = fmt.Fprintf(a.stdout, format, args...) }

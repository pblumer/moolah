// Command moolah runs the local instance.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"

	"github.com/pblumer/moolah/internal/branding"
	"github.com/pblumer/moolah/internal/buildinfo"
	"github.com/pblumer/moolah/internal/transport/httpserver"
	"github.com/pblumer/moolah/web"
)

const defaultPort = 7420

var errUsage = errors.New("invalid usage")

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	switch err := run(ctx, os.Args[1:], os.Stdout, os.Stderr); {
	case err == nil:
	case errors.Is(err, errUsage):
		os.Exit(2)
	default:
		fmt.Fprintf(os.Stderr, "%s: %v\n", branding.Command, err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	command := "serve"
	if len(args) > 0 && (args[0] == "" || args[0][0] != '-') {
		command, args = args[0], args[1:]
	}
	switch command {
	case "serve":
		return serve(ctx, args, stdout, stderr)
	case "version":
		_, err := fmt.Fprintln(stdout, branding.Name, buildinfo.String())
		return err
	default:
		_, _ = fmt.Fprintf(stderr, "unknown command %q\nUsage: %s [serve [--port N] | version]\n", command, branding.Command)
		return errUsage
	}
}

func serve(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	flags := flag.NewFlagSet(branding.Command+" serve", flag.ContinueOnError)
	flags.SetOutput(stderr)
	port := flags.Int("port", defaultPort, "loopback port; 0 selects a free one")
	switch err := flags.Parse(args); {
	case errors.Is(err, flag.ErrHelp):
		return nil
	case err != nil: // the flag package has already printed the reason
		return errUsage
	case flags.NArg() > 0:
		_, _ = fmt.Fprintf(stderr, "unexpected argument %q\n", flags.Arg(0))
		return errUsage
	}

	ln, err := httpserver.Listen(*port)
	if err != nil {
		return err
	}
	_, _ = fmt.Fprintf(stdout, "%s is running at http://%s/\n", branding.Name, ln.Addr())
	return httpserver.Serve(ctx, ln, web.Assets())
}

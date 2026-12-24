package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"

	application "github.com/pblumer/moolah/internal/app"
	"github.com/pblumer/moolah/internal/branding"
	"github.com/pblumer/moolah/internal/identity"
	"github.com/pblumer/moolah/internal/instance"
	"github.com/pblumer/moolah/internal/privatefile"
	"github.com/pblumer/moolah/internal/structure"
	"github.com/pblumer/moolah/internal/transport/httpserver"
	"github.com/pblumer/moolah/internal/vault"
	"github.com/pblumer/moolah/web"
)

const (
	defaultPort = 7420

	passphraseOption    = "--passphrase-file"
	newPassphraseOption = "--new-passphrase-file"
	recoveryOption      = "--recovery-key-file"
)

// options are shared by the commands; each registers those it understands.
type options struct {
	*flag.FlagSet
	dataDir, passphraseFile string
}

func (a app) options(command string) *options {
	o := &options{FlagSet: flag.NewFlagSet(branding.Command+" "+command, flag.ContinueOnError)}
	o.SetOutput(a.stderr)
	o.StringVar(&o.dataDir, "data-dir", "", "data directory (default depends on the system)")
	o.StringVar(&o.passphraseFile, passphraseOption[2:], "", "read the passphrase from this file instead of asking")
	return o
}

// parse returns false if the command should end without an error.
func (a app) parse(o *options, args []string) (bool, error) {
	switch err := o.Parse(args); {
	case errors.Is(err, flag.ErrHelp):
		return false, nil
	case err != nil: // the flag package has already printed the reason
		return false, errUsage
	case o.NArg() > 0:
		_, _ = fmt.Fprintf(a.stderr, "unexpected argument %q\n", o.Arg(0))
		return false, errUsage
	}
	if o.dataDir == "" && o.Lookup("data-dir") != nil {
		path, err := instance.DefaultPath()
		if err != nil {
			return false, err
		}
		o.dataDir = path
	}
	return true, nil
}

func (a app) required(value, option string) error {
	if value == "" {
		_, _ = fmt.Fprintf(a.stderr, "%s is required\n", option)
		return errUsage
	}
	return nil
}

func (a app) serve(ctx context.Context, args []string) (err error) {
	o := a.options("serve")
	port := o.Int("port", defaultPort, "loopback port; 0 selects a free one")
	others := o.remote()
	if ok, err := a.parse(o, args); !ok {
		return err
	}
	ln, err := httpserver.Listen(*port)
	if err != nil {
		return err
	}
	defer func() { _ = ln.Close() }()
	remoteLn, remote, err := others.open(a, o)
	if err != nil {
		return err
	}
	if remoteLn != nil {
		defer func() { _ = remoteLn.Close() }()
	}
	dir, err := instance.Acquire(o.dataDir)
	if err != nil {
		return err
	}
	running := application.New(dir)
	defer func() { err = errors.Join(err, running.Close()) }()

	// Without this option the browser asks for the passphrase.
	if o.passphraseFile != "" {
		passphrase, err := readSecretFile(o.passphraseFile)
		if err != nil {
			return err
		}
		if _, err := running.Unlock(ctx, passphrase); errors.Is(err, application.ErrWrongState) {
			return fmt.Errorf("%s: %w", o.dataDir, instance.ErrNotSetUp)
		} else if err != nil {
			return err
		}
	}
	token, err := running.SetupToken(ctx)
	if err != nil {
		return err
	}
	address, notice := "http://"+ln.Addr().String()+"/", ""
	if token != "" {
		// The fragment is not sent to servers, so it cannot end up in logs.
		link := address + "#setup=" + token
		notice = fmt.Sprintf("Open this link within 30 minutes to set it up: %s\n", link)
		if !a.visible {
			path, err := running.WriteSetupLink(link)
			if err != nil {
				return err
			}
			notice = fmt.Sprintf("The setup link is in %s for 30 minutes.\n", path)
		}
	}
	a.printf("%s is running at %s\n%s%s", branding.Name, address, notice, others.notice(remoteLn, remote))
	return httpserver.Serve(ctx, ln, remoteLn, httpserver.Config{Assets: web.Assets(), App: running, Remote: remote})
}

// open locks the data directory and unlocks the instance.
func (a app) open(ctx context.Context, o *options) (*instance.Instance, func() error, error) {
	dir, err := acquireExisting(o.dataDir)
	if err != nil {
		return nil, nil, err
	}
	passphrase, err := a.readSecret(o.passphraseFile, passphraseOption, "Passphrase")
	if err != nil {
		return nil, nil, errors.Join(err, dir.Release())
	}
	i, err := dir.Open(ctx, passphrase)
	if err != nil {
		return nil, nil, errors.Join(err, dir.Release())
	}
	return i, dir.Release, nil
}

// acquireExisting avoids creating a directory because of a mistyped path.
func acquireExisting(path string) (*instance.Dir, error) {
	ok, err := instance.IsSetUp(path)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, fmt.Errorf("%s: %w", path, instance.ErrNotSetUp)
	}
	return instance.Acquire(path)
}

func (a app) init(ctx context.Context, args []string) (err error) {
	o := a.options("init")
	if ok, err := a.parse(o, args); !ok {
		return err
	}
	if ok, err := instance.IsSetUp(o.dataDir); ok || err != nil {
		return errors.Join(err, fmt.Errorf("%s: %w", o.dataDir, instance.ErrExists))
	}
	dir, err := instance.Acquire(o.dataDir)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, dir.Release()) }()
	passphrase, err := a.newPassphrase(o.passphraseFile, passphraseOption)
	if err != nil {
		return err
	}
	v, recoveryKey, err := vault.New(passphrase)
	if err != nil {
		return err
	}
	if err := a.confirmRecoveryKey(recoveryKey); err != nil {
		return err
	}
	if err := dir.Setup(ctx, v, nil); err != nil {
		return err
	}
	a.printf("The encrypted data directory %s is ready.\n", o.dataDir)
	return nil
}

func (a app) confirmRecoveryKey(key string) error {
	a.printf(`Recovery key, shown only this once:

  %s

Keep it outside this computer. It opens your data and backups if you forget the
passphrase. If you lose both, nobody can recover your data.

`, key)
	if !a.ask.interactive() {
		return nil // the caller has to store the output
	}
	for range 3 {
		answer, err := a.ask.secret("Type the last 6 characters of the recovery key to confirm that you saved it")
		if err != nil {
			return err
		}
		if answer == application.Confirmation(key) {
			return nil
		}
		_, _ = fmt.Fprintln(a.stderr, "That does not match.")
	}
	return errors.New("not confirmed; nothing was created")
}

func (a app) backup(ctx context.Context, args []string) (err error) {
	o := a.options("backup")
	output := o.String("output", "", "backup file to create")
	if ok, err := a.parse(o, args); !ok {
		return err
	}
	if err := a.required(*output, "--output"); err != nil {
		return err
	}
	i, release, err := a.open(ctx, o)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, i.Close(), release()) }()
	if err := i.Backup(ctx, *output); err != nil {
		return err
	}
	a.printf("Backup written and verified: %s\n", *output)
	return nil
}

func (a app) restore(ctx context.Context, args []string) (err error) {
	o := a.options("restore")
	input := o.String("input", "", "backup file to read")
	useRecovery := o.Bool("recovery", false, "use the recovery key and set a new passphrase")
	recoveryFile := o.String(recoveryOption[2:], "", "read the recovery key from this file (implies --recovery)")
	newFile := o.String(newPassphraseOption[2:], "", "read the new passphrase from this file")
	if ok, err := a.parse(o, args); !ok {
		return err
	}
	if err := a.required(*input, "--input"); err != nil {
		return err
	}
	f, err := os.Open(*input)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	if ok, err := instance.IsSetUp(o.dataDir); ok || err != nil {
		return errors.Join(err, fmt.Errorf("%s: %w", o.dataDir, instance.ErrExists))
	}

	var secret instance.Secret
	if *useRecovery || *recoveryFile != "" {
		if secret.RecoveryKey, err = a.readSecret(*recoveryFile, recoveryOption, "Recovery key"); err != nil {
			return err
		}
		if secret.NewPassphrase, err = a.newPassphrase(*newFile, newPassphraseOption); err != nil {
			return err
		}
	} else if secret.Passphrase, err = a.readSecret(o.passphraseFile, passphraseOption, "Passphrase of the backup"); err != nil {
		return err
	}

	dir, err := instance.Acquire(o.dataDir)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, dir.Release()) }()
	if err := dir.Restore(ctx, f, secret); err != nil {
		return err
	}
	a.printf("Restored to %s\nIt makes no regular backups until the administrator chooses a folder for them.\n", o.dataDir)
	return nil
}

func (a app) passphrase(args []string) (err error) {
	o := a.options("passphrase")
	useRecovery := o.Bool("recovery", false, "use the recovery key instead of the current passphrase")
	recoveryFile := o.String(recoveryOption[2:], "", "read the recovery key from this file (implies --recovery)")
	newFile := o.String(newPassphraseOption[2:], "", "read the new passphrase from this file")
	if ok, err := a.parse(o, args); !ok {
		return err
	}
	dir, err := acquireExisting(o.dataDir)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, dir.Release()) }()

	change, file, option, prompt := dir.ChangePassphrase, o.passphraseFile, passphraseOption, "Current passphrase"
	if *useRecovery || *recoveryFile != "" {
		change, file, option, prompt = dir.ResetPassphrase, *recoveryFile, recoveryOption, "Recovery key"
	}
	current, err := a.readSecret(file, option, prompt)
	if err != nil {
		return err
	}
	replacement, err := a.newPassphrase(*newFile, newPassphraseOption)
	if err != nil {
		return err
	}
	if err := change(current, replacement); err != nil {
		return err
	}
	a.printf("The passphrase was changed. Earlier backups still open with the previous one.\n")
	return nil
}

// password sets a forgotten sign-in password. Whoever can unlock the data may
// do this; see ADR-0008.
func (a app) password(ctx context.Context, args []string) (err error) {
	o := a.options("password")
	name := o.String("login", "", "name of the person")
	newFile := o.String("new-password-file", "", "read the new password from this file")
	if ok, err := a.parse(o, args); !ok {
		return err
	}
	if err := a.required(*name, "--login"); err != nil {
		return err
	}
	i, release, err := a.open(ctx, o)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, i.Close(), release()) }()
	password, err := a.newSecret(*newFile, "--new-password-file", "password")
	if err != nil {
		return err
	}
	err = identity.NewService(i.Store()).ResetPassword(ctx, *name, password)
	if errors.Is(err, identity.ErrNotFound) {
		return fmt.Errorf("nobody has the name %q", *name)
	}
	if err != nil {
		return err
	}
	a.printf("The password was changed and all sessions of this person ended.\n")
	return nil
}

// structure works without a data directory and sends nothing anywhere.
func (a app) structure(ctx context.Context, args []string) (err error) {
	o := &options{FlagSet: flag.NewFlagSet(branding.Command+" structure", flag.ContinueOnError)}
	o.SetOutput(a.stderr)
	input := o.String("input", "", "statement file to describe")
	output := o.String("output", "", "report file to create (default: show the report)")
	if ok, err := a.parse(o, args); !ok {
		return err
	}
	if err := a.required(*input, "--input"); err != nil {
		return err
	}
	in, err := os.Open(*input)
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()
	report, err := structure.Describe(ctx, in)
	if err != nil {
		return err
	}
	if *output == "" {
		a.printf("%s", report)
		return nil
	}
	out, err := privatefile.Create(*output)
	if err != nil {
		return err
	}
	if _, err := out.WriteString(report); err != nil {
		return errors.Join(err, out.Close())
	}
	if err := out.Close(); err != nil {
		return err
	}
	a.printf("Report written: %s\nRead it before you pass it on.\n", *output)
	return nil
}

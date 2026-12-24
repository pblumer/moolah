package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/pblumer/moolah/internal/instance"
	"github.com/pblumer/moolah/internal/storage/sqlite"
	"github.com/pblumer/moolah/internal/vault"
)

// check reads the whole data and changes nothing.
func (a app) check(ctx context.Context, args []string) (err error) {
	o := a.options("check")
	if ok, err := a.parse(o, args); !ok {
		return err
	}
	dir, err := acquireExisting(o.dataDir)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, dir.Release()) }()
	passphrase, err := a.readSecret(o.passphraseFile, passphraseOption, "Passphrase")
	if err != nil {
		return err
	}
	store, err := dir.OpenToRead(ctx, passphrase)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, store.Close()) }()
	found, err := store.Examine(ctx)
	if err != nil {
		return err
	}
	if len(found.Counts) > 0 {
		var counts []string
		for _, c := range found.Counts {
			counts = append(counts, fmt.Sprintf("%d %s", c.Number, c.Name))
		}
		a.printf("Read: %s\n", strings.Join(counts, ", "))
	}
	for _, p := range found.Problems {
		a.printf("Problem: %d %s\n", p.Count, p.What)
		for _, e := range p.Examples {
			a.printf("  %s\n", e)
		}
	}
	if len(found.Problems) > 0 {
		return errors.New("the data has problems; nothing was changed. Keep earlier backups")
	}
	if found.Version < found.Current {
		a.printf("No problems found, but an earlier version of this program wrote the data.\nStart the program with it once, which updates it. Then this command checks the entries, too.\n")
		return nil
	}
	a.printf("No problems found.\n")
	return nil
}

// compare opens two data directories, for example one and what was restored
// from its backup.
func (a app) compare(ctx context.Context, args []string) (err error) {
	o := a.options("compare")
	other := o.String("other", "", "the data directory to compare with")
	otherFile := o.String("other-passphrase-file", "", "read the passphrase of the other directory from this file, if it differs")
	if ok, err := a.parse(o, args); !ok {
		return err
	}
	if err := a.required(*other, "--other"); err != nil {
		return err
	}
	if a, err := os.Stat(o.dataDir); err == nil {
		if b, err := os.Stat(*other); err == nil && os.SameFile(a, b) {
			return errors.New("this is twice the same directory")
		}
	}
	first, err := acquireExisting(o.dataDir)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, first.Release()) }()
	second, err := acquireExisting(*other)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, second.Release()) }()

	passphrase, err := a.readSecret(o.passphraseFile, passphraseOption, "Passphrase")
	if err != nil {
		return err
	}
	x, err := first.OpenToRead(ctx, passphrase)
	if err != nil {
		return fmt.Errorf("%s: %w", o.dataDir, err)
	}
	defer func() { err = errors.Join(err, x.Close()) }()
	y, err := a.openOther(ctx, second, passphrase, *otherFile)
	if err != nil {
		return fmt.Errorf("%s: %w", *other, err)
	}
	defer func() { err = errors.Join(err, y.Close()) }()

	all, err := sqlite.Compare(ctx, x, y)
	if err != nil {
		return err
	}
	same := true
	for _, d := range all {
		name := strings.ReplaceAll(d.Table, "_", " ")
		if d.Same() {
			a.printf("%s: the same (%d)\n", name, d.First)
			continue
		}
		same = false
		a.printf("%s: %d only in the first, %d only in the second, %d different (of %d and %d)\n",
			name, d.OnlyFirst, d.OnlySecond, d.Changed, d.First, d.Second)
		for _, e := range d.Examples {
			a.printf("  %s\n", e)
		}
	}
	if !same {
		return errors.New("the two directories do not contain the same")
	}
	a.printf("The two directories contain the same.\n")
	return nil
}

// openOther tries the same passphrase first, because a restored backup usually
// has it.
func (a app) openOther(ctx context.Context, dir *instance.Dir, passphrase, file string) (*sqlite.Store, error) {
	if file == "" {
		store, err := dir.OpenToRead(ctx, passphrase)
		if !errors.Is(err, vault.ErrWrongSecret) || !a.ask.interactive() {
			return store, err
		}
	}
	passphrase, err := a.readSecret(file, "--other-passphrase-file", "Passphrase of the other directory")
	if err != nil {
		return nil, err
	}
	return dir.OpenToRead(ctx, passphrase)
}

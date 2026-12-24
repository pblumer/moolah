// Package instance manages the data directory: setup, unlocking, backup and
// restore.
//
// Layout:
//
//	lock               held while a process uses the directory
//	instance/keys.json key data, see package vault
//	instance/data.db   encrypted database
//	backups/           backups made before a schema change
//	setup-link         address for creating the owner, only while it is needed
//
// A new instance is prepared in .setup and appears through one rename, so an
// interrupted setup or restore never leaves a half-finished instance.
package instance

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"time"
	"uuid"

	"github.com/pblumer/moolah/internal/branding"
	"github.com/pblumer/moolah/internal/storage/sqlite"
	"github.com/pblumer/moolah/internal/vault"
)

const (
	lockName     = "lock"
	instanceName = "instance"
	setupName    = ".setup"
	backupsName  = "backups"
	linkName     = "setup-link"
	keysName     = "keys.json"
	databaseName = "data.db"
)

var (
	ErrInUse       = errors.New("the data directory is in use by another process")
	ErrNotPrivate  = errors.New("other users can access the data directory; restrict it with: chmod 700")
	ErrNotEmpty    = errors.New("the directory contains other files; choose an empty or new one")
	ErrExists      = errors.New("the data directory already contains an instance")
	ErrNotSetUp    = errors.New("the data directory contains no instance")
	errNoDirectory = errors.New("no default data directory on this system; use --data-dir")
)

// DefaultPath returns the usual place for application data on this system.
func DefaultPath() (string, error) {
	var base, name string
	switch runtime.GOOS {
	case "windows":
		base, name = os.Getenv("LOCALAPPDATA"), branding.Name
	case "darwin":
		name = branding.Name
		if home, err := os.UserHomeDir(); err == nil {
			base = filepath.Join(home, "Library", "Application Support")
		}
	default:
		name = branding.Command
		base = os.Getenv("XDG_DATA_HOME")
		if home, err := os.UserHomeDir(); err == nil && !filepath.IsAbs(base) {
			base = filepath.Join(home, ".local", "share")
		}
	}
	if !filepath.IsAbs(base) {
		return "", errNoDirectory
	}
	return filepath.Join(base, name), nil
}

// IsSetUp reports whether path contains an instance, without changing anything.
func IsSetUp(path string) (bool, error) {
	_, err := os.Stat(filepath.Join(path, instanceName, keysName))
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}

// Dir is a data directory locked by this process.
type Dir struct {
	path string
	lock *os.File
}

// Acquire locks a data directory and creates it if necessary. It refuses a
// directory with unrelated content.
func Acquire(path string) (*Dir, error) {
	path, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(path, 0o700); err != nil {
		return nil, fmt.Errorf("create data directory: %w", err)
	}
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(path)
	if err != nil {
		return nil, err
	}
	for _, e := range entries {
		switch e.Name() {
		case lockName, instanceName, setupName, backupsName, linkName:
		default:
			return nil, fmt.Errorf("%s: %w", path, ErrNotEmpty)
		}
	}
	if err := checkPrivate(info); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	f, err := os.OpenFile(filepath.Join(path, lockName), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, fmt.Errorf("lock data directory: %w", err)
	}
	if err := lockFile(f); err != nil {
		return nil, errors.Join(fmt.Errorf("%s: %w", path, err), f.Close())
	}
	return &Dir{path: path, lock: f}, nil
}

// Path returns the absolute path of the directory.
func (d *Dir) Path() string { return d.path }

// IsSetUp reports whether the directory contains an instance.
func (d *Dir) IsSetUp() (bool, error) { return IsSetUp(d.path) }

// Release lets other processes use the directory. The lock file stays: removing
// it could let two processes hold different locks.
func (d *Dir) Release() error { return d.lock.Close() }

func (d *Dir) file(parts ...string) string {
	return filepath.Join(append([]string{d.path}, parts...)...)
}

// Setup creates a new instance with the secrets in v. fill may add initial
// data; if it fails, nothing is created.
func (d *Dir) Setup(ctx context.Context, v *vault.Vault, fill func(*sqlite.Store) error) error {
	return d.build(func(stage string) error {
		store, err := sqlite.Create(ctx, filepath.Join(stage, databaseName), v.DatabaseKey())
		if err != nil {
			return err
		}
		err = errors.Join(store.SetInstanceID(ctx, uuid.New()), store.AuditSystem(ctx, "instance.created"))
		if err == nil && fill != nil {
			err = fill(store)
		}
		if err := errors.Join(err, store.Close()); err != nil {
			return err
		}
		return writeKeys(stage, v)
	})
}

// build runs prepare in an empty staging directory and publishes the result.
func (d *Dir) build(prepare func(stage string) error) error {
	if _, err := os.Lstat(d.file(instanceName)); !errors.Is(err, os.ErrNotExist) {
		return ErrExists
	}
	stage := d.file(setupName)
	if err := os.RemoveAll(stage); err != nil { // left by an interrupted attempt
		return err
	}
	if err := os.Mkdir(stage, 0o700); err != nil {
		return err
	}
	err := prepare(stage)
	if err == nil {
		err = syncDir(stage)
	}
	if err == nil {
		err = os.Rename(stage, d.file(instanceName))
	}
	if err != nil {
		return errors.Join(err, os.RemoveAll(stage))
	}
	return syncDir(d.path)
}

// Instance is an unlocked instance.
type Instance struct {
	dir   *Dir
	vault *vault.Vault
	store *sqlite.Store
}

// Open unlocks the instance and updates its schema. Existing data is backed up
// before the schema changes.
func (d *Dir) Open(ctx context.Context, passphrase string) (*Instance, error) {
	data, err := d.readKeys()
	if err != nil {
		return nil, err
	}
	v, err := vault.Unlock(data, passphrase)
	if err != nil {
		return nil, err
	}
	return d.OpenWith(ctx, v)
}

// OpenWith is like Open for secrets that are already unlocked.
func (d *Dir) OpenWith(ctx context.Context, v *vault.Vault) (*Instance, error) {
	store, err := sqlite.Open(ctx, d.file(instanceName, databaseName), v.DatabaseKey())
	if err != nil {
		return nil, err
	}
	i := &Instance{dir: d, vault: v, store: store}
	if err := d.removeWork(); err != nil {
		return nil, errors.Join(err, store.Close())
	}
	before, err := store.SchemaVersion(ctx)
	if err != nil {
		return nil, errors.Join(err, store.Close())
	}
	var made string
	err = store.Migrate(ctx, func() error {
		if err := os.MkdirAll(d.file(backupsName), 0o700); err != nil {
			return err
		}
		path := d.file(backupsName, "before-migration-"+time.Now().UTC().Format("20060102T150405.000Z")+".backup")
		if err := i.Backup(ctx, path); err != nil {
			return err
		}
		made = path
		return nil
	})
	switch {
	case err != nil:
		// If nothing changed, the copy says nothing new, and trying again and
		// again would fill the disk.
		if now, failed := store.SchemaVersion(ctx); made != "" && failed == nil && now == before {
			err = errors.Join(err, os.Remove(made))
		}
	case made != "":
		err = d.thinMigrationBackups()
	}
	if err != nil {
		return nil, errors.Join(err, store.Close())
	}
	return i, nil
}

// OpenToRead unlocks an instance without updating or changing it, for checks.
func (d *Dir) OpenToRead(ctx context.Context, passphrase string) (*sqlite.Store, error) {
	data, err := d.readKeys()
	if err != nil {
		return nil, err
	}
	v, err := vault.Unlock(data, passphrase)
	if err != nil {
		return nil, err
	}
	store, err := sqlite.OpenToRead(ctx, d.file(instanceName, databaseName), v.DatabaseKey())
	if errors.Is(err, sqlite.ErrWrongKey) { // the key belongs to it, so it is the file
		return nil, sqlite.ErrDamaged
	}
	return store, err
}

// keptMigrations is how many backups made before a schema change stay.
const keptMigrations = 3

var migrationBackup = regexp.MustCompile(`^before-migration-\d{8}T\d{6}\.\d{3}Z\.backup$`)

// thinMigrationBackups removes the oldest ones after a successful change. It
// touches only files with the names that OpenWith gives.
func (d *Dir) thinMigrationBackups() error {
	entries, err := os.ReadDir(d.file(backupsName)) // sorted, so the oldest first
	if err != nil {
		return err
	}
	entries = slices.DeleteFunc(entries, func(e os.DirEntry) bool { return !e.Type().IsRegular() || !migrationBackup.MatchString(e.Name()) })
	for _, e := range entries[:max(0, len(entries)-keptMigrations)] {
		if err := os.Remove(d.file(backupsName, e.Name())); err != nil {
			return err
		}
	}
	return nil
}

// removeWork clears up after a backup that was interrupted. The directory is
// locked, so none can be running.
func (d *Dir) removeWork() error {
	entries, err := os.ReadDir(d.file(instanceName))
	if err != nil {
		return err
	}
	for _, e := range entries {
		if e.IsDir() && strings.HasPrefix(e.Name(), workPrefix) {
			if err := os.RemoveAll(d.file(instanceName, e.Name())); err != nil {
				return err
			}
		}
	}
	return nil
}

// WriteSetupLink stores the address for creating the owner in a private file
// and returns its path.
func (d *Dir) WriteSetupLink(link string) (string, error) {
	path := d.file(linkName)
	if err := removeIfExists(path); err != nil {
		return "", err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return "", err
	}
	_, err = f.WriteString(link + "\n")
	return path, errors.Join(err, f.Close())
}

// RemoveSetupLink removes that file if it exists.
func (d *Dir) RemoveSetupLink() error { return removeIfExists(d.file(linkName)) }

// Close closes the database. The directory stays locked.
func (i *Instance) Close() error { return i.store.Close() }

// Store gives the application access to the data.
func (i *Instance) Store() *sqlite.Store { return i.store }

// ID returns the stable identity of the instance.
func (i *Instance) ID(ctx context.Context) (string, error) { return i.store.InstanceID(ctx) }

// ChangePassphrase replaces the passphrase, authorized by the current one.
func (d *Dir) ChangePassphrase(current, replacement string) error {
	data, err := d.readKeys()
	if err != nil {
		return err
	}
	v, err := vault.Unlock(data, current)
	if err != nil {
		return err
	}
	if v, err = v.ChangePassphrase(replacement); err != nil {
		return err
	}
	return writeKeys(d.file(instanceName), v)
}

// ResetPassphrase replaces a forgotten passphrase, authorized by the recovery key.
func (d *Dir) ResetPassphrase(recoveryKey, replacement string) error {
	data, err := d.readKeys()
	if err != nil {
		return err
	}
	v, err := vault.Recover(data, recoveryKey, replacement)
	if err != nil {
		return err
	}
	return writeKeys(d.file(instanceName), v)
}

func (d *Dir) readKeys() ([]byte, error) {
	data, err := os.ReadFile(d.file(instanceName, keysName))
	if errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("%s: %w", d.path, ErrNotSetUp)
	}
	return data, err
}

// writeKeys replaces the key data in one step: losing it would lose the data.
func writeKeys(dir string, v *vault.Vault) error {
	data, err := v.Marshal()
	if err != nil {
		return err
	}
	target := filepath.Join(dir, keysName)
	f, err := os.OpenFile(target+".new", os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if err := errors.Join(err, f.Sync(), f.Close()); err != nil {
		return err
	}
	if err := os.Rename(target+".new", target); err != nil {
		return err
	}
	return syncDir(dir)
}

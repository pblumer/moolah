package instance

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/pblumer/moolah/internal/privatefile"
	"github.com/pblumer/moolah/internal/storage/sqlite"
	"github.com/pblumer/moolah/internal/vault"
)

// A backup file is one line of JSON (backupHeader) followed by an age stream.
// The stream contains one line of JSON (backupContent) and an encrypted copy
// of the database under a key used for that copy only.
const (
	backupKind    = "finance-instance-backup"
	backupFormat  = 1
	maxHeaderLine = 64 << 10

	workPrefix = ".backup-" // folders for the copy while a backup is made
)

// ErrNotBackup means that the file is not a backup, is damaged or incomplete.
var ErrNotBackup = errors.New("the file is not a backup or is damaged")

type backupHeader struct {
	Kind     string `json:"kind"`
	Format   int    `json:"format"`
	Identity string `json:"identity"` // protected by the passphrase
}

type backupContent struct {
	InstanceID  string `json:"instance_id"`
	CreatedAt   string `json:"created_at"`
	DatabaseKey []byte `json:"database_key"`
	Recovery    string `json:"recovery_recipient"`
}

// Backup writes a new file and reads it back before reporting success. The
// instance may be in use. An existing file is never overwritten.
func (i *Instance) Backup(ctx context.Context, path string) (err error) {
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("%s already exists", path)
	}
	work, err := os.MkdirTemp(i.dir.file(instanceName), workPrefix+"*")
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, os.RemoveAll(work)) }()

	key := vault.NewDatabaseKey()
	snapshot := filepath.Join(work, databaseName)
	if err := i.store.CopyTo(ctx, snapshot, key); err != nil {
		return err
	}
	if err := checkDatabase(ctx, snapshot, key); err != nil {
		return err
	}
	id, err := i.store.InstanceID(ctx)
	if err != nil {
		return err
	}
	content := backupContent{
		InstanceID:  id,
		CreatedAt:   time.Now().UTC().Format(time.RFC3339),
		DatabaseKey: key[:],
		Recovery:    i.vault.RecoveryRecipient(),
	}

	partial := path + ".partial"
	out, err := privatefile.Create(partial)
	if err != nil {
		return err
	}
	err = errors.Join(i.writeBackup(ctx, out, content, snapshot), out.Sync(), out.Close())
	if err == nil {
		err = i.verifyBackup(ctx, partial)
	}
	if err == nil {
		err = os.Rename(partial, path)
	}
	if err != nil {
		return errors.Join(fmt.Errorf("write backup: %w", err), removeIfExists(partial))
	}
	return syncDir(filepath.Dir(path))
}

// readUntil stops reading when ctx ends.
type readUntil struct {
	ctx context.Context
	r   io.Reader
}

func (r readUntil) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.r.Read(p)
}

func (i *Instance) writeBackup(ctx context.Context, dst io.Writer, content backupContent, snapshot string) error {
	err := json.NewEncoder(dst).Encode(backupHeader{backupKind, backupFormat, i.vault.WrappedIdentity()})
	if err != nil {
		return err
	}
	w, err := i.vault.Encrypt(dst)
	if err != nil {
		return err
	}
	if err := json.NewEncoder(w).Encode(content); err != nil {
		return err
	}
	in, err := os.Open(snapshot)
	if err != nil {
		return err
	}
	_, err = io.Copy(w, readUntil{ctx, in})
	return errors.Join(err, in.Close(), w.Close())
}

// verifyBackup decrypts the whole file, which authenticates every byte.
func (i *Instance) verifyBackup(ctx context.Context, path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	r := bufio.NewReader(f)
	if _, err := readHeader(r); err != nil {
		return err
	}
	stream, err := i.vault.Decrypt(r)
	if err != nil {
		return err
	}
	if _, err := io.Copy(io.Discard, readUntil{ctx, stream}); err != nil {
		return errors.Join(ErrNotBackup, ctx.Err())
	}
	return nil
}

// Secret opens a backup: either the passphrase that was valid when it was
// made, or the recovery key together with a new passphrase.
type Secret struct {
	Passphrase    string
	RecoveryKey   string
	NewPassphrase string
}

// Restore creates an instance from a backup. The directory must not contain
// one yet; existing data is never replaced.
func (d *Dir) Restore(ctx context.Context, src io.Reader, secret Secret) error {
	return d.build(func(stage string) error {
		r := bufio.NewReader(src)
		header, err := readHeader(r)
		if err != nil {
			return err
		}
		var opener *vault.Opener
		if secret.RecoveryKey != "" {
			opener, err = vault.OpenWithRecoveryKey(secret.RecoveryKey)
		} else {
			opener, err = vault.OpenWithPassphrase(header.Identity, secret.Passphrase)
		}
		if err != nil {
			return err
		}
		stream, err := opener.Decrypt(r)
		if err != nil {
			return err
		}

		copied := filepath.Join(stage, "backup.db")
		content, err := extract(stream, copied)
		if err != nil {
			return err
		}
		v, err := opener.Vault(content.Recovery, secret.NewPassphrase)
		if err != nil {
			return err
		}
		var backupKey vault.DatabaseKey
		if len(content.DatabaseKey) != len(backupKey) {
			return ErrNotBackup
		}
		copy(backupKey[:], content.DatabaseKey)
		if err := rekey(ctx, copied, backupKey, filepath.Join(stage, databaseName), v.DatabaseKey()); err != nil {
			return err
		}
		if err := finishRestore(ctx, filepath.Join(stage, databaseName), v.DatabaseKey(), content.InstanceID); err != nil {
			return err
		}
		return writeKeys(stage, v)
	})
}

// extract returns only after the end of the stream has been authenticated.
func extract(stream io.Reader, path string) (backupContent, error) {
	var content backupContent
	r := bufio.NewReader(stream)
	line, err := readLine(r)
	if err != nil || json.Unmarshal(line, &content) != nil {
		return content, ErrNotBackup
	}
	out, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return content, err
	}
	_, err = io.Copy(out, r)
	closeErr := out.Close()
	var pathErr *os.PathError
	if errors.As(err, &pathErr) { // for example a full disk
		return content, err
	}
	if err != nil {
		return content, ErrNotBackup
	}
	return content, closeErr
}

// rekey checks the copy, writes it under a new key and removes it.
func rekey(ctx context.Context, from string, fromKey vault.DatabaseKey, to string, toKey vault.DatabaseKey) error {
	store, err := sqlite.Open(ctx, from, fromKey)
	if err != nil {
		return err
	}
	err = store.Check(ctx)
	if err == nil {
		err = store.CopyTo(ctx, to, toKey)
	}
	if err := errors.Join(err, store.Close()); err != nil {
		return err
	}
	for _, suffix := range []string{"", "-wal", "-shm"} {
		if err := removeIfExists(from + suffix); err != nil {
			return err
		}
	}
	return nil
}

func finishRestore(ctx context.Context, path string, key vault.DatabaseKey, wantID string) error {
	store, err := sqlite.Open(ctx, path, key)
	if err != nil {
		return err
	}
	err = store.Migrate(ctx, nil) // the backup itself is the safety copy
	if err == nil {
		var id string
		if id, err = store.InstanceID(ctx); err == nil && id != wantID {
			err = ErrNotBackup
		}
	}
	if err == nil {
		err = store.MarkRestored(ctx)
	}
	return errors.Join(err, store.Close())
}

func checkDatabase(ctx context.Context, path string, key vault.DatabaseKey) error {
	store, err := sqlite.Open(ctx, path, key)
	if err != nil {
		return err
	}
	return errors.Join(store.Check(ctx), store.Close())
}

func readHeader(r *bufio.Reader) (backupHeader, error) {
	var h backupHeader
	line, err := readLine(r)
	if err != nil || json.Unmarshal(line, &h) != nil || h.Kind != backupKind {
		return h, ErrNotBackup
	}
	if h.Format != backupFormat {
		return h, fmt.Errorf("the backup has format %d; this version supports %d", h.Format, backupFormat)
	}
	return h, nil
}

// readLine bounds the memory a crafted file can use.
func readLine(r *bufio.Reader) ([]byte, error) {
	var line []byte
	for {
		part, err := r.ReadSlice('\n')
		line = append(line, part...)
		if len(line) > maxHeaderLine {
			return nil, ErrNotBackup
		}
		if !errors.Is(err, bufio.ErrBufferFull) {
			return line, err
		}
	}
}

func removeIfExists(path string) error {
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

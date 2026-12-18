// Package vault protects the database key and backups with age.
// It decides only which secret is encrypted to whom; see ADR-0007.
//
// Two identities can open everything: the instance identity, which is stored
// encrypted with the owner's passphrase, and the recovery identity, which only
// the owner has.
package vault

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"unicode/utf8"

	"filippo.io/age"
	"filippo.io/age/armor"
)

const (
	// MinPassphraseLength is counted in characters.
	MinPassphraseLength = 12

	format       = 1
	maxFileBytes = 64 << 10
)

// WorkFactor is the scrypt cost (log2 N) for new passphrase encryption, and
// the highest accepted when decrypting. Only tests may lower it.
var WorkFactor = 18

var (
	ErrWrongSecret    = errors.New("wrong passphrase or recovery key")
	ErrWeakPassphrase = fmt.Errorf("the passphrase needs at least %d characters", MinPassphraseLength)
	ErrDamaged        = errors.New("key data is damaged or was not written by this program")
)

// DatabaseKey encrypts the database file.
type DatabaseKey [32]byte

// String keeps the key out of logs and error messages.
func (DatabaseKey) String() string { return "[redacted]" }

// GoString does the same for %#v.
func (DatabaseKey) GoString() string { return "[redacted]" }

// NewDatabaseKey returns a random key.
func NewDatabaseKey() (k DatabaseKey) {
	_, _ = rand.Read(k[:]) // never fails; see crypto/rand
	return k
}

// Vault holds the unlocked secrets of one instance.
type Vault struct {
	identity *age.HybridIdentity
	recovery *age.HybridRecipient
	key      DatabaseKey
	wrapped  string // identity, encrypted with the passphrase
}

// file is stored on disk. It deliberately has no readable recipients: if they
// could be exchanged, later backups would be encrypted to somebody else.
type file struct {
	Format   int    `json:"format"`
	Identity string `json:"identity"`
	Sealed   string `json:"sealed"`
}

type sealed struct {
	DatabaseKey []byte `json:"database_key"`
	Recovery    string `json:"recovery_recipient"`
}

// New creates the secrets of a new instance. The recovery key is returned only
// here and is not stored.
func New(passphrase string) (v *Vault, recoveryKey string, err error) {
	recovery, err := age.GenerateHybridIdentity()
	if err != nil {
		return nil, "", err
	}
	v, err = create(passphrase, recovery.Recipient(), NewDatabaseKey())
	if err != nil {
		return nil, "", err
	}
	return v, recovery.String(), nil
}

func create(passphrase string, recovery *age.HybridRecipient, key DatabaseKey) (*Vault, error) {
	identity, err := age.GenerateHybridIdentity()
	if err != nil {
		return nil, err
	}
	wrapped, err := wrap(identity, passphrase)
	if err != nil {
		return nil, err
	}
	return &Vault{identity: identity, recovery: recovery, key: key, wrapped: wrapped}, nil
}

// DatabaseKey returns the key of the live database.
func (v *Vault) DatabaseKey() DatabaseKey { return v.key }

// WithNewDatabaseKey returns the same identities with a fresh database key.
func (v *Vault) WithNewDatabaseKey() *Vault {
	c := *v
	c.key = NewDatabaseKey()
	return &c
}

// WrappedIdentity is the passphrase-protected identity that accompanies backups.
func (v *Vault) WrappedIdentity() string { return v.wrapped }

// RecoveryRecipient is the public half of the recovery key.
func (v *Vault) RecoveryRecipient() string { return v.recovery.String() }

// Marshal encodes the vault for storage.
func (v *Vault) Marshal() ([]byte, error) {
	plain, err := json.Marshal(sealed{DatabaseKey: v.key[:], Recovery: v.recovery.String()})
	if err != nil {
		return nil, err
	}
	var buf strings.Builder
	a := armor.NewWriter(&buf)
	w, err := v.Encrypt(a)
	if err != nil {
		return nil, err
	}
	if _, err := w.Write(plain); err != nil {
		return nil, err
	}
	if err := errors.Join(w.Close(), a.Close()); err != nil {
		return nil, err
	}
	return json.MarshalIndent(file{Format: format, Identity: v.wrapped, Sealed: buf.String()}, "", "  ")
}

// Unlock opens stored key data with the passphrase.
func Unlock(data []byte, passphrase string) (*Vault, error) {
	f, err := parse(data)
	if err != nil {
		return nil, err
	}
	identity, err := unwrap(f.Identity, passphrase)
	if err != nil {
		return nil, err
	}
	key, recovery, err := f.open(identity)
	if err != nil {
		return nil, err
	}
	return &Vault{identity: identity, recovery: recovery, key: key, wrapped: f.Identity}, nil
}

// Recover opens stored key data with the recovery key and sets a new
// passphrase. It creates a new instance identity, because the old one cannot
// be read without the old passphrase.
func Recover(data []byte, recoveryKey, newPassphrase string) (*Vault, error) {
	f, err := parse(data)
	if err != nil {
		return nil, err
	}
	recovery, err := parseRecoveryKey(recoveryKey)
	if err != nil {
		return nil, err
	}
	key, _, err := f.open(recovery)
	if err != nil {
		return nil, err
	}
	return create(newPassphrase, recovery.Recipient(), key)
}

// ChangePassphrase returns the same vault under a new passphrase. Copies made
// earlier, including backups, still open with the old one.
func (v *Vault) ChangePassphrase(passphrase string) (*Vault, error) {
	wrapped, err := wrap(v.identity, passphrase)
	if err != nil {
		return nil, err
	}
	c := *v
	c.wrapped = wrapped
	return &c, nil
}

// Encrypt writes an age stream that both identities can open.
func (v *Vault) Encrypt(dst io.Writer) (io.WriteCloser, error) {
	return age.Encrypt(dst, v.identity.Recipient(), v.recovery)
}

// Decrypt reads a stream written by Encrypt. Content is authentic only once
// the returned reader has reached EOF without an error.
func (v *Vault) Decrypt(src io.Reader) (io.Reader, error) { return decrypt(src, v.identity) }

// Opener decrypts a backup before its vault is known.
type Opener struct {
	identity *age.HybridIdentity
	wrapped  string // empty when opened with the recovery key
}

// OpenWithPassphrase unlocks the identity that accompanies a backup.
func OpenWithPassphrase(wrapped, passphrase string) (*Opener, error) {
	identity, err := unwrap(wrapped, passphrase)
	if err != nil {
		return nil, err
	}
	return &Opener{identity: identity, wrapped: wrapped}, nil
}

// OpenWithRecoveryKey uses the owner's recovery key instead.
func OpenWithRecoveryKey(recoveryKey string) (*Opener, error) {
	identity, err := parseRecoveryKey(recoveryKey)
	if err != nil {
		return nil, err
	}
	return &Opener{identity: identity}, nil
}

// Decrypt has the same contract as Vault.Decrypt.
func (o *Opener) Decrypt(src io.Reader) (io.Reader, error) { return decrypt(src, o.identity) }

// Vault returns the secrets for an instance restored from the backup, with a
// new database key. newPassphrase is used only after OpenWithRecoveryKey.
func (o *Opener) Vault(recoveryRecipient, newPassphrase string) (*Vault, error) {
	recovery, err := age.ParseHybridRecipient(recoveryRecipient)
	if err != nil {
		return nil, ErrDamaged
	}
	if o.wrapped == "" {
		return create(newPassphrase, recovery, NewDatabaseKey())
	}
	return &Vault{identity: o.identity, recovery: recovery, key: NewDatabaseKey(), wrapped: o.wrapped}, nil
}

func parse(data []byte) (file, error) {
	var f file
	if len(data) > maxFileBytes || json.Unmarshal(data, &f) != nil {
		return file{}, ErrDamaged
	}
	if f.Format != format {
		return file{}, fmt.Errorf("key data has format %d; this version supports %d", f.Format, format)
	}
	return f, nil
}

func (f file) open(identity age.Identity) (key DatabaseKey, recovery *age.HybridRecipient, err error) {
	r, err := decrypt(armor.NewReader(strings.NewReader(f.Sealed)), identity)
	if err != nil {
		return key, nil, err
	}
	plain, err := io.ReadAll(io.LimitReader(r, maxFileBytes))
	if err != nil {
		return key, nil, ErrDamaged
	}
	var s sealed
	if json.Unmarshal(plain, &s) != nil || len(s.DatabaseKey) != len(key) {
		return key, nil, ErrDamaged
	}
	recovery, err = age.ParseHybridRecipient(s.Recovery)
	if err != nil {
		return key, nil, ErrDamaged
	}
	copy(key[:], s.DatabaseKey)
	return key, recovery, nil
}

func wrap(identity *age.HybridIdentity, passphrase string) (string, error) {
	if utf8.RuneCountInString(passphrase) < MinPassphraseLength {
		return "", ErrWeakPassphrase
	}
	recipient, err := age.NewScryptRecipient(passphrase)
	if err != nil {
		return "", err
	}
	recipient.SetWorkFactor(WorkFactor)
	var buf bytes.Buffer
	a := armor.NewWriter(&buf)
	w, err := age.Encrypt(a, recipient)
	if err != nil {
		return "", err
	}
	if _, err := io.WriteString(w, identity.String()); err != nil {
		return "", err
	}
	if err := errors.Join(w.Close(), a.Close()); err != nil {
		return "", err
	}
	return buf.String(), nil
}

func unwrap(wrapped, passphrase string) (*age.HybridIdentity, error) {
	if passphrase == "" {
		return nil, ErrWrongSecret
	}
	id, err := age.NewScryptIdentity(passphrase)
	if err != nil {
		return nil, err
	}
	id.SetMaxWorkFactor(WorkFactor) // a crafted file must not exhaust memory
	r, err := decrypt(armor.NewReader(strings.NewReader(wrapped)), id)
	if err != nil {
		return nil, err
	}
	plain, err := io.ReadAll(io.LimitReader(r, maxFileBytes))
	if err != nil {
		return nil, ErrDamaged
	}
	identity, err := age.ParseHybridIdentity(string(plain))
	if err != nil {
		return nil, ErrDamaged
	}
	return identity, nil
}

func parseRecoveryKey(s string) (*age.HybridIdentity, error) {
	identity, err := age.ParseHybridIdentity(strings.ToUpper(strings.TrimSpace(s)))
	if err != nil {
		return nil, ErrWrongSecret // the cause could contain the key
	}
	return identity, nil
}

func decrypt(src io.Reader, identity age.Identity) (io.Reader, error) {
	r, err := age.Decrypt(src, identity)
	var noMatch *age.NoIdentityMatchError
	switch {
	case errors.As(err, &noMatch):
		return nil, ErrWrongSecret
	case err != nil:
		return nil, ErrDamaged
	}
	return r, nil
}

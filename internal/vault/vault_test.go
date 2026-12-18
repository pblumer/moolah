package vault

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"testing"
)

const pass = "synthetic passphrase"

func TestMain(m *testing.M) {
	WorkFactor = 8
	os.Exit(m.Run())
}

func newVault(t *testing.T) (*Vault, string, []byte) {
	t.Helper()
	v, recovery, err := New(pass)
	if err != nil {
		t.Fatal(err)
	}
	data, err := v.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	return v, recovery, data
}

func TestUnlock(t *testing.T) {
	v, recovery, data := newVault(t)
	got, err := Unlock(data, pass)
	if err != nil || got.DatabaseKey() != v.DatabaseKey() || got.RecoveryRecipient() != v.RecoveryRecipient() {
		t.Fatalf("unlock: %v", err)
	}
	for _, wrong := range []string{"", "wrong passphrase", recovery} {
		if _, err := Unlock(data, wrong); !errors.Is(err, ErrWrongSecret) {
			t.Errorf("wrong passphrase: %v", err)
		}
	}
	key := v.DatabaseKey()
	if bytes.Contains(data, key[:]) || bytes.Contains(data, []byte(recovery)) || bytes.Contains(data, []byte(v.RecoveryRecipient())) {
		t.Error("stored data reveals a key or recipient")
	}
}

func TestWeakPassphrase(t *testing.T) {
	if _, _, err := New("elevenchars"); !errors.Is(err, ErrWeakPassphrase) {
		t.Fatal(err)
	}
	if _, _, err := New("zwölfzeichen"); err != nil {
		t.Fatal(err)
	}
}

func TestRecover(t *testing.T) {
	v, recovery, data := newVault(t)
	if _, err := Recover(data, "not a key", "another passphrase"); !errors.Is(err, ErrWrongSecret) {
		t.Fatal(err)
	}
	_, foreign, _ := newVault(t)
	if _, err := Recover(data, foreign, "another passphrase"); !errors.Is(err, ErrWrongSecret) {
		t.Fatal(err)
	}
	got, err := Recover(data, "  "+strings.ToLower(recovery)+"\n", "another passphrase")
	if err != nil || got.DatabaseKey() != v.DatabaseKey() {
		t.Fatal(err)
	}
	data, err = got.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Unlock(data, pass); !errors.Is(err, ErrWrongSecret) {
		t.Error("old passphrase still works")
	}
	if _, err := Recover(data, recovery, "third passphrase"); err != nil {
		t.Errorf("recovery key stopped working: %v", err)
	}
}

func TestChangePassphrase(t *testing.T) {
	v, recovery, _ := newVault(t)
	changed, err := v.ChangePassphrase("another passphrase")
	if err != nil {
		t.Fatal(err)
	}
	data, err := changed.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Unlock(data, pass); !errors.Is(err, ErrWrongSecret) {
		t.Error("old passphrase still works")
	}
	got, err := Unlock(data, "another passphrase")
	if err != nil || got.DatabaseKey() != v.DatabaseKey() {
		t.Fatal(err)
	}
	if _, err := Recover(data, recovery, pass); err != nil {
		t.Fatal(err)
	}
}

func TestDamagedData(t *testing.T) {
	_, _, data := newVault(t)
	for _, bad := range [][]byte{
		nil, []byte("{}"), []byte(`{"format":2}`), data[:len(data)/2],
		bytes.Replace(data, []byte("BEGIN AGE"), []byte("BEGIN XXX"), 1),
		bytes.Repeat([]byte(" "), maxFileBytes+1),
	} {
		if _, err := Unlock(bad, pass); err == nil {
			t.Errorf("accepted %.40q", bad)
		}
	}
}

func TestBackupStream(t *testing.T) {
	v, recovery, _ := newVault(t)
	var buf bytes.Buffer
	w, err := v.Encrypt(&buf)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.WriteString(w, "content")
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	byPass, err := OpenWithPassphrase(v.WrappedIdentity(), pass)
	if err != nil {
		t.Fatal(err)
	}
	byKey, err := OpenWithRecoveryKey(recovery)
	if err != nil {
		t.Fatal(err)
	}
	for _, o := range []*Opener{byPass, byKey} {
		r, err := o.Decrypt(bytes.NewReader(buf.Bytes()))
		if err != nil {
			t.Fatal(err)
		}
		if got, err := io.ReadAll(r); err != nil || string(got) != "content" {
			t.Fatalf("%q %v", got, err)
		}
	}
	restored, err := byKey.Vault(v.RecoveryRecipient(), "another passphrase")
	if err != nil || restored.DatabaseKey() == v.DatabaseKey() {
		t.Fatalf("restored vault must have its own database key: %v", err)
	}
}

func TestDatabaseKeyIsNotPrinted(t *testing.T) {
	k := NewDatabaseKey()
	for _, f := range []string{"%v", "%s", "%+v", "%#v"} {
		if got := fmt.Sprintf(f, k); got != "[redacted]" {
			t.Errorf("%s prints %q", f, got)
		}
	}
}

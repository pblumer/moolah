package spike

import (
	"bytes"
	"crypto/rand"
	"io"
	"testing"

	"filippo.io/age"
)

// A backup is a database snapshot inside an age file, which authenticates its content.
func TestAgeBackup(t *testing.T) {
	owner, err := age.GenerateX25519Identity()
	if err != nil {
		t.Fatal(err)
	}
	stranger, _ := age.GenerateX25519Identity()
	content := make([]byte, 300_000)
	_, _ = rand.Read(content)

	var file bytes.Buffer
	w, err := age.Encrypt(&file, owner.Recipient())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write(content); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	read := func(data []byte, id age.Identity) ([]byte, error) {
		r, err := age.Decrypt(bytes.NewReader(data), id)
		if err != nil {
			return nil, err
		}
		return io.ReadAll(r)
	}
	if got, err := read(file.Bytes(), owner); err != nil || !bytes.Equal(got, content) {
		t.Fatalf("round trip: %v", err)
	}
	if _, err := read(file.Bytes(), stranger); err == nil {
		t.Error("foreign key accepted")
	}
	for _, at := range []int{10, 100, file.Len() / 2, file.Len() - 1} {
		damaged := bytes.Clone(file.Bytes())
		damaged[at] ^= 1
		if _, err := read(damaged, owner); err == nil {
			t.Errorf("change at byte %d accepted", at)
		}
		if _, err := read(file.Bytes()[:at], owner); err == nil {
			t.Errorf("file cut at byte %d accepted", at)
		}
	}
}

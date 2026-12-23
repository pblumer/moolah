package identity

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"golang.org/x/crypto/argon2"
)

const (
	minPasswordLength = 12
	maxPasswordLength = 256
	saltLength        = 16
	hashLength        = 32
)

// params are the Argon2id costs. They are stored with each hash, so they can
// be raised later without invalidating passwords.
type params struct {
	memoryKiB, passes uint32
	lanes             uint8
}

// current follows the second recommended option of RFC 9106.
var current = params{memoryKiB: 64 << 10, passes: 3, lanes: 4}

// slots bounds memory: each calculation needs current.memoryKiB.
var slots = make(chan struct{}, 2)

func checkPassword(password string) error {
	if n := utf8.RuneCountInString(password); n < minPasswordLength || n > maxPasswordLength {
		return ErrPasswordLength
	}
	return nil
}

// oneAtATime leaves one of the slots to the computer itself, whatever happens
// at the remote door.
var oneAtATime = make(chan struct{}, 1)

func (s *Service) hash(password string) string {
	defer s.turn()()
	return hashPassword(password)
}

func (s *Service) verify(encoded, password string) (bool, error) {
	defer s.turn()()
	return verifyPassword(encoded, password)
}

// turn waits at the remote door until nobody else calculates there, and
// returns how to let the next one in.
func (s *Service) turn() func() {
	if s.door != Remote {
		return func() {}
	}
	oneAtATime <- struct{}{}
	return func() { <-oneAtATime }
}

func hashPassword(password string) string {
	salt := make([]byte, saltLength)
	_, _ = rand.Read(salt) // never fails; see crypto/rand
	return encodeHash(current, salt, derive(password, salt, current))
}

func derive(password string, salt []byte, p params) []byte {
	slots <- struct{}{}
	defer func() { <-slots }()
	return argon2.IDKey([]byte(password), salt, p.passes, p.memoryKiB, p.lanes, hashLength)
}

// encodeHash uses the common PHC string format.
func encodeHash(p params, salt, hash []byte) string {
	b64 := base64.RawStdEncoding.EncodeToString
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s", argon2.Version, p.memoryKiB, p.passes, p.lanes, b64(salt), b64(hash))
}

func verifyPassword(encoded, password string) (bool, error) {
	parts := strings.Split(encoded, "$")
	if len(parts) != 6 || parts[1] != "argon2id" || parts[2] != fmt.Sprintf("v=%d", argon2.Version) {
		return false, errors.New("unsupported password hash")
	}
	var p params
	if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &p.memoryKiB, &p.passes, &p.lanes); err != nil {
		return false, errors.New("unsupported password hash")
	}
	salt, err1 := base64.RawStdEncoding.DecodeString(parts[4])
	want, err2 := base64.RawStdEncoding.DecodeString(parts[5])
	if err1 != nil || err2 != nil || len(want) != hashLength || p.passes == 0 || p.lanes == 0 {
		return false, errors.New("unsupported password hash")
	}
	return subtle.ConstantTimeCompare(derive(password, salt, p), want) == 1, nil
}

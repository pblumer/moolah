package identity

import (
	"crypto/sha256"
	"crypto/subtle"
	"time"
)

// SetupToken allows whoever started the program to set it up. Its zero value
// accepts nothing. It is not safe for concurrent use.
type SetupToken struct {
	hash  TokenHash
	until time.Time
}

// Begin returns a new token and invalidates the previous one.
func (s *SetupToken) Begin(now time.Time) string {
	token, hash := newToken()
	s.hash, s.until = hash, now.Add(SetupLifetime)
	return token
}

// Check reports whether the token is valid now.
func (s *SetupToken) Check(token string, now time.Time) bool {
	given := sha256.Sum256([]byte(token))
	return now.Before(s.until) && subtle.ConstantTimeCompare(given[:], s.hash[:]) == 1
}

// Extend gives a valid token its full lifetime again.
func (s *SetupToken) Extend(now time.Time) { s.until = now.Add(SetupLifetime) }

// End makes the token useless.
func (s *SetupToken) End() { *s = SetupToken{} }

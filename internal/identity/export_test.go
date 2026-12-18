package identity

import "time"

// Cheap lowers the hashing cost for tests.
func Cheap() { current = params{memoryKiB: 64, passes: 1, lanes: 1} }

func (s *Service) SetClock(now func() time.Time) { s.now = now }

var (
	HashPassword   = hashPassword
	VerifyPassword = verifyPassword
)

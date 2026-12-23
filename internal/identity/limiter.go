package identity

import (
	"sync"
	"time"
)

// bucket allows burst attempts, then one per interval.
type bucket struct {
	burst    int
	interval time.Duration
	used     int
	since    time.Time // when the oldest used attempt starts to count back
}

func (b *bucket) wait(now time.Time) time.Duration {
	if b.used > 0 {
		back := int(now.Sub(b.since) / b.interval)
		if back >= b.used {
			b.used = 0
		} else if back > 0 {
			b.used -= back
			b.since = b.since.Add(time.Duration(back) * b.interval)
		}
	}
	if b.used < b.burst {
		return 0
	}
	return b.since.Add(b.interval).Sub(now)
}

func (b *bucket) take(now time.Time) {
	if b.used == 0 {
		b.since = now
	}
	b.used++
}

// Limiter slows down guessing. Every name gets its own bucket, whether it
// exists or not, so that the answers do not tell which names exist. Names are
// forgotten when all their attempts have counted back; the total bounds how
// many there can be before that, so invented names cannot fill the memory.
type Limiter struct {
	mu    sync.Mutex
	total bucket
	names map[string]*bucket
}

// NewLimiter returns a limiter without attempts.
func NewLimiter() *Limiter {
	return &Limiter{total: bucket{burst: 20, interval: 3 * time.Second}, names: map[string]*bucket{}}
}

// Take counts an attempt, or returns how long to wait without counting it.
func (l *Limiter) Take(name string, now time.Time) time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	for other, b := range l.names {
		if b.wait(now); b.used == 0 {
			delete(l.names, other)
		}
	}
	b := l.names[name]
	if b == nil {
		b = &bucket{burst: 5, interval: 30 * time.Second}
	}
	if wait := max(l.total.wait(now), b.wait(now)); wait > 0 {
		return wait
	}
	l.names[name] = b
	l.total.take(now)
	b.take(now)
	return 0
}

// Clear forgets failed attempts after a success.
func (l *Limiter) Clear(name string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.names, name)
}

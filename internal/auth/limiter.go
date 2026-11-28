package auth

import (
	"sync"
	"time"
)

// Limiter blocks an IP after too many failed authentications in a sliding window
// (SPEC 7: 10 failures per minute per IP, then 429).
type Limiter struct {
	mu     sync.Mutex
	max    int
	window time.Duration
	fails  map[string][]time.Time
	now    func() time.Time
}

// NewLimiter returns a limiter allowing max failures per window per IP.
func NewLimiter(max int, window time.Duration) *Limiter {
	return &Limiter{max: max, window: window, fails: map[string][]time.Time{}, now: time.Now}
}

func (l *Limiter) prune(ip string, now time.Time) []time.Time {
	f := l.fails[ip]
	i := 0
	for i < len(f) && now.Sub(f[i]) >= l.window {
		i++
	}
	f = f[i:]
	if len(f) == 0 {
		delete(l.fails, ip)
		return nil
	}
	l.fails[ip] = f
	return f
}

// Blocked reports whether ip has reached the failure limit.
func (l *Limiter) Blocked(ip string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.prune(ip, l.now())) >= l.max
}

// Fail records a failed authentication from ip.
func (l *Limiter) Fail(ip string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	f := l.prune(ip, now)
	l.fails[ip] = append(f, now)
	if len(l.fails) > 10000 { // bound memory under a spray of source addresses
		for k := range l.fails {
			l.prune(k, now)
		}
	}
}

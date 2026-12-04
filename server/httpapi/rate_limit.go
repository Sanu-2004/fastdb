//go:build linux

package httpapi

import (
	"sync"
	"time"
)

const maxRequestRate = 10000
const maxRequestBurst = 10000

// requestLimiter holds one server-wide token bucket for versioned requests.
type requestLimiter struct {
	mu     sync.Mutex
	rate   float64
	burst  float64
	tokens float64
	last   time.Time
	now    func() time.Time
}

func newRequestLimiter(rate, burst int, clock func() time.Time) *requestLimiter {
	return &requestLimiter{
		rate: float64(rate), burst: float64(burst), tokens: float64(burst),
		last: clock(), now: clock,
	}
}

func (l *requestLimiter) allow() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	if elapsed := now.Sub(l.last); elapsed > 0 {
		l.tokens = min(l.burst, l.tokens+elapsed.Seconds()*l.rate)
		l.last = now
	}
	if l.tokens < 1 {
		return false
	}
	l.tokens--
	return true
}

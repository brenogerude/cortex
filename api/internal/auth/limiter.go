// internal/auth/limiter.go
package auth

import (
	"strings"
	"sync"
	"time"
)

// Limiter settings: limitFails failures inside limitWindow block a key, for
// limitBase after the first blocking failure and twice as long after each one
// past it, up to limitMax.
const (
	limitFails  = 5
	limitWindow = 15 * time.Minute
	limitBase   = time.Minute
	limitMax    = 15 * time.Minute
	limitIdle   = time.Hour
	limitKeys   = 10000
)

// Limiter slows password guessing. It counts failures per client IP and per
// username separately: the IP key stops one client spraying many accounts,
// the username key stops many clients (a botnet) guessing one account. It is
// in memory and bounded, so a flood of new keys cannot grow it without limit.
type Limiter struct {
	mu        sync.Mutex
	now       func() time.Time
	keys      map[string]*limitEntry
	lastSweep time.Time
}

type limitEntry struct {
	fails   []time.Time // inside limitWindow, oldest first
	blocked time.Time   // no attempt before this
	seen    time.Time
}

// NewLimiter returns an empty limiter; now nil means time.Now.
func NewLimiter(now func() time.Time) *Limiter {
	if now == nil {
		now = time.Now
	}
	return &Limiter{now: now, keys: map[string]*limitEntry{}}
}

func limitKeysFor(ip, user string) [2]string {
	return [2]string{"ip:" + ip, "user:" + strings.ToLower(user)}
}

// Allow reports whether a login attempt from ip for user may proceed, and if
// not, how long until it may.
func (l *Limiter) Allow(ip, user string) (ok bool, retryAfter time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	for _, k := range limitKeysFor(ip, user) {
		if e := l.keys[k]; e != nil {
			if d := e.blocked.Sub(now); d > retryAfter {
				retryAfter = d
			}
		}
	}
	return retryAfter <= 0, retryAfter
}

// Fail records a failed attempt against both keys.
func (l *Limiter) Fail(ip, user string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	l.sweepLocked(now)
	for _, k := range limitKeysFor(ip, user) {
		e := l.keys[k]
		if e == nil {
			l.makeRoomLocked()
			e = &limitEntry{}
			l.keys[k] = e
		}
		e.seen = now
		cut := 0
		for cut < len(e.fails) && now.Sub(e.fails[cut]) >= limitWindow {
			cut++
		}
		e.fails = append(e.fails[cut:], now)
		if n := len(e.fails); n >= limitFails {
			d := limitMax
			if shift := n - limitFails; shift < 8 {
				d = min(limitBase<<shift, limitMax)
			}
			e.blocked = now.Add(d)
		}
	}
}

// Reset forgets both keys after a successful login.
func (l *Limiter) Reset(ip, user string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, k := range limitKeysFor(ip, user) {
		delete(l.keys, k)
	}
}

// sweepLocked drops keys idle past limitIdle, at most once a minute.
func (l *Limiter) sweepLocked(now time.Time) {
	if now.Sub(l.lastSweep) < time.Minute {
		return
	}
	l.lastSweep = now
	for k, e := range l.keys {
		if now.Sub(e.seen) > limitIdle && !now.Before(e.blocked) {
			delete(l.keys, k)
		}
	}
}

// makeRoomLocked evicts the least recently seen key when the map is full.
func (l *Limiter) makeRoomLocked() {
	if len(l.keys) < limitKeys {
		return
	}
	var oldK string
	var oldT time.Time
	for k, e := range l.keys {
		if oldK == "" || e.seen.Before(oldT) {
			oldK, oldT = k, e.seen
		}
	}
	delete(l.keys, oldK)
}

package auth

import (
	"crypto/sha256"
	"net/netip"
	"sync"
	"time"
)

const (
	loginWindow          = 15 * time.Minute
	maxFailuresPerUserIP = 10 // against one username from one address
	maxFailuresPerIP     = 50 // against any username from one address
)

// LoginLimiter slows down password guessing. Limits are per client address, so
// nobody can lock someone else out of their account from elsewhere.
type LoginLimiter struct {
	mu        sync.Mutex
	entries   map[loginKey]*loginFailures
	nextSweep time.Time
}

type loginKey struct {
	addr string
	user [sha256.Size]byte // hashed to bound its size, zero for the address as a whole
}

type loginFailures struct {
	count   int
	expires time.Time
}

// Attempt registers a login attempt before its password is checked, so that
// parallel attempts can't slip past the limit. It returns how long to wait if
// there have been too many failures, or 0 if the attempt may go ahead.
func (l *LoginLimiter) Attempt(ip, username string) time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()

	now := time.Now()
	if l.entries == nil {
		l.entries = map[loginKey]*loginFailures{}
	}
	if now.After(l.nextSweep) {
		for k, f := range l.entries {
			if now.After(f.expires) {
				delete(l.entries, k)
			}
		}
		l.nextSweep = now.Add(time.Minute)
	}

	byIP, byUser := loginKeys(ip, username)
	limits := map[loginKey]int{byIP: maxFailuresPerIP, byUser: maxFailuresPerUserIP}
	for k, limit := range limits {
		f := l.entries[k]
		if f != nil && now.Before(f.expires) && f.count >= limit {
			return f.expires.Sub(now)
		}
	}
	for k := range limits {
		f := l.entries[k]
		if f == nil || !now.Before(f.expires) {
			f = &loginFailures{expires: now.Add(loginWindow)}
			l.entries[k] = f
		}
		f.count++
	}
	return 0
}

// Succeeded takes back an attempt that turned out to have the right password.
func (l *LoginLimiter) Succeeded(ip, username string) {
	l.mu.Lock()
	defer l.mu.Unlock()

	byIP, byUser := loginKeys(ip, username)
	delete(l.entries, byUser)
	if f := l.entries[byIP]; f != nil && f.count > 0 {
		f.count--
	}
}

func loginKeys(ip, username string) (byIP, byUser loginKey) {
	// An IPv6 client usually has a whole /64 to pick addresses from.
	if addr, err := netip.ParseAddr(ip); err == nil && addr.Is6() && !addr.Is4In6() {
		if prefix, err := addr.WithZone("").Prefix(64); err == nil {
			ip = prefix.String()
		}
	}
	return loginKey{addr: ip}, loginKey{addr: ip, user: sha256.Sum256([]byte(username))}
}

package kit

import (
	"crypto/sha256"
	"crypto/subtle"
	"net/http"
	"strings"
	"sync"
	"time"
)

// The admin PIN, as every RAK app's internal/admin keeps it: the admin page
// sends it in PINHeader, it is compared in constant time, and a visitor with
// MaxWrongPINs wrong in PINWindow is answered 429 until the oldest of them
// is PINWindow old (the right PIN too).
const (
	PINHeader    = "X-Admin-PIN"
	MaxWrongPINs = 10
	PINWindow    = 15 * time.Minute
)

// PIN checks the admin PIN.
type PIN struct {
	sum []byte // the PIN's hash; nil where none is set
	now func() time.Time

	mu    sync.Mutex
	wrong map[string][]time.Time // each visitor's wrong PINs within PINWindow, oldest first
}

// NewPIN is the check of pin ("" sets none: then no PIN is right). now is
// the clock (time.Now where nil).
func NewPIN(pin string, now func() time.Time) *PIN {
	if now == nil {
		now = time.Now
	}
	p := &PIN{now: now, wrong: map[string][]time.Time{}}
	if pin = strings.TrimSpace(pin); pin != "" {
		sum := sha256.Sum256([]byte(pin))
		p.sum = sum[:]
	}
	return p
}

// Set is whether a PIN is set.
func (p *PIN) Set() bool { return p != nil && p.sum != nil }

// PINRefusal is a PIN that does not open: its status, code and sentence,
// and how long to wait where there were too many.
type PINRefusal struct {
	Status  int
	Code    string // no_pin, wrong_pin, too_many
	Message string
	Wait    time.Duration
}

// Check is whether got, sent by visitor, is the PIN; a refusal where not.
func (p *PIN) Check(visitor, got string) *PINRefusal {
	if wait := p.locked(visitor); wait > 0 {
		return &PINRefusal{Status: http.StatusTooManyRequests, Code: "too_many", Message: "Too many wrong PINs. Try again later.", Wait: wait}
	}
	if !p.Set() {
		return &PINRefusal{Status: http.StatusUnauthorized, Code: "no_pin", Message: "This app has no admin PIN set."}
	}
	sum := sha256.Sum256([]byte(strings.TrimSpace(got)))
	if subtle.ConstantTimeCompare(sum[:], p.sum) != 1 {
		p.fail(visitor)
		return &PINRefusal{Status: http.StatusUnauthorized, Code: "wrong_pin", Message: "That PIN is not right."}
	}
	return nil
}

// locked is how long the visitor still waits, 0 where they may try.
func (p *PIN) locked(visitor string) time.Duration {
	p.mu.Lock()
	defer p.mu.Unlock()
	now := p.now()
	recent := p.recent(visitor, now)
	if len(recent) < MaxWrongPINs {
		return 0
	}
	return recent[len(recent)-MaxWrongPINs].Add(PINWindow).Sub(now)
}

func (p *PIN) fail(visitor string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	now := p.now()
	p.wrong[visitor] = append(p.recent(visitor, now), now)
	if len(p.wrong) > 10_000 {
		for v := range p.wrong {
			p.recent(v, now)
		}
	}
}

// recent is the visitor's wrong PINs within PINWindow, the older forgotten.
func (p *PIN) recent(visitor string, now time.Time) []time.Time {
	ts := p.wrong[visitor]
	i := 0
	for i < len(ts) && now.Sub(ts[i]) >= PINWindow {
		i++
	}
	ts = ts[i:]
	if len(ts) == 0 {
		delete(p.wrong, visitor)
		return nil
	}
	p.wrong[visitor] = ts
	return ts
}

// Visitor is who a request comes from: the last address in X-Forwarded-For,
// which the platform's ingress wrote (any before it the visitor could have
// written themselves), or the connection's own address where there is none.
func Visitor(xff []string, remote string) string {
	if len(xff) > 0 {
		parts := strings.Split(xff[len(xff)-1], ",")
		if last := strings.TrimSpace(parts[len(parts)-1]); last != "" {
			return last
		}
	}
	return remote
}

package aigateway

import (
	"errors"
	"sync"
	"time"
)

const quotaWindow = time.Minute

var ErrQuotaCost = errors.New("ai gateway: request exceeds token quota")

// Quota tracks one shared upstream quota in a single process.
type Quota struct {
	mu        sync.Mutex
	rpm       int
	tpm       int64
	now       func() time.Time
	coolUntil time.Time
	entries   map[*Reservation]struct{}
}

// Reservation holds capacity until the request starts or is abandoned.
type Reservation struct {
	quota   *Quota
	tokens  int64
	sent    time.Time
	settled bool
}

func NewQuota(rpm int, tpm int64, now func() time.Time, coldStart bool) (*Quota, error) {
	if rpm <= 0 || rpm > 100000 || tpm <= 0 {
		return nil, errors.New("ai gateway: invalid RPM or TPM quota")
	}
	if now == nil {
		now = time.Now
	}
	q := &Quota{rpm: rpm, tpm: tpm, now: now, entries: make(map[*Reservation]struct{})}
	if coldStart {
		q.coolUntil = now().Add(quotaWindow)
	}
	return q, nil
}

// Reserve returns either a reservation or the earliest useful time to try again.
func (q *Quota) Reserve(tokens int64) (*Reservation, time.Time, error) {
	if tokens <= 0 || tokens > q.tpm {
		return nil, time.Time{}, ErrQuotaCost
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	now := q.now()
	if now.Before(q.coolUntil) {
		return nil, q.coolUntil, nil
	}
	var used int64
	var next time.Time
	for entry := range q.entries {
		if !entry.sent.IsZero() {
			expiry := entry.sent.Add(quotaWindow)
			if !expiry.After(now) {
				delete(q.entries, entry)
				continue
			}
			if next.IsZero() || expiry.Before(next) {
				next = expiry
			}
		}
		used += min(entry.tokens, q.tpm-used)
	}
	if len(q.entries) >= q.rpm || tokens > q.tpm-used {
		// Pending reservations have no expiry until they start or are cancelled.
		if next.IsZero() {
			next = now.Add(100 * time.Millisecond)
		}
		return nil, next, nil
	}
	reservation := &Reservation{quota: q, tokens: tokens}
	q.entries[reservation] = struct{}{}
	return reservation, time.Time{}, nil
}

// Start begins the accounting window before an outbound request may be sent.
func (r *Reservation) Start() bool {
	q := r.quota
	q.mu.Lock()
	defer q.mu.Unlock()
	if _, ok := q.entries[r]; !ok || !r.sent.IsZero() {
		return false
	}
	r.sent = q.now()
	return true
}

// Finish reconciles known usage once. An unknown or zero total retains the estimate.
// A reservation that never started is released.
func (r *Reservation) Finish(actualTokens int64) {
	q := r.quota
	q.mu.Lock()
	defer q.mu.Unlock()
	if r.settled {
		return
	}
	r.settled = true
	if r.sent.IsZero() {
		delete(q.entries, r)
	} else if actualTokens > 0 {
		r.tokens = actualTokens
	}
}

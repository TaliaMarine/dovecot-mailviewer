package imap

import (
	"context"
	"errors"
	"sync"
	"time"
)

// Credentials are what the pool needs to log a user in. They are loaded when a connection is made, not kept.
type Credentials struct{ Login, Password string }

// CredentialLoader fetches (and decrypts) a user's mailbox credentials.
type CredentialLoader func(ctx context.Context, userID int64) (Credentials, error)

// Pool keeps at most one connection per user, used by one caller at a time, and closes it when idle. Pools are
// never shared across users (02 §6): the key is the user.
type Pool struct {
	cfg  Config
	load CredentialLoader
	idle time.Duration
	now  func() time.Time

	mu    sync.Mutex
	slots map[int64]*slot
}

type slot struct {
	mu       sync.Mutex // held for the whole of an operation: one command stream per connection
	sess     *Session
	lastUsed time.Time
}

// NewPool creates a pool. idle is how long an unused connection is kept (default 5 minutes).
func NewPool(cfg Config, load CredentialLoader, idle time.Duration) *Pool {
	if idle <= 0 {
		idle = 5 * time.Minute
	}
	return &Pool{cfg: cfg, load: load, idle: idle, now: time.Now, slots: map[int64]*slot{}}
}

func (p *Pool) slot(userID int64) *slot {
	p.mu.Lock()
	defer p.mu.Unlock()
	s := p.slots[userID]
	if s == nil {
		s = &slot{}
		p.slots[userID] = s
	}
	return s
}

// Do runs fn with the user's session. A connection that has gone away (the server timed it out, the network
// blipped) is replaced once, transparently. A refused login is returned as *AuthError and is NOT retried: the
// caller decides what to do, and the pool never hammers Dovecot with a password it knows is wrong (02 §4).
func (p *Pool) Do(ctx context.Context, userID int64, fn func(*Session) error) error {
	sl := p.slot(userID)
	sl.mu.Lock()
	defer sl.mu.Unlock()

	var lastErr error
	for attempt := 0; attempt < 2; attempt++ {
		if sl.sess == nil {
			creds, err := p.load(ctx, userID)
			if err != nil {
				return err
			}
			sess, err := Dial(ctx, p.cfg, creds.Login, creds.Password)
			if err != nil {
				return err
			}
			sl.sess = sess
		}
		sl.lastUsed = p.now()
		err := fn(sl.sess)
		var ce *ConnError
		if err == nil || !errors.As(err, &ce) {
			return err
		}
		sl.sess.Close() // a broken connection is never reused
		sl.sess = nil
		lastErr = err
		if ctx.Err() != nil {
			break
		}
	}
	return lastErr
}

// Drop closes a user's connection, for example after they disconnect their mailbox or change the password.
func (p *Pool) Drop(userID int64) {
	p.mu.Lock()
	sl := p.slots[userID]
	p.mu.Unlock()
	if sl == nil {
		return
	}
	sl.mu.Lock()
	defer sl.mu.Unlock()
	if sl.sess != nil {
		sl.sess.Close()
		sl.sess = nil
	}
}

// DropAll closes every connection. Call it when shutting down, and from tests.
func (p *Pool) DropAll() {
	p.mu.Lock()
	ids := make([]int64, 0, len(p.slots))
	for id := range p.slots {
		ids = append(ids, id)
	}
	p.mu.Unlock()
	for _, id := range ids {
		p.Drop(id)
	}
}

// CloseIdle closes connections unused for the idle time. Run it from Start, or call it from tests.
func (p *Pool) CloseIdle() int {
	p.mu.Lock()
	all := make([]*slot, 0, len(p.slots))
	for _, s := range p.slots {
		all = append(all, s)
	}
	p.mu.Unlock()
	closed := 0
	for _, sl := range all {
		if !sl.mu.TryLock() { // in use: not idle
			continue
		}
		if sl.sess != nil && p.now().Sub(sl.lastUsed) > p.idle {
			sl.sess.Close()
			sl.sess = nil
			closed++
		}
		sl.mu.Unlock()
	}
	return closed
}

// Start closes idle connections once a minute until ctx ends, then closes everything.
func (p *Pool) Start(ctx context.Context) {
	go func() {
		t := time.NewTicker(time.Minute)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				p.DropAll()
				return
			case <-t.C:
				p.CloseIdle()
			}
		}
	}()
}

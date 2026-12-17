package sessionstore

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/redis/go-redis/v9"
)

// An exclusive writer is required for the Redis-only execution repository.
// PostgreSQL mirrors have their own namespace and use the database's versions.
type Policy struct {
	Mirror                             bool
	RepairDir                          string
	ChatDays, RunDays, IdempotencyDays int
	OnLeaseLost                        func()
}

const leaseTime = 30 * time.Second

var ErrOwnership = errors.New("Redis workspace writer lease unavailable")
var renew = redis.NewScript(`if redis.call('get',KEYS[1])~=ARGV[1] then return 0 end
return redis.call('pexpire',KEYS[1],ARGV[2])`)
var release = redis.NewScript(`if redis.call('get',KEYS[1])==ARGV[1] then return redis.call('del',KEYS[1]) end return 0`)
var prune = redis.NewScript(`
local now=redis.call('TIME')[1]
local ids=redis.call('ZRANGEBYSCORE',KEYS[1],'-inf',now,'LIMIT',0,256)
for _,id in ipairs(ids) do
 redis.call('ZREM',KEYS[2],id)
 redis.call('ZREM',KEYS[1],id)
end
return #ids`)

func (m *Manager) start(ctx context.Context, p Policy) error {
	if p.ChatDays < 1 || p.ChatDays > 3650 || p.RunDays < 1 || p.RunDays > 3650 || p.IdempotencyDays < 1 || p.IdempotencyDays > p.RunDays {
		return errors.New("invalid Redis retention")
	}
	m.policy = p
	m.runPrefix = m.prefix
	if p.Mirror {
		m.runPrefix += "pg:"
		return nil
	}
	if p.RepairDir == "" {
		base, err := os.UserConfigDir()
		if err != nil {
			return errors.New("set AETHERFLOW_REPAIR_DIR to a persistent writable directory")
		}
		p.RepairDir = filepath.Join(base, "aetherflow", "repairs")
	}
	options := m.db.Options()
	namespace := fmt.Sprintf("%s/%d/%s", options.Addr, options.DB, m.prefix)
	m.dir = filepath.Join(p.RepairDir, fmt.Sprintf("%x", sha256.Sum256([]byte(namespace))))
	if err := os.MkdirAll(m.dir, 0700); err != nil {
		return err
	}
	info, err := os.Lstat(m.dir)
	if err != nil || !info.IsDir() || info.Mode().Perm()&0077 != 0 {
		return errors.New("insecure Redis repair directory")
	}
	m.owner = rand.Text()
	ok, err := m.db.SetNX(ctx, m.prefix+"writer", m.owner, leaseTime).Result()
	if err != nil || !ok {
		return ErrOwnership
	}
	bg, stop := context.WithCancel(context.Background())
	m.stop = stop
	m.done = make(chan struct{})
	go m.maintain(bg)
	return m.replay(ctx)
}

func (m *Manager) maintain(ctx context.Context) {
	defer close(m.done)
	tick := time.NewTicker(leaseTime / 5)
	defer tick.Stop()
	last := time.Now()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		probe, cancel := context.WithTimeout(ctx, 3*time.Second)
		ok, err := renew.Run(probe, m.db, []string{m.prefix + "writer"}, m.owner, leaseTime.Milliseconds()).Int()
		cancel()
		if ctx.Err() != nil {
			return
		}
		if err == nil && ok == 1 {
			last = time.Now()
			clean, end := context.WithTimeout(ctx, 2*time.Second)
			_ = prune.Run(clean, m.db, []string{m.prefix + "expiry", m.prefix + "recent"}).Err()
			end()
			continue
		}
		if err == nil || time.Since(last) >= leaseTime/2 {
			if m.policy.OnLeaseLost != nil {
				m.policy.OnLeaseLost()
			}
			return
		}
	}
}
func (m *Manager) Close() error {
	if m.stop != nil {
		m.stop()
		<-m.done
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		_ = release.Run(ctx, m.db, []string{m.prefix + "writer"}, m.owner).Err()
		cancel()
	}
	return m.db.Close()
}

// Package sessionstore owns Redis keys, atomic transitions and connection limits.
package sessionstore

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/redis/go-redis/v9"
	"github.com/reuien/aetherflow/internal/executor"
	"github.com/reuien/aetherflow/internal/runservice"
	rt "github.com/reuien/aetherflow/internal/runtime"
)

type Manager struct {
	db                    *redis.Client
	prefix                string
	runPrefix, owner, dir string
	policy                Policy
	stop                  context.CancelFunc
	done                  chan struct{}
}

func Open(ctx context.Context, address, workspace string) (*Manager, error) {
	return OpenWithPolicy(ctx, address, workspace, Policy{ChatDays: 90, RunDays: 30, IdempotencyDays: 7})
}
func OpenWithPolicy(ctx context.Context, address, workspace string, p Policy) (*Manager, error) {
	opt, err := redis.ParseURL(address)
	if err != nil {
		return nil, errors.New("invalid AETHERFLOW_REDIS_URL")
	}
	opt.DialTimeout = 2 * time.Second
	opt.ReadTimeout = 3 * time.Second
	opt.WriteTimeout = 3 * time.Second
	opt.ContextTimeoutEnabled = true
	opt.MaxRetries = 1
	opt.PoolSize = 16
	opt.MaxActiveConns = 32
	m := &Manager{db: redis.NewClient(opt), prefix: fmt.Sprintf("af:v1:%x:", sha256.Sum256([]byte(workspace)))}
	if err = m.Ready(ctx); err != nil {
		m.Close()
		return nil, errors.New("session Redis unavailable")
	}
	if err = m.start(ctx, p); err != nil {
		m.Close()
		return nil, err
	}
	return m, nil
}
func (m *Manager) Ready(ctx context.Context) error {
	if m.owner != "" {
		owner, err := m.db.Get(ctx, m.prefix+"writer").Result()
		if err != nil || owner != m.owner {
			return ErrOwnership
		}
		return nil
	}
	return m.db.Ping(ctx).Err()
}

var ErrConflict = errors.New("session version conflict")

func (m *Manager) chatKey(owner, id string) string {
	return fmt.Sprintf("%schat:{%x}:%s", m.prefix, sha256.Sum256([]byte(owner)), id)
}

type Snapshot struct {
	Version    int64           `json:"version"`
	Generation int64           `json:"generation"`
	Turns      json.RawMessage `json:"turns"`
}

func (m *Manager) Load(ctx context.Context, owner, id string) (Snapshot, error) {
	var s Snapshot
	b, e := m.db.Get(ctx, m.chatKey(owner, id)).Bytes()
	if errors.Is(e, redis.Nil) {
		return Snapshot{Turns: json.RawMessage("[]")}, nil
	}
	if e != nil {
		return s, e
	}
	e = json.Unmarshal(b, &s)
	return s, e
}

var swap = redis.NewScript(`
local old=redis.call('GET',KEYS[1])
if old==ARGV[3] then return 1 end
if old then
 local state=cjson.decode(old)
 if state.version~=tonumber(ARGV[1]) or state.generation~=tonumber(ARGV[2]) then return 0 end
elseif ARGV[1]~='0' or ARGV[2]~='0' then return 0 end
redis.call('SET',KEYS[1],ARGV[3],'EX',ARGV[4])
return 1`)

func (m *Manager) Save(ctx context.Context, owner, id string, s Snapshot, clear bool) (Snapshot, error) {
	next := s
	next.Version++
	if clear {
		next.Generation++
		next.Turns = json.RawMessage("[]")
	}
	data, err := json.Marshal(next)
	if err != nil {
		return s, err
	}
	ok, err := swap.Run(ctx, m.db, []string{m.chatKey(owner, id)}, s.Version, s.Generation, data, m.policy.ChatDays*86400).Int()
	if err != nil {
		return s, err
	}
	if ok == 0 {
		return s, ErrConflict
	}
	return next, nil
}

func (m *Manager) runKey(id string) string { return m.runPrefix + "run:" + id }
func (m *Manager) idemKey(key string) string {
	return fmt.Sprintf("%sidem:%x", m.prefix, sha256.Sum256([]byte(key)))
}

var reserve = redis.NewScript(`
if ARGV[5]=='' or redis.call('GET',KEYS[4])~=ARGV[5] then return redis.error_reply('writer lease lost') end
local existing=redis.call('GET',KEYS[2])
if existing then return existing end
if redis.call('EXISTS',KEYS[1])==1 then return redis.error_reply('duplicate run') end
redis.call('HSET',KEYS[1],'record',ARGV[2],'fingerprint',ARGV[3],'version',0,'terminal',0,'idem',KEYS[2])
redis.call('SET',KEYS[2],ARGV[1])
redis.call('ZADD',KEYS[3],'+inf',ARGV[1])
return ''`)

func (m *Manager) Reserve(ctx context.Context, r runservice.Record, key string, fp [32]byte) (runservice.Record, bool, error) {
	b, err := json.Marshal(r)
	if err != nil {
		return r, false, err
	}
	id, err := reserve.Run(ctx, m.db, []string{m.runKey(r.ID), m.idemKey(key), m.prefix + "recent", m.prefix + "writer"}, r.ID, b, fp[:], r.CreatedAt.UnixMicro(), m.owner).Text()
	if err != nil {
		return r, false, err
	}
	if id == "" || id == r.ID {
		return r, true, nil
	}
	hash, err := m.db.HGet(ctx, m.runKey(id), "fingerprint").Result()
	if err != nil {
		return r, false, err
	}
	if hash != string(fp[:]) {
		return r, false, runservice.ErrIdempotencyConflict
	}
	existing, err := m.ReadRun(ctx, id)
	return existing, false, err
}

var update = redis.NewScript(`
if ARGV[4]~='' and redis.call('GET',KEYS[3])~=ARGV[4] then return redis.error_reply('writer lease lost') end
local previous=redis.call('HGET',KEYS[1],'version')
if ARGV[4]~='' and not previous then return 0 end
if previous and tonumber(previous)>=tonumber(ARGV[1]) then
 return redis.call('HGET',KEYS[1],'record')==ARGV[2] and 1 or 0
end
redis.call('HSET',KEYS[1],'version',ARGV[1],'record',ARGV[2],'terminal',ARGV[3])
if ARGV[3]=='1' then
 redis.call('DEL',KEYS[2])
 redis.call('EXPIRE',KEYS[1],ARGV[5])
 if ARGV[4]~='' then
  local idem=redis.call('HGET',KEYS[1],'idem')
  if idem and redis.call('GET',idem)==ARGV[7] then redis.call('EXPIRE',idem,ARGV[6]) end
  redis.call('ZADD',KEYS[4],redis.call('TIME')[1]+tonumber(ARGV[5]),ARGV[7])
  redis.call('ZADD',KEYS[5],ARGV[8],ARGV[7])
 end
else
 redis.call('PERSIST',KEYS[1])
end
return 1`)

func (m *Manager) SaveRun(ctx context.Context, r runservice.Record, version int64) error {
	b, err := json.Marshal(r)
	if err != nil {
		return err
	}
	journal := m.owner != "" && r.CompletedAt != nil
	if journal {
		if err = m.stage(r.ID, version, b); err != nil {
			return err
		}
	}
	if err = m.write(ctx, r, version, b); err != nil {
		return err
	}
	if journal {
		return m.ack(r.ID)
	}
	return nil
}
func (m *Manager) write(ctx context.Context, r runservice.Record, version int64, b []byte) error {
	ok, err := update.Run(ctx, m.db, []string{m.runKey(r.ID), m.runKey(r.ID) + ":nodes", m.prefix + "writer", m.prefix + "expiry", m.prefix + "recent"}, version, b, r.CompletedAt != nil, m.owner, m.policy.RunDays*86400, m.policy.IdempotencyDays*86400, r.ID, r.CreatedAt.UnixMicro()).Int()
	if err != nil {
		return err
	}
	if ok == 0 {
		return runservice.ErrVersionConflict
	}
	return nil
}

var removeExpired = redis.NewScript(`
if redis.call('EXISTS',KEYS[2])==0 and redis.call('ZSCORE',KEYS[3],ARGV[1]) then
 redis.call('ZREM',KEYS[1],ARGV[1])
 redis.call('ZREM',KEYS[3],ARGV[1])
end
return 1`)

func (m *Manager) ReadRun(ctx context.Context, id string) (runservice.Record, error) {
	var r runservice.Record
	b, err := m.db.HGet(ctx, m.runKey(id), "record").Bytes()
	if errors.Is(err, redis.Nil) {
		if m.owner != "" {
			_ = removeExpired.Run(ctx, m.db, []string{m.prefix + "recent", m.runKey(id), m.prefix + "expiry"}, id).Err()
		}
		return r, runservice.ErrRunNotFound
	}
	if err != nil {
		return r, err
	}
	if err = json.Unmarshal(b, &r); err != nil || r.CompletedAt != nil {
		return r, err
	}
	fields, err := m.db.HGetAll(ctx, m.runKey(id)+":nodes").Result()
	if err != nil {
		return r, err
	}
	if r.Outputs == nil {
		r.Outputs = make(map[string]any)
	}
	if r.NodeUsage == nil {
		r.NodeUsage = make(map[string]executor.Usage)
	}
	for key, raw := range fields {
		var event rt.RuntimeEvent
		if err = json.Unmarshal([]byte(raw), &event); err != nil {
			return r, err
		}
		r.State.Nodes[key] = rt.NodeSnapshot{Status: event.Status, Attempts: event.Attempts}
		if event.Output != nil {
			r.Outputs[key] = event.Output
		}
		r.NodeUsage[key] = event.Usage
	}
	return r, nil
}
func (m *Manager) Recent(ctx context.Context, limit int) ([]string, error) {
	// Active runs sort ahead of completed history even for long-running jobs.
	active, err := m.db.ZCount(ctx, m.prefix+"recent", "+inf", "+inf").Result()
	if err != nil {
		return nil, err
	}
	if active > int64(limit) {
		return nil, errors.New("active Redis runs exceed configured recovery capacity")
	}
	return m.db.ZRevRange(ctx, m.prefix+"recent", 0, int64(limit-1)).Result()
}

// The legacy record has no terminal flag. Inspect it only on that path.
var saveNode = redis.NewScript(`
if ARGV[4]~='' and redis.call('GET',KEYS[3])~=ARGV[4] then return redis.error_reply('writer lease lost') end
local terminal=redis.call('HGET',KEYS[1],'terminal')
if not terminal then
 local parent=redis.call('HGET',KEYS[1],'record')
 if not parent or cjson.decode(parent).completed_at then return 0 end
elseif terminal~='0' then return 0 end
local old=redis.call('HGET',KEYS[2],ARGV[1])
if ARGV[6]=='SKIPPED' and old and old~=ARGV[2] then
 local state=cjson.decode(old).Status
 if state~='PENDING' and state~='READY' then return 0 end
end
if old then
 if old==ARGV[2] then return 1 end
 local prior=cjson.decode(old)
 if prior.Status=='SUCCESS' or prior.Status=='FAILED' or prior.Status=='CANCELLED' or prior.Status=='SKIPPED' then return 0 end
 if prior.ExpectedVersion+1~=tonumber(ARGV[3]) then return 0 end
elseif ARGV[3]~='0' then return 0 end
redis.call('HSET',KEYS[2],ARGV[1],ARGV[2])
if ARGV[4]=='' then redis.call('EXPIRE',KEYS[2],ARGV[5]) end
return 1`)

func (m *Manager) SaveNode(ctx context.Context, event rt.RuntimeEvent) error {
	event.ResumeOwner = ""
	b, err := json.Marshal(event)
	if err != nil {
		return err
	}
	key := m.runKey(event.RunID)
	ok, err := saveNode.Run(ctx, m.db, []string{key, key + ":nodes", m.prefix + "writer"}, event.NodeID, b, event.ExpectedVersion, m.owner, m.policy.RunDays*86400, string(event.Status)).Int()
	if err == nil && ok != 1 {
		return runservice.ErrVersionConflict
	}
	return err
}

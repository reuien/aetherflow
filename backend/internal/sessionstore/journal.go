package sessionstore

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/reuien/aetherflow/internal/runservice"
)

// Persist the exact CAS payload before the first terminal write. Replaying the
// same bytes also covers a lost acknowledgement after a successful Redis write.
type intent struct {
	Version int64
	Record  json.RawMessage
}

func (m *Manager) path(id string) string {
	return filepath.Join(m.dir, fmt.Sprintf("%x.json", sha256.Sum256([]byte(id))))
}
func (m *Manager) syncDir() error {
	d, err := os.Open(m.dir)
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}
func (m *Manager) stage(id string, v int64, b []byte) error {
	f, err := os.CreateTemp(m.dir, ".staging-")
	if err != nil {
		return err
	}
	name := f.Name()
	defer os.Remove(name)
	err = json.NewEncoder(f).Encode(intent{v, b})
	if err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	if err = os.Rename(name, m.path(id)); err != nil {
		return err
	}
	return m.syncDir()
}
func (m *Manager) ack(id string) error {
	if err := os.Remove(m.path(id)); err != nil && !os.IsNotExist(err) {
		return err
	}
	return m.syncDir()
}
func (m *Manager) replay(ctx context.Context) error {
	files, err := os.ReadDir(m.dir)
	if err != nil {
		return err
	}
	for _, f := range files {
		if err = ctx.Err(); err != nil {
			return err
		}
		if !strings.HasSuffix(f.Name(), ".json") {
			continue
		}
		path := filepath.Join(m.dir, f.Name())
		if !f.Type().IsRegular() {
			return errors.New("invalid repair file")
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		var entry intent
		var r runservice.Record
		if json.Unmarshal(b, &entry) != nil || json.Unmarshal(entry.Record, &r) != nil || r.CompletedAt == nil || entry.Version < 1 || m.path(r.ID) != path {
			return errors.New("invalid pending Redis snapshot")
		}
		if err = m.write(ctx, r, entry.Version, entry.Record); err != nil {
			return err
		}
		if err = m.ack(r.ID); err != nil {
			return err
		}
	}
	return nil
}

// StageFailure journals a failed start converted to a terminal record by
// the service after the non-terminal write budget was exhausted.
func (m *Manager) StageFailure(r runservice.Record, version int64) error {
	if m.owner == "" || r.CompletedAt == nil {
		return errors.New("invalid repair intent")
	}
	b, err := json.Marshal(r)
	if err != nil {
		return err
	}
	return m.stage(r.ID, version, b)
}

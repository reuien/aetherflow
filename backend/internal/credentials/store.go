// Package credentials stores workspace-bound secrets separately from workflow definitions.
package credentials

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"net/url"
	"strings"
	"time"
	"unicode"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

var (
	ErrInvalid     = errors.New("invalid credential name, type, HTTPS endpoint or secret")
	ErrConflict    = errors.New("credential name already exists")
	ErrMissing     = errors.New("credential not found")
	ErrUnavailable = errors.New("credential unavailable")
)

type Metadata struct {
	ID      string    `json:"id"`
	Name    string    `json:"name"`
	Type    string    `json:"type"`
	Updated time.Time `json:"updated_at"`
}

type Store struct {
	pool      *pgxpool.Pool
	workspace string
	box       cipher.AEAD
}

func New(pool *pgxpool.Pool, workspace, encoded string) (*Store, error) {
	key, err := base64.StdEncoding.Strict().DecodeString(encoded)
	if err != nil || len(key) != 32 || pool == nil || workspace == "" {
		return nil, errors.New("credentials require PostgreSQL, workspace and a base64-encoded 32-byte master key")
	}
	defer clear(key)
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, ErrUnavailable
	}
	box, err := cipher.NewGCMWithRandomNonce(block)
	if err != nil {
		return nil, ErrUnavailable
	}
	return &Store{pool, workspace, box}, nil
}

func (s *Store) Workspace() string { return s.workspace }

func (s *Store) aad(id, kind, endpoint string) []byte {
	return []byte(strings.Join([]string{"af-credential-v1", s.workspace, id, kind, endpoint}, "\x00"))
}

func validName(n string) bool {
	return len(n) > 0 && len(n) <= 128 && n == strings.TrimSpace(n) && strings.IndexFunc(n, unicode.IsControl) < 0
}

func validSecret(v string) bool {
	if len(v) < 8 || len(v) > 4096 {
		return false
	}
	for _, r := range v {
		if r < 33 || r > 126 {
			return false
		}
	}
	return true
}

func failure(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrMissing
	}
	var pg *pgconn.PgError
	if errors.As(err, &pg) && pg.Code == "23505" {
		return ErrConflict
	}
	return ErrUnavailable
}

const columns = "id,name,kind,updated_at"

func scan(row pgx.Row) (Metadata, error) {
	var m Metadata
	if err := row.Scan(&m.ID, &m.Name, &m.Type, &m.Updated); err != nil {
		return Metadata{}, failure(err)
	}
	return m, nil
}

func (s *Store) Create(ctx context.Context, name, kind, endpoint, secret string) (Metadata, error) {
	u, err := url.Parse(endpoint)
	if !validName(name) || !validSecret(secret) || (kind != "token" && kind != "api_key") ||
		strings.Contains(name, secret) || strings.Contains(endpoint, secret) ||
		err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil ||
		u.Fragment != "" || u.RawQuery != "" || u.ForceQuery || len(endpoint) > 2048 || u.String() != endpoint {
		return Metadata{}, ErrInvalid
	}
	var raw [16]byte
	rand.Read(raw[:])
	id := "cred_" + hex.EncodeToString(raw[:])
	data := s.box.Seal(nil, nil, []byte(secret), s.aad(id, kind, endpoint))
	return scan(s.pool.QueryRow(ctx, "INSERT INTO workflow_credentials(workspace_id,id,name,kind,endpoint,ciphertext) VALUES($1,$2,$3,$4,$5,$6) RETURNING "+columns, s.workspace, id, name, kind, endpoint, data))
}

func (s *Store) List(ctx context.Context) ([]Metadata, error) {
	rows, err := s.pool.Query(ctx, "SELECT "+columns+" FROM workflow_credentials WHERE workspace_id=$1 ORDER BY name", s.workspace)
	if err != nil {
		return nil, ErrUnavailable
	}
	defer rows.Close()
	out := []Metadata{}
	for rows.Next() {
		m, err := scan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	if rows.Err() != nil {
		return nil, ErrUnavailable
	}
	return out, nil
}

func (s *Store) Get(ctx context.Context, id string) (Metadata, error) {
	return scan(s.pool.QueryRow(ctx, "SELECT "+columns+" FROM workflow_credentials WHERE workspace_id=$1 AND id=$2", s.workspace, id))
}

func (s *Store) Update(ctx context.Context, id string, name, secret *string) (Metadata, error) {
	if name == nil && secret == nil || name != nil && !validName(*name) || secret != nil && !validSecret(*secret) {
		return Metadata{}, ErrInvalid
	}
	var data []byte
	if secret != nil {
		var kind, endpoint, currentName string
		if err := s.pool.QueryRow(ctx, "SELECT kind,endpoint,name FROM workflow_credentials WHERE workspace_id=$1 AND id=$2", s.workspace, id).Scan(&kind, &endpoint, &currentName); err != nil {
			return Metadata{}, failure(err)
		}
		if name != nil {
			currentName = *name
		}
		if strings.Contains(currentName, *secret) || strings.Contains(endpoint, *secret) {
			return Metadata{}, ErrInvalid
		}
		data = s.box.Seal(nil, nil, []byte(*secret), s.aad(id, kind, endpoint))
	}
	return scan(s.pool.QueryRow(ctx, "UPDATE workflow_credentials SET name=coalesce($3,name),ciphertext=coalesce($4,ciphertext),updated_at=clock_timestamp() WHERE workspace_id=$1 AND id=$2 RETURNING "+columns, s.workspace, id, name, data))
}

func (s *Store) Delete(ctx context.Context, id string) error {
	tag, err := s.pool.Exec(ctx, "DELETE FROM workflow_credentials WHERE workspace_id=$1 AND id=$2", s.workspace, id)
	if err != nil {
		return ErrUnavailable
	}
	if tag.RowsAffected() == 0 {
		return ErrMissing
	}
	return nil
}

// Resolve is only used at the outbound request boundary. The destination is immutable.
func (s *Store) Resolve(ctx context.Context, id, endpoint string) (string, string, error) {
	if s == nil {
		return "", "", ErrUnavailable
	}
	var kind string
	var data []byte
	err := s.pool.QueryRow(ctx, "SELECT kind,ciphertext FROM workflow_credentials WHERE workspace_id=$1 AND id=$2 AND endpoint=$3", s.workspace, id, endpoint).Scan(&kind, &data)
	if err != nil {
		return "", "", ErrUnavailable
	}
	plain, err := s.box.Open(nil, nil, data, s.aad(id, kind, endpoint))
	if err != nil {
		return "", "", ErrUnavailable
	}
	defer clear(plain)
	return kind, string(plain), nil
}

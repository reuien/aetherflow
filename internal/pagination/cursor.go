// Package pagination defines bounded cursor pagination for management queries.
package pagination

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"time"
)

var ErrInvalid = errors.New("invalid pagination")

type Key struct {
	CreatedAt time.Time `json:"created_at"`
	ID        string    `json:"id"`
}

type cursor struct {
	Scope string `json:"scope"`
	Key   Key    `json:"key"`
}

// Parse binds a cursor to the original filter and validates resource bounds.
func Parse(limit int, encoded, scope string) (int, *Key, error) {
	if limit == 0 {
		limit = 20
	}
	if limit < 1 || limit > 100 || len(encoded) > 2048 {
		return 0, nil, ErrInvalid
	}
	if encoded == "" {
		return limit, nil, nil
	}
	data, err := base64.RawURLEncoding.DecodeString(encoded)
	if err != nil {
		return 0, nil, ErrInvalid
	}
	var value cursor
	if json.Unmarshal(data, &value) != nil || value.Scope != scope || !validKey(value.Key) {
		return 0, nil, ErrInvalid
	}
	return limit, &value.Key, nil
}

func Encode(scope string, key Key) (string, error) {
	if !validKey(key) {
		return "", ErrInvalid
	}
	data, err := json.Marshal(cursor{Scope: scope, Key: key})
	if err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(data), nil
}

// Before compares descending pagination keys, including timestamp ties.
func Before(key, after Key) bool {
	return key.CreatedAt.Before(after.CreatedAt) || key.CreatedAt.Equal(after.CreatedAt) && key.ID < after.ID
}

func validKey(key Key) bool {
	return !key.CreatedAt.IsZero() && key.CreatedAt.Year() >= 1 && key.CreatedAt.Year() <= 9999 && key.ID != "" && len(key.ID) <= 256
}

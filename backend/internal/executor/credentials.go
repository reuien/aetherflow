package executor

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"
)

// CredentialResolver is bound to the authenticated workspace at startup.
type CredentialResolver interface {
	Resolve(context.Context, string, string) (kind, secret string, err error)
}

var errCredential = errors.New("credential unavailable or destination not permitted")
var errReflection = errors.New("upstream response contained protected credentials")

func inject(req *http.Request, store CredentialResolver, id string, model bool) (string, error) {
	if store == nil || req.URL.Scheme != "https" || req.URL.User != nil {
		return "", errCredential
	}
	ctx, cancel := context.WithTimeout(req.Context(), 5*time.Second)
	defer cancel()
	kind, secret, err := store.Resolve(ctx, id, req.URL.String())
	if err != nil || secret == "" || (kind != "token" && kind != "api_key") {
		if req.Context().Err() != nil {
			return "", req.Context().Err()
		}
		return "", errCredential
	}
	if model || kind == "token" {
		req.Header.Set("Authorization", "Bearer "+secret)
	} else {
		req.Header.Set("X-API-Key", secret)
	}
	return secret, nil
}

// Inspect decoded JSON strings too, so escaped reflections cannot enter downstream nodes.
func reflected(body, secret string) bool {
	if secret == "" {
		return false
	}
	if strings.Contains(body, secret) {
		return true
	}
	if !strings.Contains(body, "\\") {
		return false
	}
	dec := json.NewDecoder(strings.NewReader(body))
	dec.UseNumber()
	for {
		v, err := dec.Token()
		if err != nil {
			return false
		}
		if s, ok := v.(string); ok && strings.Contains(s, secret) {
			return true
		}
	}
}

func protectedError(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if errors.Is(err, ErrResponseTooLarge) {
		return ErrResponseTooLarge
	}
	return errors.New("credentialed upstream request failed")
}

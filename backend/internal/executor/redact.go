package executor

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"
)

const redacted = "[REDACTED]"

var (
	secretField = regexp.MustCompile(`(?i)^(?:.*[-_])?(?:authorization|cookie|password|passwd|secret|clientsecret|token|accesstoken|refreshtoken|idtoken|api[-_]?key|private[-_]?key|session[-_]?id|credential|credentials|signature)$`)
	credential  = regexp.MustCompile(`(?i)\b(?:(?:bearer|basic)[ \t]+[a-z0-9._~+/=-]+|sk-[a-z0-9_-]{12,}|gh[pousr]_[a-z0-9_]{12,}|github_pat_[a-z0-9_]{12,})`)
	assignment  = regexp.MustCompile(`(?i)\b((?:[a-z]+[-_])*(?:password|passwd|authorization|cookie|secret|token|api[-_]?key|accessToken|refreshToken|clientSecret|session[-_]?id|signature)["']?[ \t]*[:=][ \t]*)(?:"[^"\r\n]*"|'[^'\r\n]*'|[^\s&,;]+)`)
	cookieLine  = regexp.MustCompile(`(?im)^(?:set-cookie|cookie|authorization|proxy-authorization):[^\r\n]*`)
)

func cleanText(text string) string {
	text = cookieLine.ReplaceAllString(text, redacted)
	text = credential.ReplaceAllString(text, redacted)
	return assignment.ReplaceAllString(text, "${1}"+redacted)
}

// Redact decoded keys too, including escaped JSON names. Preserve JSON numbers
// and the original byte representation when no field needs filtering.
func cleanValue(v any, depth int) (any, bool) {
	if depth > 128 {
		return redacted, true
	}
	changed := false
	switch x := v.(type) {
	case map[string]any:
		for k, item := range x {
			if secretField.MatchString(k) {
				x[k] = redacted
				changed = true
				continue
			}
			if val, ok := cleanValue(item, depth+1); ok {
				x[k] = val
				changed = true
			}
		}
	case []any:
		for i, item := range x {
			if val, ok := cleanValue(item, depth+1); ok {
				x[i] = val
				changed = true
			}
		}
	case string:
		out := cleanText(x)
		return out, out != x
	}
	return v, changed
}
func cleanBody(raw []byte, limit int64) (string, error) {
	var body string
	if json.Valid(raw) {
		d := json.NewDecoder(bytes.NewReader(raw))
		d.UseNumber()
		var v any
		if err := d.Decode(&v); err != nil {
			return "", errors.New("invalid HTTP JSON")
		}
		if safe, changed := cleanValue(v, 0); changed {
			encoded, err := json.Marshal(safe)
			if err != nil {
				return "", errors.New("invalid HTTP JSON")
			}
			body = string(encoded)
		} else {
			body = string(raw)
		}
	} else {
		body = cleanText(string(raw))
	}
	if int64(len(body)) > limit {
		return "", ErrResponseTooLarge
	}
	return body, nil
}
func safeHeaders(src http.Header) http.Header {
	dst := make(http.Header)
	for k, values := range src {
		switch http.CanonicalHeaderKey(k) {
		case "Content-Type", "Content-Length", "Content-Language", "Last-Modified", "Date", "Etag", "Retry-After", "X-Result", "X-Ratelimit-Remaining", "X-Ratelimit-Reset":
			for _, v := range values {
				if len(v) <= 1024 && len(dst.Values(k)) < 4 {
					dst.Add(k, cleanText(v))
				}
			}
		}
	}
	return dst
}

// Keep errors.Is/As for cancellation and optional-source fallback without
// serializing URLs, query strings or third-party error text into checkpoints.
type transportFailure struct{ cause error }

func (e transportFailure) Unwrap() error { return e.cause }
func (e transportFailure) Error() string {
	for _, code := range networkDiagnostics {
		if strings.Contains(e.cause.Error(), code+":") {
			return "executor: " + code + ": HTTP destination outside the allowed public network range"
		}
	}
	if strings.Contains(e.cause.Error(), "outside the allowed public network range") {
		return "executor: HTTP destination outside the allowed public network range"
	}
	for _, err := range []error{context.Canceled, context.DeadlineExceeded} {
		if errors.Is(e.cause, err) {
			return fmt.Sprintf("executor: HTTP request: %v", err)
		}
	}
	return "executor: HTTP transport failed"
}

var networkDiagnostics = []string{"fake_ip_disabled", "fake_ip_domain_denied", "fake_ip_invalid_host", "trusted_dns_timeout", "trusted_dns_failed", "trusted_dns_empty", "trusted_dns_blocked"}

// DebugPreview applies the HTTP credential policy to a detached JSON copy.
func DebugPreview(v any) (json.RawMessage, error) {
	raw, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	const limit = 512 << 10
	if len(raw) > limit {
		return nil, ErrResponseTooLarge
	}
	safe, err := cleanBody(raw, limit)
	return json.RawMessage(safe), err
}

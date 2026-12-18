// Package safelog filters untrusted values at the process logging boundary.
package safelog

import (
	"context"
	"fmt"
	"github.com/redis/go-redis/v9"
	"io"
	"log/slog"
	"regexp"
	"strings"
)

var sensitive = regexp.MustCompile(`(?i)password|passwd|secret|token|authorization|cookie|credential|api[-_]?key|session[-_]?key|dsn|bearer[ \t]|://|[?&][^ ]+=|sk-[a-z0-9_-]{10,}|gh[pousr]_`)

// PublicMessage is a final guard for API messages already mapped to public errors.
func PublicMessage(message string) string {
	if len(message) > 512 || sensitive.MatchString(message) || strings.ContainsAny(message, "\r\n") {
		return "request failed"
	}
	return message
}

func filter(groups []string, a slog.Attr) slog.Attr {
	for _, group := range groups {
		if sensitive.MatchString(group) {
			return slog.String(a.Key, "[redacted]")
		}
	}
	if a.Key == "input_tokens" || a.Key == "output_tokens" {
		if a.Value.Kind() == slog.KindInt64 {
			return a
		}
	}
	if sensitive.MatchString(a.Key) || a.Key == "workflow" || a.Key == "node_id" {
		return slog.String(a.Key, "[redacted]")
	}
	if err, ok := a.Value.Any().(error); ok {
		return slog.String(a.Key, fmt.Sprintf("%T", err))
	}
	// Do not let JSON marshaling expose fields inside arbitrary maps, structs or slices.
	if a.Value.Kind() == slog.KindAny {
		if _, ok := a.Value.Any().(slog.Level); ok && a.Key == slog.LevelKey {
			return a
		}
		return slog.String(a.Key, "[redacted]")
	}
	if a.Value.Kind() == slog.KindString {
		s := a.Value.String()
		if len(s) > 512 || sensitive.MatchString(s) || strings.ContainsAny(s, "\r\n") {
			return slog.String(a.Key, "[redacted]")
		}
	}
	return a
}
func New(w io.Writer) *slog.Logger {
	return slog.New(slog.NewJSONHandler(w, &slog.HandlerOptions{ReplaceAttr: filter}))
}

type redisLog struct{}

func (redisLog) Printf(ctx context.Context, _ string, _ ...interface{}) {
	slog.WarnContext(ctx, "Redis client diagnostic suppressed")
}
func Install(l *slog.Logger) { slog.SetDefault(l); redis.SetLogger(redisLog{}) }

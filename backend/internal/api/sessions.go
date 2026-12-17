package api

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/reuien/aetherflow/internal/sessionstore"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"time"
)

type ConversationStore interface {
	Load(context.Context, string, string) (sessionstore.Snapshot, error)
	Save(context.Context, string, string, sessionstore.Snapshot, bool) (sessionstore.Snapshot, error)
}

var sessionID = regexp.MustCompile("^[a-zA-Z0-9_-]{1,96}$")
var capability = regexp.MustCompile("^[a-f0-9]{64}$")

type source struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	Text  string `json:"text"`
	URL   string `json:"url,omitempty"`
}
type turn struct {
	ID       string   `json:"id"`
	Question string   `json:"question"`
	Created  int64    `json:"created"`
	Scope    string   `json:"scope"`
	Sources  []source `json:"sources"`
	Answer   *string  `json:"answer,omitempty"`
	Failure  string   `json:"failure,omitempty"`
}

func validateTurns(s *sessionstore.Snapshot) bool {
	var rows []turn
	if json.Unmarshal(s.Turns, &rows) != nil || rows == nil || len(rows) > 1000 {
		return false
	}
	seen := map[string]bool{}
	for _, r := range rows {
		if !sessionID.MatchString(r.ID) || seen[r.ID] || r.Question == "" || r.Created <= 0 || r.Sources == nil || len(r.Sources) > 6 {
			return false
		}
		seen[r.ID] = true
		for _, v := range r.Sources {
			if !sessionID.MatchString(v.ID) {
				return false
			}
			if v.URL != "" {
				u, e := url.Parse(v.URL)
				if e != nil || u.Host == "" || u.User != nil || (u.Scheme != "https" && u.Scheme != "http") {
					return false
				}
			}
		}
	}
	s.Turns, _ = json.Marshal(rows)
	return true
}
func (h *Handler) conversation(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if h.sessions == nil {
		writeJSON(w, 503, errorResponse{"sessions_disabled", "未启用 Redis 会话服务"})
		return
	}
	id, owner := r.PathValue("id"), r.Header.Get("X-Session-Key")
	if !sessionID.MatchString(id) || !capability.MatchString(owner) {
		writeJSON(w, 400, errorResponse{"invalid_session", "无效会话标识"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 4*time.Second)
	defer cancel()
	var s sessionstore.Snapshot
	var err error
	if r.Method == http.MethodGet || r.Method == http.MethodHead {
		s, err = h.sessions.Load(ctx, owner, id)
	} else {
		raw, e := io.ReadAll(http.MaxBytesReader(w, r.Body, 8<<20))
		if e != nil || json.Unmarshal(raw, &s) != nil || s.Version < 0 || s.Generation < 0 || (r.Method != http.MethodDelete && !validateTurns(&s)) {
			writeJSON(w, 400, errorResponse{"invalid_session", "请求过大或对话格式无效"})
			return
		}
		s, err = h.sessions.Save(ctx, owner, id, s, r.Method == http.MethodDelete)
	}
	if errors.Is(err, sessionstore.ErrConflict) {
		writeJSON(w, 409, errorResponse{"session_conflict", "对话已变化，请重新同步"})
		return
	}
	if err != nil {
		writeJSON(w, 503, errorResponse{"session_unavailable", "Redis 暂不可用，请稍后重试"})
		return
	}
	writeJSON(w, 200, s)
}

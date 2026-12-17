package api

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"
)

type Identity struct{ WorkspaceID, PrincipalID string }
type identityKey struct{}

func Caller(ctx context.Context) (Identity, bool) {
	v, ok := ctx.Value(identityKey{}).(Identity)
	return v, ok
}

type Access struct {
	workspace string
	token     [32]byte
	local     bool
	mu        sync.Mutex
	rate      int
	available float64
	updated   time.Time
}

var workspaceName = regexp.MustCompile(`^[A-Za-z0-9_-]{1,96}$`)

func NewAccess(workspace, token, address string, local bool, rpm int) (*Access, error) {
	if !workspaceName.MatchString(workspace) || rpm < 0 || rpm > 1000000 {
		return nil, errors.New("invalid workspace or request limit")
	}
	if token != "" {
		if len(token) < 32 || len(token) > 512 || strings.ContainsAny(token, " \t\r\n") {
			return nil, errors.New("API token must be 32-512 characters without whitespace")
		}
		local = false
	} else {
		addr, err := netip.ParseAddrPort(address)
		if !local || err != nil || !addr.Addr().IsLoopback() {
			return nil, errors.New("set AETHERFLOW_API_TOKEN or explicitly enable local access on loopback")
		}
	}
	return &Access{workspace: workspace, token: sha256.Sum256([]byte("Bearer " + token)), local: local, rate: rpm, available: float64(rpm), updated: time.Now()}, nil
}
func localHost(host string) bool {
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	if host == "localhost" {
		return true
	}
	ip, err := netip.ParseAddr(strings.Trim(host, "[]"))
	return err == nil && ip.IsLoopback()
}
func (a *Access) authorize(r *http.Request) bool {
	if a.local {
		peer, err := netip.ParseAddrPort(r.RemoteAddr)
		if err != nil || !peer.Addr().IsLoopback() || !localHost(r.Host) {
			return false
		}
		if raw := r.Header.Get("Origin"); raw != "" {
			u, err := url.Parse(raw)
			if err != nil || !localHost(u.Host) || (u.Scheme != "http" && u.Scheme != "https") {
				return false
			}
		}
		return r.Header.Get("Sec-Fetch-Site") != "cross-site"
	}
	hash := sha256.Sum256([]byte(r.Header.Get("Authorization")))
	return len(r.Header.Values("Authorization")) == 1 && subtle.ConstantTimeCompare(a.token[:], hash[:]) == 1
}
func (a *Access) allow() bool {
	if a.rate == 0 {
		return true
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	now := time.Now()
	a.available = min(float64(a.rate), a.available+now.Sub(a.updated).Minutes()*float64(a.rate))
	a.updated = now
	if a.available < 1 {
		return false
	}
	a.available--
	return true
}

// One authenticated collaborator has access to the entire bound store.
// No resource handler is reachable via a caller-selected workspace.
func (a *Access) Wrap(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		secureHeaders(w)
		if (r.URL.Path == "/healthz" || r.URL.Path == "/readyz") && (r.Method == "GET" || r.Method == "HEAD") {
			next.ServeHTTP(w, r)
			return
		}
		if !a.authorize(r) {
			w.Header().Set("WWW-Authenticate", "Bearer")
			writeError(w, 401, "unauthorized", errors.New("authentication required"))
			return
		}
		if r.Header.Get("X-Workspace-ID") != "" && r.Header.Get("X-Workspace-ID") != a.workspace || r.Header.Get("X-Principal-ID") != "" {
			writeError(w, 403, "forbidden", errors.New("workspace mismatch"))
			return
		}
		if !a.allow() {
			w.Header().Set("Retry-After", "60")
			writeError(w, 429, "rate_limited", errors.New("workspace request limit exceeded"))
			return
		}
		id := Identity{a.workspace, "invited"}
		if a.local {
			id.PrincipalID = "local"
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), identityKey{}, id)))
	})
}
func secureHeaders(w http.ResponseWriter) {
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("X-Frame-Options", "DENY")
}

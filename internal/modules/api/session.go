package api

// S7a browser authentication: an opaque session cookie exchanged for a
// principal's token (POST /v1/session), CSRF protection of unsafe cookie
// requests, a restricted CORS policy and the optional static UI with a
// strict Content-Security-Policy.
//
// Model:
//   - Bearer tokens stay the CLI/API method and are checked first. A request
//     with an Authorization header never falls back to the cookie.
//   - The cookie holds 32 random bytes (base64url). Only their SHA-256 is
//     kept, in a bounded in-memory table with an absolute TTL and an idle
//     timeout; logout deletes the entry. The token is never stored in the
//     cookie, never returned and never logged. Sessions do not survive an
//     api restart and are not shared between api replicas (log in again).
//   - Cookie attributes: HttpOnly, SameSite=Strict, Path=/, and Secure with
//     the __Host- prefix unless secure_cookie is false (loopback only).
//   - Unsafe methods (anything but GET/HEAD/OPTIONS) authenticated by the
//     cookie must carry X-CSRF-Token equal to the session's CSRF token
//     (synchronizer token, constant-time comparison) and, when the browser
//     sends Origin, an Origin of this host or of api.cors.allowed_origins.
//   - Administrator browser sessions exist only with api.session.allow_admin
//     and use the shorter admin TTL: an administrator token is typed once
//     into the login form and is not kept by the browser afterwards.
//   - CORS: without api.cors.allowed_origins no CORS header is ever sent
//     (same origin only). Listed origins get credentials-enabled CORS.

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"io/fs"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path"
	"slices"
	"strings"
	"sync"
	"time"
)

// SessionOptions configures browser sessions (api.session).
type SessionOptions struct {
	Enabled          bool
	TTL              time.Duration
	IdleTimeout      time.Duration
	AllowAdmin       bool
	AdminTTL         time.Duration
	Secure           bool
	MaxSessions      int
	MaxLoginFailures int
}

// Cookie names: the __Host- prefix requires Secure, Path=/ and no Domain.
const (
	cookieSecure   = "__Host-booeluo_session"
	cookieInsecure = "booeluo_session"
	csrfHeader     = "X-CSRF-Token"
)

func (o SessionOptions) cookieName() string {
	if o.Secure {
		return cookieSecure
	}
	return cookieInsecure
}

type sessionEntry struct {
	principal principal
	csrf      string
	created   time.Time
	expires   time.Time
	lastUsed  time.Time
}

// sessionStore is the bounded in-memory session table keyed by the
// SHA-256 of the cookie value.
type sessionStore struct {
	mu       sync.Mutex
	opts     SessionOptions
	sessions map[[sha256.Size]byte]*sessionEntry
	failures map[string]*loginWindow
}

type loginWindow struct {
	start time.Time
	count int
}

func newSessionStore(o SessionOptions) *sessionStore {
	return &sessionStore{opts: o, sessions: map[[sha256.Size]byte]*sessionEntry{}, failures: map[string]*loginWindow{}}
}

func randomToken() string {
	var b [32]byte
	_, _ = rand.Read(b[:])
	return base64.RawURLEncoding.EncodeToString(b[:])
}

// create stores a new session and returns its cookie value. The oldest
// sessions are evicted when the table is full.
func (st *sessionStore) create(p principal, now time.Time) (string, *sessionEntry) {
	ttl := st.opts.TTL
	if p.admin {
		ttl = st.opts.AdminTTL
	}
	id := randomToken()
	e := &sessionEntry{principal: p, csrf: randomToken(), created: now, expires: now.Add(ttl), lastUsed: now}
	st.mu.Lock()
	defer st.mu.Unlock()
	st.sweepLocked(now)
	for len(st.sessions) >= st.opts.MaxSessions {
		var oldest [sha256.Size]byte
		var oldestAt time.Time
		first := true
		for k, v := range st.sessions {
			if first || v.lastUsed.Before(oldestAt) {
				oldest, oldestAt, first = k, v.lastUsed, false
			}
		}
		delete(st.sessions, oldest)
	}
	st.sessions[sha256.Sum256([]byte(id))] = e
	return id, e
}

func (st *sessionStore) sweepLocked(now time.Time) {
	for k, v := range st.sessions {
		if st.expiredLocked(v, now) {
			delete(st.sessions, k)
		}
	}
}

func (st *sessionStore) expiredLocked(e *sessionEntry, now time.Time) bool {
	return !now.Before(e.expires) || now.Sub(e.lastUsed) >= st.opts.IdleTimeout
}

// lookup returns a copy of the live session of cookie value id and
// refreshes its idle timer.
func (st *sessionStore) lookup(id string, now time.Time) (sessionEntry, bool) {
	if id == "" || len(id) > 128 {
		return sessionEntry{}, false
	}
	k := sha256.Sum256([]byte(id))
	st.mu.Lock()
	defer st.mu.Unlock()
	e, ok := st.sessions[k]
	if !ok {
		return sessionEntry{}, false
	}
	if st.expiredLocked(e, now) {
		delete(st.sessions, k)
		return sessionEntry{}, false
	}
	e.lastUsed = now
	return *e, true
}

func (st *sessionStore) remove(id string) {
	k := sha256.Sum256([]byte(id))
	st.mu.Lock()
	delete(st.sessions, k)
	st.mu.Unlock()
}

// throttled reports whether addr exhausted its failed logins in the
// current minute (seconds to wait when it did).
func (st *sessionStore) throttled(addr string, now time.Time) int {
	st.mu.Lock()
	defer st.mu.Unlock()
	w, ok := st.failures[addr]
	if !ok || now.Sub(w.start) >= time.Minute {
		return 0
	}
	if w.count >= st.opts.MaxLoginFailures {
		return int(time.Minute.Seconds() - now.Sub(w.start).Seconds() + 1)
	}
	return 0
}

func (st *sessionStore) failed(addr string, now time.Time) {
	st.mu.Lock()
	defer st.mu.Unlock()
	if len(st.failures) > 4096 {
		for k, v := range st.failures {
			if now.Sub(v.start) >= time.Minute {
				delete(st.failures, k)
			}
		}
		if len(st.failures) > 4096 {
			clear(st.failures)
		}
	}
	w, ok := st.failures[addr]
	if !ok || now.Sub(w.start) >= time.Minute {
		st.failures[addr] = &loginWindow{start: now, count: 1}
		return
	}
	w.count++
}

var (
	errSessionsDisabled = newError(http.StatusNotFound, "sessions_disabled", "browser sessions are not enabled on this server")
	errAdminSession     = newError(http.StatusForbidden, "admin_session_disabled", "administrator browser sessions are not enabled; use a bearer token")
	errCSRF             = newError(http.StatusForbidden, "csrf_failed", "a valid X-CSRF-Token header is required for this request")
	errOrigin           = newError(http.StatusForbidden, "origin_not_allowed", "requests from this origin are not allowed")
	errBadCredential    = newError(http.StatusUnauthorized, "unauthorized", "the credential is not valid")
)

func safeMethod(m string) bool {
	return m == http.MethodGet || m == http.MethodHead || m == http.MethodOptions
}

// originAllowed reports whether the request's Origin header (if any) is
// this host or a configured origin. A missing Origin is allowed (non-browser
// clients, same-origin GETs); "null" is not.
func (s *Server) originAllowed(r *http.Request) bool {
	o := r.Header.Get("Origin")
	if o == "" {
		return true
	}
	if slices.Contains(s.opts.CORSOrigins, o) {
		return true
	}
	u, err := url.Parse(o)
	if err != nil || u.Host == "" {
		return false
	}
	return strings.EqualFold(u.Host, r.Host)
}

// sessionPrincipal authenticates a request without Authorization header by
// its session cookie, enforcing CSRF on unsafe methods.
func (s *Server) sessionPrincipal(r *http.Request) (*principal, *apiError) {
	if s.sessions == nil {
		return nil, errUnauthorized
	}
	c, err := r.Cookie(s.opts.Session.cookieName())
	if err != nil {
		return nil, errUnauthorized
	}
	e, ok := s.sessions.lookup(c.Value, s.opts.Now())
	if !ok {
		return nil, errUnauthorized
	}
	p := e.principal
	p.session = c.Value
	p.csrf = e.csrf
	p.expires = e.expires
	if !safeMethod(r.Method) {
		if !s.originAllowed(r) {
			return nil, errOrigin
		}
		got := r.Header.Get(csrfHeader)
		if got == "" || subtle.ConstantTimeCompare([]byte(got), []byte(e.csrf)) != 1 {
			return nil, errCSRF
		}
	}
	return &p, nil
}

// --- /v1/session --------------------------------------------------------------

type featuresView struct {
	Uploads        bool `json:"uploads"`
	Booru          bool `json:"booru"`
	Knowledge      bool `json:"knowledge"`
	Regions        bool `json:"regions"`
	Writeback      bool `json:"writeback"`
	Lifecycle      bool `json:"lifecycle"`
	MediaArtifacts bool `json:"media_artifacts"`
}

type sessionBody struct {
	Principal string       `json:"principal"`
	Role      string       `json:"role"`
	Auth      string       `json:"auth"`
	CSRFToken string       `json:"csrf_token,omitempty"`
	ExpiresAt *string      `json:"expires_at,omitempty"`
	Features  featuresView `json:"features"`
}

func (s *Server) features() featuresView {
	return featuresView{Uploads: s.opts.Uploads.Enabled, Booru: s.st.Booru != nil, Knowledge: s.st.Knowledge != nil,
		Regions: s.st.Regions != nil, Writeback: s.st.Writeback != nil, Lifecycle: s.st.Lifecycle != nil,
		MediaArtifacts: s.st.Artifacts != nil}
}

func roleName(p *principal) string {
	if p.admin {
		return "admin"
	}
	return "client"
}

func (s *Server) sessionView(p *principal) sessionBody {
	b := sessionBody{Principal: p.name, Role: roleName(p), Auth: "bearer", Features: s.features()}
	if p.session != "" {
		b.Auth = "session"
		b.CSRFToken = p.csrf
		exp := timestamp(p.expires)
		b.ExpiresAt = &exp
	}
	return b
}

type loginRequest struct {
	Token string `json:"token"`
}

// createSession exchanges a principal's token for a session cookie.
func (s *Server) createSession(w http.ResponseWriter, r *http.Request, _ *principal) {
	if s.sessions == nil {
		s.writeError(w, r, errSessionsDisabled)
		return
	}
	// Login CSRF: a cross-site form cannot send application/json without a
	// preflight, and a browser Origin must be this host or allowed.
	if !s.originAllowed(r) {
		s.writeError(w, r, errOrigin)
		return
	}
	now := s.opts.Now()
	addr := remoteAddr(r)
	if wait := s.sessions.throttled(addr, now); wait > 0 {
		s.writeError(w, r, &apiError{status: http.StatusTooManyRequests, code: "too_many_attempts",
			message: "too many failed logins; retry later", retryAfter: wait})
		return
	}
	var req loginRequest
	if e := s.decodeJSON(w, r, &req); e != nil {
		s.writeError(w, r, e)
		return
	}
	if req.Token == "" || len(req.Token) > maxTokenLen {
		s.sessions.failed(addr, now)
		s.writeError(w, r, errBadCredential)
		return
	}
	p, ok := s.auth.lookup(req.Token)
	if !ok {
		s.sessions.failed(addr, now)
		s.log.Warn("session login failed", "request_id", requestID(r.Context()), "remote_addr", addr)
		s.writeError(w, r, errBadCredential)
		return
	}
	if p.admin && !s.opts.Session.AllowAdmin {
		s.writeError(w, r, errAdminSession)
		return
	}
	// Replace an existing session of this browser.
	if c, err := r.Cookie(s.opts.Session.cookieName()); err == nil {
		s.sessions.remove(c.Value)
	}
	id, e := s.sessions.create(*p, now)
	http.SetCookie(w, s.sessionCookie(id, e.expires))
	p.session, p.csrf, p.expires = id, e.csrf, e.expires
	s.log.Info("session created", "request_id", requestID(r.Context()), "principal", p.name, "role", roleName(p))
	s.writeJSON(w, r, http.StatusOK, s.sessionView(p))
}

func (s *Server) sessionCookie(value string, expires time.Time) *http.Cookie {
	c := &http.Cookie{Name: s.opts.Session.cookieName(), Value: value, Path: "/", HttpOnly: true,
		Secure: s.opts.Session.Secure, SameSite: http.SameSiteStrictMode}
	if value == "" {
		c.MaxAge = -1
	} else {
		c.Expires = expires.UTC()
		c.MaxAge = int(expires.Sub(s.opts.Now()).Seconds())
	}
	return c
}

func (s *Server) getSession(w http.ResponseWriter, r *http.Request, p *principal) {
	s.writeJSON(w, r, http.StatusOK, s.sessionView(p))
}

func (s *Server) deleteSession(w http.ResponseWriter, r *http.Request, p *principal) {
	if e := s.requireEmptyBody(w, r); e != nil {
		s.writeError(w, r, e)
		return
	}
	if p.session != "" && s.sessions != nil {
		s.sessions.remove(p.session)
		http.SetCookie(w, s.sessionCookie("", time.Time{}))
	}
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusNoContent)
}

var sessionRouteTable = []routeSpec{
	{http.MethodPost, "/v1/session", authNone, false, (*Server).createSession},
	{http.MethodGet, "/v1/session", authClient, false, (*Server).getSession},
	{http.MethodDelete, "/v1/session", authClient, false, (*Server).deleteSession},
}

// --- outer middleware: security headers, CORS, static UI ------------------------

// apiCSP is the policy of API responses (JSON and media): nothing may be
// loaded or framed from them.
const apiCSP = "default-src 'none'; frame-ancestors 'none'; base-uri 'none'; form-action 'none'"

// uiCSP is the policy of the static UI: same-origin scripts, styles, API
// calls and images only (blob:/data: images for local previews), no inline
// script, no framing, no plugins.
const uiCSP = "default-src 'self'; script-src 'self'; style-src 'self'; img-src 'self' blob: data:; " +
	"font-src 'self'; connect-src 'self'; object-src 'none'; base-uri 'none'; form-action 'self'; " +
	"frame-ancestors 'none'; manifest-src 'self'; worker-src 'self'"

var corsAllowHeaders = "Content-Type, X-CSRF-Token, Idempotency-Key, X-Request-Id, Last-Event-ID, If-None-Match, Authorization"
var corsExposeHeaders = "X-Request-Id, ETag, Retry-After, Location, Content-Disposition"

func (s *Server) outer(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Cross-Origin-Resource-Policy", "same-origin")
		if isDocsPath(r.URL.Path) {
			s.serveDocs(w, r)
			return
		}
		origin := r.Header.Get("Origin")
		allowed := origin != "" && slices.Contains(s.opts.CORSOrigins, origin)
		if len(s.opts.CORSOrigins) > 0 {
			h.Add("Vary", "Origin")
		}
		if allowed {
			h.Set("Access-Control-Allow-Origin", origin)
			h.Set("Access-Control-Allow-Credentials", "true")
			h.Set("Access-Control-Expose-Headers", corsExposeHeaders)
			// Media may be embedded cross-origin by an allowed UI origin.
			h.Set("Cross-Origin-Resource-Policy", "cross-origin")
		}
		if r.Method == http.MethodOptions && r.Header.Get("Access-Control-Request-Method") != "" {
			if !allowed {
				w.WriteHeader(http.StatusForbidden)
				return
			}
			h.Set("Access-Control-Allow-Methods", "GET, HEAD, POST, PATCH, DELETE")
			h.Set("Access-Control-Allow-Headers", corsAllowHeaders)
			h.Set("Access-Control-Max-Age", "600")
			w.WriteHeader(http.StatusNoContent)
			return
		}
        if s.ui != nil && isUIRequest(r) {
			s.serveUI(w, r)
			return
		}
		h.Set("Content-Security-Policy", apiCSP)
		next.ServeHTTP(w, r)
	})
}

// isUIRequest: GET/HEAD outside the API, health and metrics paths.
func isUIRequest(r *http.Request) bool {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		return false
	}
	p := r.URL.Path
	return !(p == "/v1" || strings.HasPrefix(p, "/v1/") || strings.HasPrefix(p, "/health/") || p == "/metrics")
}

// staticUI serves files of a built SPA from a directory (os.Root: no
// escape through .. or symlinks), with an index.html fallback for client
// routes. Dot files are never served and directories are never listed.
type staticUI struct {
	root *os.Root
}

// OpenUI opens dir for static UI hosting (cmd/api; nil when dir is empty).
func OpenUI(dir string) (*os.Root, error) {
	if dir == "" {
		return nil, nil
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	if _, err := root.Stat("index.html"); err != nil {
		root.Close()
		return nil, errors.New("api.ui.dir has no index.html")
	}
	return root, nil
}

func (s *Server) serveUI(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("Content-Security-Policy", uiCSP)
	clean := path.Clean("/" + r.URL.Path)
	name := strings.TrimPrefix(clean, "/")
	fallback := false
	if name == "" || strings.HasSuffix(r.URL.Path, "/") {
		name = "index.html"
	}
	for _, seg := range strings.Split(name, "/") {
		if strings.HasPrefix(seg, ".") {
			http.NotFound(w, r)
			return
		}
	}
	f, err := s.ui.root.Open(name)
	var st fs.FileInfo
	if err == nil {
		st, err = f.Stat()
		if err == nil && st.IsDir() {
			f.Close()
			err = fs.ErrNotExist
		}
	}
	if err != nil {
		// Client-side routes (no extension) get index.html; a missing asset
		// file is a real 404.
		if path.Ext(name) != "" {
			http.NotFound(w, r)
			return
		}
		fallback = true
		name = "index.html"
		if f, err = s.ui.root.Open(name); err != nil {
			http.NotFound(w, r)
			return
		}
		if st, err = f.Stat(); err != nil {
			f.Close()
			http.NotFound(w, r)
			return
		}
	}
	defer f.Close()
	ct := mime.TypeByExtension(path.Ext(name))
	if ct == "" {
		ct = "application/octet-stream"
	}
	h.Set("Content-Type", ct)
	if name == "index.html" || fallback {
		h.Set("Cache-Control", "no-cache")
	} else if strings.HasPrefix(name, "assets/") {
		// Hashed build assets.
		h.Set("Cache-Control", "public, max-age=31536000, immutable")
	} else {
		h.Set("Cache-Control", "no-cache")
	}
	http.ServeContent(w, r, "", st.ModTime(), f)
}

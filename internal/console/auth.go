package console

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

const (
	sessionCookie  = "twister_console"
	csrfHeader     = "X-CSRF-Token"
	minPasswordLen = 12
	sessionTTL     = 8 * time.Hour
	sessionIdle    = 2 * time.Hour
	loginWindow    = time.Minute
	loginMaxFails  = 5
	maxJSONBody    = 1 << 20
)

type session struct {
	csrf     string
	created  time.Time
	lastSeen time.Time
}

type loginBucket struct {
	fails int
	start time.Time
}

type auth struct {
	passwordHash [32]byte
	mu           sync.Mutex
	sessions     map[string]*session
	logins       map[string]*loginBucket
}

func newAuth(password string) *auth {
	return &auth{
		passwordHash: sha256.Sum256([]byte(password)),
		sessions:     make(map[string]*session),
		logins:       make(map[string]*loginBucket),
	}
}

func (a *auth) checkPassword(pw string) bool {
	sum := sha256.Sum256([]byte(pw))
	return subtle.ConstantTimeCompare(sum[:], a.passwordHash[:]) == 1
}

func randomToken() (string, error) {
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}

func (a *auth) createSession() (id, csrf string, err error) {
	id, err = randomToken()
	if err != nil {
		return "", "", err
	}
	csrf, err = randomToken()
	if err != nil {
		return "", "", err
	}
	now := time.Now()
	a.mu.Lock()
	a.sessions[id] = &session{csrf: csrf, created: now, lastSeen: now}
	a.mu.Unlock()
	return id, csrf, nil
}

func (a *auth) lookup(id string) *session {
	if id == "" {
		return nil
	}
	now := time.Now()
	a.mu.Lock()
	defer a.mu.Unlock()
	s, ok := a.sessions[id]
	if !ok {
		return nil
	}
	if now.Sub(s.created) > sessionTTL || now.Sub(s.lastSeen) > sessionIdle {
		delete(a.sessions, id)
		return nil
	}
	s.lastSeen = now
	cp := *s
	return &cp
}

func (a *auth) destroy(id string) {
	if id == "" {
		return
	}
	a.mu.Lock()
	delete(a.sessions, id)
	a.mu.Unlock()
}

func (a *auth) allowLogin(ip string) bool {
	now := time.Now()
	a.mu.Lock()
	defer a.mu.Unlock()
	b, ok := a.logins[ip]
	if !ok || now.Sub(b.start) > loginWindow {
		a.logins[ip] = &loginBucket{start: now}
		return true
	}
	return b.fails < loginMaxFails
}

func (a *auth) recordLoginFail(ip string) {
	now := time.Now()
	a.mu.Lock()
	defer a.mu.Unlock()
	b, ok := a.logins[ip]
	if !ok || now.Sub(b.start) > loginWindow {
		a.logins[ip] = &loginBucket{fails: 1, start: now}
		return
	}
	b.fails++
}

func (a *auth) clearLoginFails(ip string) {
	a.mu.Lock()
	delete(a.logins, ip)
	a.mu.Unlock()
}

func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

func sessionIDFromRequest(r *http.Request) string {
	c, err := r.Cookie(sessionCookie)
	if err != nil || c == nil {
		return ""
	}
	return strings.TrimSpace(c.Value)
}

func setSessionCookie(w http.ResponseWriter, r *http.Request, id string) {
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookie,
		Value:    id,
		Path:     "/console",
		HttpOnly: true,
		SameSite: http.SameSiteStrictMode,
		Secure:   r.TLS != nil,
		MaxAge:   int(sessionTTL.Seconds()),
	})
}

func clearSessionCookie(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookie,
		Value:    "",
		Path:     "/console",
		HttpOnly: true,
		SameSite: http.SameSiteStrictMode,
		Secure:   r.TLS != nil,
		MaxAge:   -1,
	})
}

func originAllowed(r *http.Request) bool {
	origin := strings.TrimSpace(r.Header.Get("Origin"))
	if origin == "" {
		return true
	}
	u, err := url.Parse(origin)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return false
	}
	originHost := canonicalHostPort(u.Host, u.Scheme)
	if originHost == "" {
		return false
	}
	for _, candidate := range requestHostCandidates(r) {
		if hostPortEqual(originHost, canonicalHostPort(candidate.host, candidate.scheme)) {
			return true
		}
		// TLS-terminating proxies often present Host without the public scheme.
		if hostPortEqual(originHost, canonicalHostPort(candidate.host, u.Scheme)) {
			return true
		}
	}
	return false
}

type hostCandidate struct {
	host   string
	scheme string
}

func requestHostCandidates(r *http.Request) []hostCandidate {
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	if proto := strings.ToLower(strings.TrimSpace(r.Header.Get("X-Forwarded-Proto"))); proto == "http" || proto == "https" {
		scheme = proto
	}
	out := []hostCandidate{{host: r.Host, scheme: scheme}}
	if fwd := strings.TrimSpace(r.Header.Get("X-Forwarded-Host")); fwd != "" {
		if i := strings.IndexByte(fwd, ','); i >= 0 {
			fwd = strings.TrimSpace(fwd[:i])
		}
		out = append(out, hostCandidate{host: fwd, scheme: scheme})
	}
	return out
}

func canonicalHostPort(hostport, scheme string) string {
	hostport = strings.ToLower(strings.TrimSpace(hostport))
	if hostport == "" {
		return ""
	}
	host, port, err := net.SplitHostPort(hostport)
	if err != nil {
		return hostport
	}
	if (scheme == "http" && port == "80") || (scheme == "https" && port == "443") {
		return host
	}
	return net.JoinHostPort(host, port)
}

func hostPortEqual(a, b string) bool {
	if a == "" || b == "" || len(a) != len(b) {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}

func csrfOK(r *http.Request, s *session) bool {
	if s == nil {
		return false
	}
	got := strings.TrimSpace(r.Header.Get(csrfHeader))
	if got == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(got), []byte(s.csrf)) == 1
}

func securityHeaders(w http.ResponseWriter) {
	h := w.Header()
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("X-Frame-Options", "DENY")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("Cache-Control", "no-store")
	h.Set("Content-Security-Policy", "default-src 'self'; script-src 'self'; style-src 'self'; img-src 'self'; connect-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'; object-src 'none'")
	h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
}

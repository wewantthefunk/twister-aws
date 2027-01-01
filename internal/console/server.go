package console

import (
	"embed"
	"encoding/json"
	"io"
	"io/fs"
	"net/http"
	"strings"

	"github.com/wewantthefunk/twister-aws/internal/awsserver"
	"github.com/wewantthefunk/twister-aws/internal/ec2"
	"github.com/wewantthefunk/twister-aws/internal/iam"
	"github.com/wewantthefunk/twister-aws/internal/lambda"
	"github.com/wewantthefunk/twister-aws/internal/paramstore"
	"github.com/wewantthefunk/twister-aws/internal/s3buckets"
	"github.com/wewantthefunk/twister-aws/internal/secretstore"
	"github.com/wewantthefunk/twister-aws/internal/sqs"
)

//go:embed static/*
var staticFS embed.FS

// Server is the authenticated web management console.
type Server struct {
	auth *auth

	Secrets        *secretstore.Store
	SecretsCSV     string
	Parameters     *paramstore.Store
	ParametersCSV  string
	IAM            *iam.Service
	S3             *s3buckets.Manager
	SQS            *sqs.Service
	Lambda         *lambda.Service
	EC2            *ec2.Service
	Refresh        *awsserver.Refresher
	AccessKeyCount func() int
}

// New returns a console server. password must be at least minPasswordLen characters.
func New(password string, s *Server) *Server {
	if s == nil {
		s = &Server{}
	}
	s.auth = newAuth(password)
	return s
}

// PasswordMeetsPolicy reports whether a configured console password is long enough.
func PasswordMeetsPolicy(password string) bool {
	return len(password) >= minPasswordLen
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	securityHeaders(w)
	if s == nil || s.auth == nil {
		http.Error(w, "console not configured", http.StatusServiceUnavailable)
		return
	}

	path := r.URL.Path
	if path == "/console" {
		http.Redirect(w, r, "/console/", http.StatusFound)
		return
	}

	if strings.HasPrefix(path, "/console/api/") {
		s.serveAPI(w, r)
		return
	}

	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	rel := strings.TrimPrefix(path, "/console/")
	if rel == "" || rel == "/" {
		rel = "index.html"
	}
	if strings.Contains(rel, "..") {
		http.NotFound(w, r)
		return
	}
	sub, err := fs.Sub(staticFS, "static")
	if err != nil {
		http.Error(w, "console assets missing", http.StatusInternalServerError)
		return
	}
	f, err := sub.Open(rel)
	if err != nil {
		// SPA fallback for unknown paths under /console/
		rel = "index.html"
	} else {
		_ = f.Close()
	}
	http.ServeFileFS(w, r, sub, rel)
}

func (s *Server) serveAPI(w http.ResponseWriter, r *http.Request) {
	switch {
	case r.URL.Path == "/console/api/login" && r.Method == http.MethodPost:
		s.handleLogin(w, r)
		return
	case r.URL.Path == "/console/api/logout" && r.Method == http.MethodPost:
		s.handleLogout(w, r)
		return
	}

	sess := s.auth.lookup(sessionIDFromRequest(r))
	if sess == nil {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"ok": false, "error": "authentication required"})
		return
	}

	if r.URL.Path == "/console/api/session" && r.Method == http.MethodGet {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "csrf": sess.csrf})
		return
	}

	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		if !originAllowed(r) || !csrfOK(r, sess) {
			writeJSON(w, http.StatusForbidden, map[string]any{"ok": false, "error": "csrf check failed"})
			return
		}
	}

	s.routeAPI(w, r)
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	if !originAllowed(r) {
		writeJSON(w, http.StatusForbidden, map[string]any{"ok": false, "error": "origin check failed"})
		return
	}
	ip := clientIP(r)
	if !s.auth.allowLogin(ip) {
		writeJSON(w, http.StatusTooManyRequests, map[string]any{"ok": false, "error": "too many login attempts"})
		return
	}
	var in struct {
		Password string `json:"password"`
	}
	if err := decodeJSON(w, r, &in); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "invalid request"})
		return
	}
	if !s.auth.checkPassword(in.Password) {
		s.auth.recordLoginFail(ip)
		writeJSON(w, http.StatusUnauthorized, map[string]any{"ok": false, "error": "invalid password"})
		return
	}
	s.auth.clearLoginFails(ip)
	id, csrf, err := s.auth.createSession()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": "session error"})
		return
	}
	setSessionCookie(w, r, id)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "csrf": csrf})
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	id := sessionIDFromRequest(r)
	sess := s.auth.lookup(id)
	if sess != nil && (!originAllowed(r) || !csrfOK(r, sess)) {
		writeJSON(w, http.StatusForbidden, map[string]any{"ok": false, "error": "csrf check failed"})
		return
	}
	s.auth.destroy(id)
	clearSessionCookie(w, r)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func decodeJSON(w http.ResponseWriter, r *http.Request, dst any) error {
	r.Body = http.MaxBytesReader(w, r.Body, maxJSONBody)
	defer r.Body.Close()
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return err
	}
	if err := dec.Decode(&struct{}{}); err != io.EOF {
		return err
	}
	return nil
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(true)
	_ = enc.Encode(v)
}

func regionOrDefault(region string) string {
	return secretstore.NormalizeRegion(region)
}

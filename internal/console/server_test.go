package console

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wewantthefunk/twister-aws/internal/secretstore"
)

func testServer(t *testing.T) *Server {
	t.Helper()
	dir := t.TempDir()
	store := secretstore.NewStore()
	store.Put(&secretstore.SecretRecord{Name: "db", Region: "us-east-1", SecretString: "s3cr3t-value"})
	csv := filepath.Join(dir, "secrets.csv")
	return New("correct-horse-battery", &Server{
		Secrets:    store,
		SecretsCSV: csv,
	})
}

func TestConsoleRequiresAuth(t *testing.T) {
	s := testServer(t)
	rr := httptest.NewRecorder()
	s.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/console/api/overview", nil))
	if rr.Code != http.StatusUnauthorized {
		t.Fatalf("code %d body %s", rr.Code, rr.Body.String())
	}
	if rr.Header().Get("X-Frame-Options") != "DENY" {
		t.Fatalf("missing security headers: %v", rr.Header())
	}
}

func TestConsoleLoginAndCSRF(t *testing.T) {
	s := testServer(t)

	bad := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/console/api/login", strings.NewReader(`{"password":"wrong-password"}`))
	req.Header.Set("Content-Type", "application/json")
	s.ServeHTTP(bad, req)
	if bad.Code != http.StatusUnauthorized {
		t.Fatalf("bad login code %d", bad.Code)
	}

	login := httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/console/api/login", strings.NewReader(`{"password":"correct-horse-battery"}`))
	req.Header.Set("Content-Type", "application/json")
	s.ServeHTTP(login, req)
	if login.Code != http.StatusOK {
		t.Fatalf("login code %d %s", login.Code, login.Body.String())
	}
	var loginBody map[string]any
	if err := json.Unmarshal(login.Body.Bytes(), &loginBody); err != nil {
		t.Fatal(err)
	}
	csrf, _ := loginBody["csrf"].(string)
	if csrf == "" {
		t.Fatal("missing csrf")
	}
	cookie := login.Result().Cookies()
	if len(cookie) == 0 || !cookie[0].HttpOnly || cookie[0].SameSite != http.SameSiteStrictMode {
		t.Fatalf("cookie %#v", cookie)
	}

	list := httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/console/api/secrets", nil)
	req.AddCookie(cookie[0])
	s.ServeHTTP(list, req)
	if list.Code != http.StatusOK {
		t.Fatalf("list code %d %s", list.Code, list.Body.String())
	}
	if strings.Contains(list.Body.String(), "s3cr3t-value") {
		t.Fatal("secret value leaked in list response")
	}

	noCSRF := httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/console/api/secrets/reveal", strings.NewReader(`{"name":"db","region":"us-east-1"}`))
	req.Header.Set("Content-Type", "application/json")
	req.AddCookie(cookie[0])
	s.ServeHTTP(noCSRF, req)
	if noCSRF.Code != http.StatusForbidden {
		t.Fatalf("want csrf failure, got %d %s", noCSRF.Code, noCSRF.Body.String())
	}

	reveal := httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/console/api/secrets/reveal", strings.NewReader(`{"name":"db","region":"us-east-1"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-CSRF-Token", csrf)
	req.AddCookie(cookie[0])
	s.ServeHTTP(reveal, req)
	if reveal.Code != http.StatusOK {
		t.Fatalf("reveal code %d %s", reveal.Code, reveal.Body.String())
	}
	if !strings.Contains(reveal.Body.String(), "s3cr3t-value") {
		t.Fatalf("reveal body %s", reveal.Body.String())
	}
}

func TestConsoleCreateSecretRequiresCSRF(t *testing.T) {
	s := testServer(t)
	login := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/console/api/login", strings.NewReader(`{"password":"correct-horse-battery"}`))
	req.Header.Set("Content-Type", "application/json")
	s.ServeHTTP(login, req)
	cookie := login.Result().Cookies()[0]
	var loginBody map[string]any
	_ = json.Unmarshal(login.Body.Bytes(), &loginBody)
	csrf := loginBody["csrf"].(string)

	body := `{"name":"new","region":"us-east-1","secretString":"abc"}`
	create := httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/console/api/secrets", bytes.NewReader([]byte(body)))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-CSRF-Token", csrf)
	req.AddCookie(cookie)
	s.ServeHTTP(create, req)
	if create.Code != http.StatusOK {
		t.Fatalf("create %d %s", create.Code, create.Body.String())
	}
	if s.Secrets.LookupInRegion("new", "us-east-1") == nil {
		t.Fatal("secret not stored")
	}
}

func TestConsoleLoginAcceptsBrowserOrigin(t *testing.T) {
	s := testServer(t)
	cases := []struct {
		name   string
		origin string
		host   string
		fwdH   string
		fwdP   string
		want   int
	}{
		{name: "matching http origin", origin: "http://twister.example:8080", host: "twister.example:8080", want: http.StatusUnauthorized},
		{name: "https origin behind proxy", origin: "https://twister.example", host: "twister.example", fwdP: "https", want: http.StatusUnauthorized},
		{name: "https origin without forwarded proto", origin: "https://twister.example", host: "twister.example", want: http.StatusUnauthorized},
		{name: "forwarded host", origin: "https://twister.example", host: "127.0.0.1:8080", fwdH: "twister.example", fwdP: "https", want: http.StatusUnauthorized},
		{name: "cross site origin", origin: "https://evil.example", host: "twister.example:8080", want: http.StatusForbidden},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rr := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodPost, "/console/api/login", strings.NewReader(`{"password":"wrong-password"}`))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Origin", tc.origin)
			req.Host = tc.host
			if tc.fwdH != "" {
				req.Header.Set("X-Forwarded-Host", tc.fwdH)
			}
			if tc.fwdP != "" {
				req.Header.Set("X-Forwarded-Proto", tc.fwdP)
			}
			s.ServeHTTP(rr, req)
			if rr.Code != tc.want {
				t.Fatalf("code %d body %s", rr.Code, rr.Body.String())
			}
			if tc.want == http.StatusForbidden && !strings.Contains(rr.Body.String(), "origin check failed") {
				t.Fatalf("body %s", rr.Body.String())
			}
		})
	}
}

func TestPasswordMeetsPolicy(t *testing.T) {
	if PasswordMeetsPolicy("short") {
		t.Fatal("short password accepted")
	}
	if !PasswordMeetsPolicy("123456789012") {
		t.Fatal("12 char password rejected")
	}
}

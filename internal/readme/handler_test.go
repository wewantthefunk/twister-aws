package readme

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestPlain_get(t *testing.T) {
	md := []byte("# Twister\n")
	rr := httptest.NewRecorder()
	Plain(md)(rr, httptest.NewRequest(http.MethodGet, "/readme", nil))
	if rr.Code != http.StatusOK {
		t.Fatalf("code %d", rr.Code)
	}
	if ct := rr.Header().Get("Content-Type"); ct != "text/plain; charset=utf-8" {
		t.Fatalf("content-type %q", ct)
	}
	if body := rr.Body.String(); body != "# Twister\n" {
		t.Fatalf("body %q", body)
	}
}

func TestPlain_head(t *testing.T) {
	rr := httptest.NewRecorder()
	Plain([]byte("# Twister\n"))(rr, httptest.NewRequest(http.MethodHead, "/readme", nil))
	if rr.Code != http.StatusOK {
		t.Fatalf("code %d", rr.Code)
	}
	if rr.Body.Len() != 0 {
		t.Fatalf("head should not write body, got %q", rr.Body.String())
	}
}

func TestHTML_get(t *testing.T) {
	rr := httptest.NewRecorder()
	HTML([]byte("# Twister\n\nHello.\n"))(rr, httptest.NewRequest(http.MethodGet, "/readme.html", nil))
	if rr.Code != http.StatusOK {
		t.Fatalf("code %d", rr.Code)
	}
	if ct := rr.Header().Get("Content-Type"); ct != "text/html; charset=utf-8" {
		t.Fatalf("content-type %q", ct)
	}
	body := rr.Body.String()
	if !strings.Contains(body, "<!DOCTYPE html>") {
		t.Fatalf("missing doctype: %s", body)
	}
	if !strings.Contains(body, `<h1 id="twister">Twister</h1>`) {
		t.Fatalf("missing heading: %s", body)
	}
	if !strings.Contains(body, "<p>Hello.</p>") {
		t.Fatalf("missing paragraph: %s", body)
	}
}

func TestHTML_post(t *testing.T) {
	rr := httptest.NewRecorder()
	HTML([]byte("# Twister\n"))(rr, httptest.NewRequest(http.MethodPost, "/readme.html", nil))
	if rr.Code != http.StatusMethodNotAllowed {
		t.Fatalf("code %d", rr.Code)
	}
}

func TestPlain_empty(t *testing.T) {
	rr := httptest.NewRecorder()
	Plain(nil)(rr, httptest.NewRequest(http.MethodGet, "/readme", nil))
	if rr.Code != http.StatusInternalServerError {
		t.Fatalf("code %d", rr.Code)
	}
}

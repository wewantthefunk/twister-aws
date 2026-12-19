package sts

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestHandle_GetCallerIdentity(t *testing.T) {
	svc := New()
	body := []byte("Action=GetCallerIdentity&Version=2011-06-15")
	req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(string(body)))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded; charset=utf-8")
	req.Header.Set("Authorization", "AWS4-HMAC-SHA256 Credential=AKIDTEST/20200102/us-east-1/sts/aws4_request, SignedHeaders=host, Signature=00")
	w := httptest.NewRecorder()
	svc.Handle(w, req, body, "rid-sts")
	if w.Code != http.StatusOK {
		t.Fatalf("status %d: %s", w.Code, w.Body.String())
	}
	got := w.Body.String()
	for _, want := range []string{
		"GetCallerIdentityResponse",
		"<Account>000000000000</Account>",
		"<UserId>AKIDTEST</UserId>",
		"arn:aws:iam::000000000000:user/default",
		"<RequestId>rid-sts</RequestId>",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q in %s", want, got)
		}
	}
}

func TestHandle_unsupportedAction(t *testing.T) {
	svc := New()
	body := []byte("Action=AssumeRole&Version=2011-06-15")
	req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(string(body)))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w := httptest.NewRecorder()
	svc.Handle(w, req, body, "rid")
	if w.Code != http.StatusBadRequest {
		t.Fatalf("status %d", w.Code)
	}
	if !strings.Contains(w.Body.String(), "InvalidAction") {
		t.Fatalf("body %s", w.Body.String())
	}
}

func TestHandle_wrongContentType(t *testing.T) {
	svc := New()
	req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader("{}"))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	svc.Handle(w, req, []byte("{}"), "rid")
	if w.Code != http.StatusBadRequest {
		t.Fatalf("status %d", w.Code)
	}
}

func TestAccessKeyFromRequest(t *testing.T) {
	req := httptest.NewRequest(http.MethodPost, "/", nil)
	req.Header.Set("Authorization", "AWS4-HMAC-SHA256 Credential=test/20200102/us-east-1/sts/aws4_request, SignedHeaders=host, Signature=ab")
	if got := accessKeyFromRequest(req); got != "test" {
		t.Fatalf("got %q", got)
	}
}

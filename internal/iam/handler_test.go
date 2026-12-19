package iam

import (
	"encoding/xml"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/christian/twister/internal/credentials"
)

func TestIsBootstrapCreateAccessKey(t *testing.T) {
	form := "application/x-www-form-urlencoded; charset=utf-8"
	t.Run("ok", func(t *testing.T) {
		r := httptest.NewRequest(http.MethodPost, "/", strings.NewReader("Action=CreateAccessKey&Version=2010-05-08"))
		r.Header.Set("Content-Type", form)
		body := []byte("Action=CreateAccessKey&Version=2010-05-08")
		if !IsBootstrapCreateAccessKey(r, body) {
			t.Fatal("expected true")
		}
	})
	t.Run("wrong action", func(t *testing.T) {
		r := httptest.NewRequest(http.MethodPost, "/", nil)
		r.Header.Set("Content-Type", form)
		if IsBootstrapCreateAccessKey(r, []byte("Action=ListUsers")) {
			t.Fatal("expected false")
		}
	})
	t.Run("not form CT", func(t *testing.T) {
		r := httptest.NewRequest(http.MethodPost, "/", nil)
		r.Header.Set("Content-Type", "application/json")
		if IsBootstrapCreateAccessKey(r, []byte("Action=CreateAccessKey")) {
			t.Fatal("expected false")
		}
	})
	t.Run("nil request", func(t *testing.T) {
		if IsBootstrapCreateAccessKey(nil, []byte("Action=CreateAccessKey")) {
			t.Fatal("expected false")
		}
	})
}

func TestHandle_notConfigured(t *testing.T) {
	rr := httptest.NewRecorder()
	var svc *Service
	svc.Handle(rr, httptest.NewRequest(http.MethodPost, "/", nil), []byte("Action=CreateAccessKey"), "rid")
	if rr.Code != http.StatusInternalServerError {
		t.Fatalf("code %d", rr.Code)
	}
}

func TestHandle_wrongContentType(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "c.csv")
	prov, err := credentials.FromFile(p)
	if err != nil {
		t.Fatal(err)
	}
	svc := New(prov)
	rr := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodPost, "/", strings.NewReader("Action=CreateAccessKey"))
	r.Header.Set("Content-Type", "application/json")
	svc.Handle(rr, r, []byte("Action=CreateAccessKey"), "rid-1")
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("code %d", rr.Code)
	}
}

func TestHandle_CreateAccessKey_persists(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "creds.csv")
	prov, err := credentials.FromFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if !prov.IsEmpty() {
		t.Fatal("expected empty bootstrap")
	}
	svc := New(prov)
	body := []byte("Action=CreateAccessKey&Version=2010-05-08")
	rr := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(string(body)))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded; charset=utf-8")
	svc.Handle(rr, r, body, "test-req-id")

	if rr.Code != http.StatusOK {
		t.Fatalf("code %d body %s", rr.Code, rr.Body.String())
	}
	if !strings.HasPrefix(rr.Header().Get("Content-Type"), "text/xml") {
		t.Fatalf("content-type: %q", rr.Header().Get("Content-Type"))
	}
	if prov.AccessKeyCount() != 1 {
		t.Fatalf("keys %d", prov.AccessKeyCount())
	}
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), "access_key_id") {
		t.Fatalf("csv: %s", b)
	}

	// response XML contains the new access key id
	var out struct {
		Inner struct {
			AK struct {
				ID string `xml:"AccessKeyId"`
			} `xml:"AccessKey"`
		} `xml:"CreateAccessKeyResult"`
	}
	if err := xml.Unmarshal(rr.Body.Bytes(), &out); err != nil {
		t.Fatalf("xml: %v", err)
	}
	if out.Inner.AK.ID == "" {
		t.Fatal("empty AccessKeyId in response")
	}
	if !strings.HasPrefix(out.Inner.AK.ID, "AKIA") {
		t.Fatalf("AccessKeyId %q", out.Inner.AK.ID)
	}
}

func TestHandle_UnsupportedAction(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "c.csv")
	prov, err := credentials.FromFile(p)
	if err != nil {
		t.Fatal(err)
	}
	svc := New(prov)
	body := []byte("Action=ListUsers&Version=2010-05-08")
	rr := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(string(body)))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	svc.Handle(rr, r, body, "rid")
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("code %d", rr.Code)
	}
}

func TestNewKeyPair_format(t *testing.T) {
	ak, sk, err := newKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	if len(ak) != 20 || !strings.HasPrefix(ak, "AKIA") {
		t.Fatalf("access key: %q", ak)
	}
	if len(sk) != 40 {
		t.Fatalf("secret len %d", len(sk))
	}
}

func TestNewKeyPair_distinct(t *testing.T) {
	a, _, _ := newKeyPair()
	b, _, _ := newKeyPair()
	if a == b {
		t.Fatal("expected different access keys (collision astronomically rare)")
	}
}

func iamCall(t *testing.T, svc *Service, body string) *httptest.ResponseRecorder {
	t.Helper()
	rr := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded; charset=utf-8")
	svc.Handle(rr, r, []byte(body), "rid")
	return rr
}

func TestHandle_IAMUserAndAccessKeyLifecycle(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "credentials.csv")
	if err := os.WriteFile(p, []byte("access_key_id,secret_access_key\ntest,testsecret\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	prov, err := credentials.FromFile(p)
	if err != nil {
		t.Fatal(err)
	}
	svc := New(prov)

	rr := iamCall(t, svc, "Action=CreateUser&Version=2010-05-08&UserName=tf-user&Path=/&Tags.member.1.Key=owner&Tags.member.1.Value=tf")
	if rr.Code != http.StatusOK || !strings.Contains(rr.Body.String(), "<UserName>tf-user</UserName>") {
		t.Fatalf("create user: %d %s", rr.Code, rr.Body.String())
	}

	rr = iamCall(t, svc, "Action=GetUser&Version=2010-05-08&UserName=tf-user")
	if rr.Code != http.StatusOK || !strings.Contains(rr.Body.String(), "arn:aws:iam::000000000000:user/tf-user") {
		t.Fatalf("get user: %d %s", rr.Code, rr.Body.String())
	}
	if !strings.Contains(rr.Body.String(), "<Key>owner</Key>") {
		t.Fatalf("get user tags: %s", rr.Body.String())
	}

	rr = iamCall(t, svc, "Action=ListUserTags&Version=2010-05-08&UserName=tf-user")
	if rr.Code != http.StatusOK || !strings.Contains(rr.Body.String(), "<Key>owner</Key>") {
		t.Fatalf("list tags: %d %s", rr.Code, rr.Body.String())
	}

	rr = iamCall(t, svc, "Action=CreateAccessKey&Version=2010-05-08&UserName=tf-user")
	if rr.Code != http.StatusOK {
		t.Fatalf("create key: %d %s", rr.Code, rr.Body.String())
	}
	var created struct {
		Inner struct {
			AK struct {
				ID     string `xml:"AccessKeyId"`
				Secret string `xml:"SecretAccessKey"`
			} `xml:"AccessKey"`
		} `xml:"CreateAccessKeyResult"`
	}
	if err := xml.Unmarshal(rr.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	if created.Inner.AK.ID == "" || created.Inner.AK.Secret == "" {
		t.Fatal("missing key material")
	}

	rr = iamCall(t, svc, "Action=ListAccessKeys&Version=2010-05-08&UserName=tf-user")
	if rr.Code != http.StatusOK || !strings.Contains(rr.Body.String(), created.Inner.AK.ID) {
		t.Fatalf("list keys: %d %s", rr.Code, rr.Body.String())
	}

	rr = iamCall(t, svc, "Action=UpdateAccessKey&Version=2010-05-08&UserName=tf-user&AccessKeyId="+created.Inner.AK.ID+"&Status=Inactive")
	if rr.Code != http.StatusOK {
		t.Fatalf("update key: %d %s", rr.Code, rr.Body.String())
	}

	rr = iamCall(t, svc, "Action=ListGroupsForUser&Version=2010-05-08&UserName=tf-user")
	if rr.Code != http.StatusOK || !strings.Contains(rr.Body.String(), "<IsTruncated>false</IsTruncated>") {
		t.Fatalf("groups: %d %s", rr.Code, rr.Body.String())
	}

	rr = iamCall(t, svc, "Action=DeleteUser&Version=2010-05-08&UserName=tf-user")
	if rr.Code != http.StatusConflict {
		t.Fatalf("delete user with key: %d %s", rr.Code, rr.Body.String())
	}

	rr = iamCall(t, svc, "Action=DeleteAccessKey&Version=2010-05-08&UserName=tf-user&AccessKeyId="+created.Inner.AK.ID)
	if rr.Code != http.StatusOK {
		t.Fatalf("delete key: %d %s", rr.Code, rr.Body.String())
	}
	if _, ok := prov.Allowlist()[created.Inner.AK.ID]; ok {
		t.Fatal("deleted key still allowlisted")
	}

	rr = iamCall(t, svc, "Action=DeleteUser&Version=2010-05-08&UserName=tf-user")
	if rr.Code != http.StatusOK {
		t.Fatalf("delete user: %d %s", rr.Code, rr.Body.String())
	}
	rr = iamCall(t, svc, "Action=GetUser&Version=2010-05-08&UserName=tf-user")
	if rr.Code != http.StatusNotFound || !strings.Contains(rr.Body.String(), "NoSuchEntity") {
		t.Fatalf("missing user: %d %s", rr.Code, rr.Body.String())
	}
}

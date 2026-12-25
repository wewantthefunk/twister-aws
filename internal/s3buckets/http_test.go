package s3buckets

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func s3Do(t *testing.T, m *Manager, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	rr := httptest.NewRecorder()
	var put []byte
	if method == http.MethodPut || method == http.MethodPost {
		put = []byte(body)
	}
	if IsS3ControlPath(req.URL.Path) {
		m.HandleS3Control(rr, req, testReg, put)
		return rr
	}
	m.HandleS3REST(rr, req, testReg, put)
	return rr
}

func TestHeadBucketAndLocation(t *testing.T) {
	m := NewManager(t.TempDir())
	rr := s3Do(t, m, http.MethodHead, "/tf-demo-buck", "")
	if rr.Code != http.StatusNotFound {
		t.Fatalf("missing head: %d", rr.Code)
	}
	if got := rr.Header().Get("x-amz-bucket-region"); got != testReg {
		t.Fatalf("region header %q", got)
	}

	rr = s3Do(t, m, http.MethodPut, "/tf-demo-buck?x-id=CreateBucket", "")
	if rr.Code != http.StatusOK {
		t.Fatalf("create: %d %s", rr.Code, rr.Body.String())
	}

	rr = s3Do(t, m, http.MethodHead, "/tf-demo-buck?x-id=HeadBucket", "")
	if rr.Code != http.StatusOK {
		t.Fatalf("head: %d %s", rr.Code, rr.Body.String())
	}
	if got := rr.Header().Get("x-amz-bucket-region"); got != testReg {
		t.Fatalf("head region %q", got)
	}

	rr = s3Do(t, m, http.MethodGet, "/tf-demo-buck?location", "")
	if rr.Code != http.StatusOK {
		t.Fatalf("location: %d %s", rr.Code, rr.Body.String())
	}
	if !strings.Contains(rr.Body.String(), "LocationConstraint") {
		t.Fatalf("location body %s", rr.Body.String())
	}
}

func TestBucketTaggingAndACL(t *testing.T) {
	m := NewManager(t.TempDir())
	createBody := `<CreateBucketConfiguration xmlns="http://s3.amazonaws.com/doc/2006-03-01/"><Tags><Tag><Key>owner</Key><Value>tf</Value></Tag></Tags></CreateBucketConfiguration>`
	rr := s3Do(t, m, http.MethodPut, "/tf-tag-buck", createBody)
	if rr.Code != http.StatusOK {
		t.Fatalf("create: %d %s", rr.Code, rr.Body.String())
	}

	rr = s3Do(t, m, http.MethodGet, "/tf-tag-buck?tagging", "")
	if rr.Code != http.StatusOK || !strings.Contains(rr.Body.String(), "<Key>owner</Key>") {
		t.Fatalf("get tagging: %d %s", rr.Code, rr.Body.String())
	}

	putTags := `<Tagging><TagSet><Tag><Key>env</Key><Value>dev</Value></Tag></TagSet></Tagging>`
	rr = s3Do(t, m, http.MethodPut, "/tf-tag-buck?tagging", putTags)
	if rr.Code != http.StatusOK {
		t.Fatalf("put tagging: %d %s", rr.Code, rr.Body.String())
	}

	rr = s3Do(t, m, http.MethodGet, "/tf-tag-buck?acl", "")
	if rr.Code != http.StatusOK || !strings.Contains(rr.Body.String(), "FULL_CONTROL") {
		t.Fatalf("acl: %d %s", rr.Code, rr.Body.String())
	}

	rr = s3Do(t, m, http.MethodDelete, "/tf-tag-buck?tagging", "")
	if rr.Code != http.StatusNoContent {
		t.Fatalf("delete tagging: %d %s", rr.Code, rr.Body.String())
	}
	if err := m.BucketExists(testReg, "tf-tag-buck"); err != nil {
		t.Fatalf("bucket should remain after deleting tags: %v", err)
	}

	rr = s3Do(t, m, http.MethodGet, "/tf-tag-buck?policy", "")
	if rr.Code != http.StatusNotFound || !strings.Contains(rr.Body.String(), "NoSuchBucketPolicy") {
		t.Fatalf("policy: %d %s", rr.Code, rr.Body.String())
	}
}

func TestS3ControlTagging(t *testing.T) {
	m := NewManager(t.TempDir())
	if err := m.CreateBucket(testReg, "tf-ctl-buck"); err != nil {
		t.Fatal(err)
	}
	arnPath := "/v20180820/tags/arn:aws:s3:::tf-ctl-buck"
	rr := s3Do(t, m, http.MethodGet, arnPath, "")
	if rr.Code != http.StatusOK {
		t.Fatalf("list empty: %d %s", rr.Code, rr.Body.String())
	}

	body := `<TagResourceRequest><Tags><Tag><Key>owner</Key><Value>tf</Value></Tag></Tags></TagResourceRequest>`
	rr = s3Do(t, m, http.MethodPost, arnPath, body)
	if rr.Code != http.StatusNoContent {
		t.Fatalf("tag: %d %s", rr.Code, rr.Body.String())
	}

	rr = s3Do(t, m, http.MethodGet, arnPath, "")
	if rr.Code != http.StatusOK || !strings.Contains(rr.Body.String(), "<Key>owner</Key>") {
		t.Fatalf("list: %d %s", rr.Code, rr.Body.String())
	}

	rr = s3Do(t, m, http.MethodDelete, arnPath+"?tagKeys=owner", "")
	if rr.Code != http.StatusNoContent {
		t.Fatalf("untag: %d %s", rr.Code, rr.Body.String())
	}
	rr = s3Do(t, m, http.MethodGet, "/tf-ctl-buck?tagging", "")
	if rr.Code != http.StatusOK || strings.Contains(rr.Body.String(), "<Key>owner</Key>") {
		t.Fatalf("tagging after untag: %d %s", rr.Code, rr.Body.String())
	}
}

func TestListBucketsAndObjects(t *testing.T) {
	m := NewManager(t.TempDir())
	rr := s3Do(t, m, http.MethodGet, "/", "")
	if rr.Code != http.StatusOK || !strings.Contains(rr.Body.String(), "ListAllMyBucketsResult") {
		t.Fatalf("empty list buckets: %d %s", rr.Code, rr.Body.String())
	}

	if err := m.CreateBucket(testReg, "ls-buck"); err != nil {
		t.Fatal(err)
	}
	if err := m.PutObject(testReg, "ls-buck", "hello.txt", []byte("hello\n")); err != nil {
		t.Fatal(err)
	}
	if err := m.PutObject(testReg, "ls-buck", "dir/nested.txt", []byte("nested\n")); err != nil {
		t.Fatal(err)
	}
	if err := m.PutObject(testReg, "ls-buck", "file(1).txt", []byte("p\n")); err != nil {
		t.Fatal(err)
	}

	rr = s3Do(t, m, http.MethodGet, "/", "")
	if rr.Code != http.StatusOK || !strings.Contains(rr.Body.String(), "<Name>ls-buck</Name>") {
		t.Fatalf("list buckets: %d %s", rr.Code, rr.Body.String())
	}

	rr = s3Do(t, m, http.MethodGet, "/ls-buck?list-type=2&prefix=&delimiter=%2F&encoding-type=url", "")
	body := rr.Body.String()
	if rr.Code != http.StatusOK {
		t.Fatalf("list v2: %d %s", rr.Code, body)
	}
	for _, want := range []string{
		"<ListBucketResult",
		"<Key>hello.txt</Key>",
		"<Key>file%281%29.txt</Key>",
		"<Prefix>dir%2F</Prefix>",
		"<EncodingType>url</EncodingType>",
		"<Delimiter>%2F</Delimiter>",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("list v2 missing %q in %s", want, body)
		}
	}
	if strings.Contains(body, "<Key>dir/nested.txt</Key>") || strings.Contains(body, "<Key>dir%2Fnested.txt</Key>") {
		t.Fatalf("delimiter should roll up nested key: %s", body)
	}

	rr = s3Do(t, m, http.MethodGet, "/ls-buck", "")
	body = rr.Body.String()
	if rr.Code != http.StatusOK || !strings.Contains(body, "<Key>dir/nested.txt</Key>") {
		t.Fatalf("list v1: %d %s", rr.Code, body)
	}

	rr = s3Do(t, m, http.MethodGet, "/ls-buck?prefix=dir/", "")
	body = rr.Body.String()
	if rr.Code != http.StatusOK || !strings.Contains(body, "<Key>dir/nested.txt</Key>") || strings.Contains(body, "<Key>hello.txt</Key>") {
		t.Fatalf("list prefix: %d %s", rr.Code, body)
	}

	rr = s3Do(t, m, http.MethodGet, "/missing-buck?list-type=2", "")
	if rr.Code != http.StatusNotFound || !strings.Contains(rr.Body.String(), "NoSuchBucket") {
		t.Fatalf("missing bucket list: %d %s", rr.Code, rr.Body.String())
	}
}

func TestBucketSubresourceMissing(t *testing.T) {
	m := NewManager(t.TempDir())
	rr := s3Do(t, m, http.MethodGet, "/no-such-buck?acl", "")
	if rr.Code != http.StatusNotFound {
		b, _ := io.ReadAll(rr.Body)
		t.Fatalf("missing acl: %d %s", rr.Code, b)
	}
}

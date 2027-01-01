package awsserver

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/wewantthefunk/twister-aws/internal/credentials"
	"github.com/wewantthefunk/twister-aws/internal/s3buckets"
)

type stubLambdaREST struct{}

func (stubLambdaREST) HandleREST(http.ResponseWriter, *http.Request, string, []byte) {}

func TestPrimaryHandlerLambdaRESTNotFoundWithoutAuth(t *testing.T) {
	h := &PrimaryHandler{
		Provider: credentials.NewProvider(map[string]string{"ak": "sk"}),
		S3:       s3buckets.NewManager(t.TempDir()),
		API:      http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}),
		Lambda:   stubLambdaREST{},
	}
	req := httptest.NewRequest(http.MethodPost, "/2015-03-31/functions", strings.NewReader(`{}`))
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	if rr.Code == http.StatusNotFound {
		t.Fatalf("lambda REST POST was not routed: %d %s", rr.Code, rr.Body.String())
	}
	if rr.Code != http.StatusForbidden {
		t.Fatalf("want 403 without SigV4, got %d %s", rr.Code, rr.Body.String())
	}
	if strings.Contains(rr.Body.String(), "<Error>") {
		t.Fatalf("lambda path was handled as S3: %s", rr.Body.String())
	}
}

func TestIsS3RESTPath(t *testing.T) {
	if isS3RESTPath("/health") || isS3RESTPath("/refresh") || isS3RESTPath("/readme") || isS3RESTPath("/readme.html") || isS3RESTPath("/console") || isS3RESTPath("/console/api/secrets") {
		t.Fatal("admin paths not s3")
	}
	if !isS3RESTPath("/my-bucket") {
		t.Fatal("bucket path")
	}
	if !isS3RESTPath("/first-bucket/go.mod") {
		t.Fatal("object path")
	}
	if isS3RESTPath("/") {
		t.Fatal("root")
	}
	if isS3RESTPath("") {
		t.Fatal("empty")
	}
}

func TestPrimaryHandlerListBucketsRequiresAuth(t *testing.T) {
	h := &PrimaryHandler{
		Provider: credentials.NewProvider(map[string]string{"ak": "sk"}),
		S3:       s3buckets.NewManager(t.TempDir()),
		API:      http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}),
	}
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	if rr.Code != http.StatusForbidden {
		t.Fatalf("GET / without SigV4: want 403, got %d %s", rr.Code, rr.Body.String())
	}
	if !strings.Contains(rr.Body.String(), "AccessDenied") {
		t.Fatalf("GET / should be S3 ListBuckets, got %s", rr.Body.String())
	}
}

func TestPrimaryHandlerMaxS3PutBodyBytes(t *testing.T) {
	var nilHandler *PrimaryHandler
	if got := nilHandler.maxS3PutBodyBytes(); got != defaultMaxS3PutBodyBytes {
		t.Fatalf("nil handler: got %d want %d", got, defaultMaxS3PutBodyBytes)
	}

	h := &PrimaryHandler{}
	if got := h.maxS3PutBodyBytes(); got != defaultMaxS3PutBodyBytes {
		t.Fatalf("zero override: got %d want %d", got, defaultMaxS3PutBodyBytes)
	}

	h.MaxS3PutBodyBytes = 2 << 20
	if got := h.maxS3PutBodyBytes(); got != 2<<20 {
		t.Fatalf("custom override: got %d want %d", got, 2<<20)
	}
}

package lambda

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/wewantthefunk/twister-aws/internal/awsserver"
)

func TestJSONCreateGetDeleteFunction(t *testing.T) {
	s := NewService(t.TempDir())
	body := `{"FunctionName":"json-fn","Role":"arn:aws:iam::000000000000:role/twister","PackageType":"Image","Code":{"ImageUri":"img:1"},"Tags":{"a":"b"}}`
	req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
	req = req.WithContext(awsserver.WithSigningRegion(req.Context(), "us-east-1"))
	rr := httptest.NewRecorder()
	s.Handle(rr, req, "CreateFunction", []byte(body))
	if rr.Code != http.StatusOK {
		t.Fatalf("create: %d %s", rr.Code, rr.Body.String())
	}

	rr = httptest.NewRecorder()
	getBody := `{"FunctionName":"json-fn"}`
	s.Handle(rr, req, "GetFunction", []byte(getBody))
	if rr.Code != http.StatusOK {
		t.Fatalf("get: %d %s", rr.Code, rr.Body.String())
	}
	var got getFunctionOutput
	if err := json.Unmarshal(rr.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Configuration.FunctionName != "json-fn" || got.Tags["a"] != "b" {
		t.Fatalf("get: %+v", got)
	}

	rr = httptest.NewRecorder()
	s.Handle(rr, req, "GetFunctionConfiguration", []byte(getBody))
	if rr.Code != http.StatusOK {
		t.Fatalf("config: %d %s", rr.Code, rr.Body.String())
	}

	rr = httptest.NewRecorder()
	s.Handle(rr, req, "DeleteFunction", []byte(getBody))
	if rr.Code != http.StatusNoContent {
		t.Fatalf("delete: %d %s", rr.Code, rr.Body.String())
	}
}

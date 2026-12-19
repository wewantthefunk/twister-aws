package lambda

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func restDo(t *testing.T, s *Service, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	rr := httptest.NewRecorder()
	s.HandleREST(rr, req, "us-east-1", []byte(body))
	return rr
}

func TestRESTFunctionLifecycle(t *testing.T) {
	s := NewService(t.TempDir())
	createBody := `{
		"FunctionName":"tf-fn",
		"Role":"arn:aws:iam::000000000000:role/twister",
		"PackageType":"Image",
		"Code":{"ImageUri":"twister-echo:local"},
		"Timeout":10,
		"MemorySize":256,
		"Tags":{"owner":"tf"}
	}`
	rr := restDo(t, s, http.MethodPost, "/2015-03-31/functions", createBody)
	if rr.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", rr.Code, rr.Body.String())
	}
	var created functionConfiguration
	if err := json.Unmarshal(rr.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	if created.FunctionArn == "" || created.State != "Active" || created.LastUpdateStatus != "Successful" {
		t.Fatalf("create resp: %+v", created)
	}

	rr = restDo(t, s, http.MethodGet, "/2015-03-31/functions/tf-fn", "")
	if rr.Code != http.StatusOK {
		t.Fatalf("get: %d %s", rr.Code, rr.Body.String())
	}
	var got getFunctionOutput
	if err := json.Unmarshal(rr.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Code.ImageUri != "twister-echo:local" {
		t.Fatalf("image uri %q", got.Code.ImageUri)
	}
	if got.Tags["owner"] != "tf" {
		t.Fatalf("tags %#v", got.Tags)
	}

	rr = restDo(t, s, http.MethodGet, "/2015-03-31/functions/tf-fn/configuration", "")
	if rr.Code != http.StatusOK {
		t.Fatalf("configuration: %d %s", rr.Code, rr.Body.String())
	}

	rr = restDo(t, s, http.MethodGet, "/2015-03-31/functions/tf-fn/versions", "")
	if rr.Code != http.StatusOK {
		t.Fatalf("versions: %d %s", rr.Code, rr.Body.String())
	}
	var vers struct {
		Versions []functionConfiguration `json:"Versions"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &vers); err != nil {
		t.Fatal(err)
	}
	if len(vers.Versions) == 0 || vers.Versions[len(vers.Versions)-1].Version != "$LATEST" {
		t.Fatalf("versions: %+v", vers.Versions)
	}

	rr = restDo(t, s, http.MethodPut, "/2015-03-31/functions/tf-fn/configuration", `{"Timeout":15,"Description":"updated"}`)
	if rr.Code != http.StatusOK {
		t.Fatalf("update config: %d %s", rr.Code, rr.Body.String())
	}

	rr = restDo(t, s, http.MethodPut, "/2015-03-31/functions/tf-fn/code", `{"ImageUri":"twister-echo:v2"}`)
	if rr.Code != http.StatusOK {
		t.Fatalf("update code: %d %s", rr.Code, rr.Body.String())
	}

	arn := "arn:aws:lambda:us-east-1:000000000000:function:tf-fn"
	rr = restDo(t, s, http.MethodPost, "/2017-03-31/tags/"+arn, `{"Tags":{"env":"prod"}}`)
	if rr.Code != http.StatusNoContent {
		t.Fatalf("tag: %d %s", rr.Code, rr.Body.String())
	}
	rr = restDo(t, s, http.MethodGet, "/2017-03-31/tags/"+arn, "")
	if rr.Code != http.StatusOK || !strings.Contains(rr.Body.String(), `"env":"prod"`) {
		t.Fatalf("list tags: %d %s", rr.Code, rr.Body.String())
	}

	rr = restDo(t, s, http.MethodPut, "/2017-10-31/functions/tf-fn/concurrency", `{"ReservedConcurrentExecutions":2}`)
	if rr.Code != http.StatusOK {
		t.Fatalf("put concurrency: %d %s", rr.Code, rr.Body.String())
	}
	rr = restDo(t, s, http.MethodGet, "/2019-09-30/functions/tf-fn/concurrency", "")
	if rr.Code != http.StatusOK || !strings.Contains(rr.Body.String(), `"ReservedConcurrentExecutions":2`) {
		t.Fatalf("get concurrency: %d %s", rr.Code, rr.Body.String())
	}

	rr = restDo(t, s, http.MethodPost, "/2015-03-31/functions", createBody)
	if rr.Code != http.StatusConflict {
		t.Fatalf("duplicate create: %d %s", rr.Code, rr.Body.String())
	}

	rr = restDo(t, s, http.MethodDelete, "/2015-03-31/functions/tf-fn", "")
	if rr.Code != http.StatusOK {
		t.Fatalf("delete: %d %s", rr.Code, rr.Body.String())
	}
	rr = restDo(t, s, http.MethodGet, "/2015-03-31/functions/tf-fn", "")
	if rr.Code != http.StatusNotFound {
		t.Fatalf("get missing: %d %s", rr.Code, rr.Body.String())
	}
	if got := rr.Header().Get("x-amzn-ErrorType"); got != "ResourceNotFoundException" {
		t.Fatalf("error type %q", got)
	}
}

func TestRESTEventSourceMappingLifecycle(t *testing.T) {
	s := NewService(t.TempDir())
	rr := restDo(t, s, http.MethodPost, "/2015-03-31/functions", `{
		"FunctionName":"esm-fn",
		"Role":"arn:aws:iam::000000000000:role/twister",
		"PackageType":"Image",
		"Code":{"ImageUri":"twister-echo:local"}
	}`)
	if rr.Code != http.StatusCreated {
		t.Fatalf("create fn: %d %s", rr.Code, rr.Body.String())
	}
	rr = restDo(t, s, http.MethodPost, "/2015-03-31/event-source-mappings", `{
		"FunctionName":"esm-fn",
		"EventSourceArn":"arn:aws:sqs:us-east-1:000000000000:q1",
		"BatchSize":1
	}`)
	if rr.Code != http.StatusAccepted {
		t.Fatalf("create esm: %d %s", rr.Code, rr.Body.String())
	}
	var created map[string]any
	if err := json.Unmarshal(rr.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	uuid, _ := created["UUID"].(string)
	if uuid == "" || created["State"] != "Enabled" {
		t.Fatalf("esm create: %#v", created)
	}
	if _, ok := created["LastModified"].(float64); !ok {
		t.Fatalf("LastModified should be a unix timestamp, got %#v", created["LastModified"])
	}
	rr = restDo(t, s, http.MethodGet, "/2015-03-31/event-source-mappings/"+uuid, "")
	if rr.Code != http.StatusOK {
		t.Fatalf("get esm: %d %s", rr.Code, rr.Body.String())
	}
	rr = restDo(t, s, http.MethodPut, "/2015-03-31/event-source-mappings/"+uuid, `{"Enabled":false,"BatchSize":2}`)
	if rr.Code != http.StatusAccepted {
		t.Fatalf("update esm: %d %s", rr.Code, rr.Body.String())
	}
	rr = restDo(t, s, http.MethodDelete, "/2015-03-31/event-source-mappings/"+uuid, "")
	if rr.Code != http.StatusAccepted {
		t.Fatalf("delete esm: %d %s", rr.Code, rr.Body.String())
	}
	rr = restDo(t, s, http.MethodGet, "/2015-03-31/event-source-mappings/"+uuid, "")
	if rr.Code != http.StatusNotFound {
		t.Fatalf("get deleted esm: %d", rr.Code)
	}
}

func TestIsRESTPath(t *testing.T) {
	if !IsRESTPath("/2015-03-31/functions") {
		t.Fatal("functions path")
	}
	if !IsRESTPath("/2017-03-31/tags/arn:aws:lambda:us-east-1:000000000000:function:x") {
		t.Fatal("tags path")
	}
	if IsRESTPath("/my-bucket") {
		t.Fatal("bucket path is not lambda")
	}
}

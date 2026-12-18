package sqs

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestIsAmzJSON1(t *testing.T) {
	if !isAmzJSON1("application/x-amz-json-1.0") {
		t.Fatal("plain")
	}
	if !isAmzJSON1("application/x-amz-json-1.0; charset=utf-8") {
		t.Fatal("with charset")
	}
	if isAmzJSON1("application/x-www-form-urlencoded") {
		t.Fatal("form should be false")
	}
}

func TestHandleAmzJSON_CreateQueue(t *testing.T) {
	dir := t.TempDir()
	s := NewService(dir)
	body := []byte(`{"QueueName":"first-queue"}`)
	req := httptest.NewRequest(http.MethodPost, "/", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/x-amz-json-1.0")
	req.Header.Set("X-Amz-Target", "AmazonSQS.CreateQueue")
	w := httptest.NewRecorder()
	s.handleAmzJSON(w, req, body, "rid-1", "us-east-1")
	if w.Code != http.StatusOK {
		t.Fatalf("status %d: %s", w.Code, w.Body.String())
	}
	if ct := w.Header().Get("Content-Type"); ct == "" || !isAmzJSON1(ct) {
		t.Fatalf("content-type: %q", ct)
	}
	var out struct {
		QueueUrl string `json:"QueueUrl"`
	}
	if err := json.NewDecoder(w.Body).Decode(&out); err != nil {
		t.Fatal(err)
	}
	if out.QueueUrl == "" {
		t.Fatalf("queue url empty")
	}
}

func TestParseAmzTargetOp(t *testing.T) {
	if got := parseAmzTargetOp("AmazonSQS.CreateQueue"); got != "CreateQueue" {
		t.Fatalf("got %q", got)
	}
	if got := parseAmzTargetOp("com.amazonaws.sqs#SendMessage"); got != "SendMessage" {
		t.Fatalf("got %q", got)
	}
}

func TestService_Handle_routesJSON(t *testing.T) {
	dir := t.TempDir()
	s := NewService(dir)
	body := []byte(`{"QueueName":"q"}`)
	req := httptest.NewRequest(http.MethodPost, "/", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/x-amz-json-1.0; charset=utf-8")
	req.Header.Set("X-Amz-Target", "AmazonSQS.CreateQueue")
	w := httptest.NewRecorder()
	s.Handle(w, req, "us-east-1", body, "rid")
	if w.Code != http.StatusOK {
		t.Fatalf("status %d: %s", w.Code, w.Body.String())
	}
}

// Ensure form-urlencoded path still works.
func TestService_Handle_routesForm(t *testing.T) {
	dir := t.TempDir()
	s := NewService(dir)
	body := []byte("Action=CreateQueue&Version=2012-11-05&QueueName=formq")
	req := httptest.NewRequest(http.MethodPost, "/", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded; charset=utf-8")
	w := httptest.NewRecorder()
	s.Handle(w, req, "us-east-1", body, "rid")
	if w.Code != http.StatusOK {
		t.Fatalf("status %d: %s", w.Code, w.Body.String())
	}
	if !bytes.Contains(w.Body.Bytes(), []byte("CreateQueueResponse")) {
		t.Fatalf("expected XML, got: %s", w.Body.String())
	}
}

func TestHandleAmzJSON_terraformQueueLifecycle(t *testing.T) {
	dir := t.TempDir()
	s := NewService(dir)
	createBody := []byte(`{"QueueName":"tfq","Attributes":{"VisibilityTimeout":"40"},"Tags":{"owner":"tf"}}`)
	req := httptest.NewRequest(http.MethodPost, "http://localhost:8080/", bytes.NewReader(createBody))
	req.Header.Set("Content-Type", "application/x-amz-json-1.0")
	req.Header.Set("X-Amz-Target", "AmazonSQS.CreateQueue")
	req.Host = "localhost:8080"
	w := httptest.NewRecorder()
	s.Handle(w, req, "us-east-1", createBody, "rid")
	if w.Code != http.StatusOK {
		t.Fatalf("create status %d: %s", w.Code, w.Body.String())
	}
	var created struct {
		QueueUrl string `json:"QueueUrl"`
	}
	if err := json.NewDecoder(w.Body).Decode(&created); err != nil {
		t.Fatal(err)
	}
	if created.QueueUrl == "" {
		t.Fatal("empty queue url")
	}

	getBody, _ := json.Marshal(map[string]any{"QueueUrl": created.QueueUrl, "AttributeNames": []string{"All"}})
	req = httptest.NewRequest(http.MethodPost, "http://localhost:8080/", bytes.NewReader(getBody))
	req.Header.Set("Content-Type", "application/x-amz-json-1.0")
	req.Header.Set("X-Amz-Target", "AmazonSQS.GetQueueAttributes")
	req.Host = "localhost:8080"
	w = httptest.NewRecorder()
	s.Handle(w, req, "us-east-1", getBody, "rid")
	if w.Code != http.StatusOK {
		t.Fatalf("get attrs status %d: %s", w.Code, w.Body.String())
	}
	var got struct {
		Attributes map[string]string `json:"Attributes"`
	}
	if err := json.NewDecoder(w.Body).Decode(&got); err != nil {
		t.Fatal(err)
	}
	if got.Attributes["VisibilityTimeout"] != "40" {
		t.Fatalf("attrs %#v", got.Attributes)
	}
	if got.Attributes["QueueArn"] != "arn:aws:sqs:us-east-1:000000000000:tfq" {
		t.Fatalf("arn %q", got.Attributes["QueueArn"])
	}

	setBody, _ := json.Marshal(map[string]any{"QueueUrl": created.QueueUrl, "Attributes": map[string]string{"DelaySeconds": "2"}})
	req = httptest.NewRequest(http.MethodPost, "http://localhost:8080/", bytes.NewReader(setBody))
	req.Header.Set("Content-Type", "application/x-amz-json-1.0")
	req.Header.Set("X-Amz-Target", "AmazonSQS.SetQueueAttributes")
	w = httptest.NewRecorder()
	s.Handle(w, req, "us-east-1", setBody, "rid")
	if w.Code != http.StatusOK {
		t.Fatalf("set attrs status %d: %s", w.Code, w.Body.String())
	}

	tagBody, _ := json.Marshal(map[string]any{"QueueUrl": created.QueueUrl})
	req = httptest.NewRequest(http.MethodPost, "http://localhost:8080/", bytes.NewReader(tagBody))
	req.Header.Set("Content-Type", "application/x-amz-json-1.0")
	req.Header.Set("X-Amz-Target", "AmazonSQS.ListQueueTags")
	w = httptest.NewRecorder()
	s.Handle(w, req, "us-east-1", tagBody, "rid")
	if w.Code != http.StatusOK {
		t.Fatalf("list tags status %d: %s", w.Code, w.Body.String())
	}
	var tagsOut struct {
		Tags map[string]string `json:"Tags"`
	}
	if err := json.NewDecoder(w.Body).Decode(&tagsOut); err != nil {
		t.Fatal(err)
	}
	if tagsOut.Tags["owner"] != "tf" {
		t.Fatalf("tags %#v", tagsOut.Tags)
	}

	delBody, _ := json.Marshal(map[string]any{"QueueUrl": created.QueueUrl})
	req = httptest.NewRequest(http.MethodPost, "http://localhost:8080/", bytes.NewReader(delBody))
	req.Header.Set("Content-Type", "application/x-amz-json-1.0")
	req.Header.Set("X-Amz-Target", "AmazonSQS.DeleteQueue")
	w = httptest.NewRecorder()
	s.Handle(w, req, "us-east-1", delBody, "rid")
	if w.Code != http.StatusOK {
		t.Fatalf("delete status %d: %s", w.Code, w.Body.String())
	}

	req = httptest.NewRequest(http.MethodPost, "http://localhost:8080/", bytes.NewReader(getBody))
	req.Header.Set("Content-Type", "application/x-amz-json-1.0")
	req.Header.Set("X-Amz-Target", "AmazonSQS.GetQueueAttributes")
	w = httptest.NewRecorder()
	s.Handle(w, req, "us-east-1", getBody, "rid")
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected missing queue, status %d: %s", w.Code, w.Body.String())
	}
	if !bytes.Contains(w.Body.Bytes(), []byte("QueueDoesNotExist")) {
		t.Fatalf("expected QueueDoesNotExist, got %s", w.Body.String())
	}
	if got := w.Header().Get("x-amzn-query-error"); got != "AWS.SimpleQueueService.NonExistentQueue;Sender" {
		t.Fatalf("query error header: %q", got)
	}
}

func TestJSONQueryErrorHeader(t *testing.T) {
	if got := jsonQueryErrorHeader("com.amazonaws.sqs#QueueDoesNotExist", http.StatusBadRequest); got != "AWS.SimpleQueueService.NonExistentQueue;Sender" {
		t.Fatalf("missing queue: %q", got)
	}
	if got := jsonQueryErrorHeader("com.amazonaws.sqs#ServiceFailure", http.StatusInternalServerError); got != "ServiceFailure;Receiver" {
		t.Fatalf("server error: %q", got)
	}
}

func TestRequestBaseURL(t *testing.T) {
	r := httptest.NewRequest(http.MethodGet, "http://localhost:8080/", nil)
	if got := requestBaseURL(r); got != "http://localhost:8080" {
		t.Fatalf("got %q", got)
	}
	// drain body
	_, _ = io.ReadAll(r.Body)
}

package awsserver

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/wewantthefunk/twister-aws/internal/credentials"
	"github.com/wewantthefunk/twister-aws/internal/s3buckets"
)

// LambdaREST handles Lambda rest-json requests after SigV4 verification.
type LambdaREST interface {
	HandleREST(w http.ResponseWriter, r *http.Request, region string, body []byte)
}

const defaultMaxS3PutBodyBytes int64 = 16 << 20 // 16 MiB

// PrimaryHandler routes S3 path-style REST (GET/HEAD/PUT/DELETE /bucket/...) before the JSON 1.1 POST / handler.
type PrimaryHandler struct {
	Provider *credentials.Provider
	S3       *s3buckets.Manager
	API      http.Handler
	Lambda   LambdaREST
	// MaxS3PutBodyBytes sets the max object size accepted by S3 PUT.
	// Zero or negative uses defaultMaxS3PutBodyBytes.
	MaxS3PutBodyBytes int64
}

func (h *PrimaryHandler) maxS3PutBodyBytes() int64 {
	if h == nil || h.MaxS3PutBodyBytes <= 0 {
		return defaultMaxS3PutBodyBytes
	}
	return h.MaxS3PutBodyBytes
}

// ServeHTTP dispatches: S3 REST; POST / to JSON 1.1; other methods as appropriate.
func (h *PrimaryHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if h == nil || h.API == nil {
		http.Error(w, "not configured", http.StatusInternalServerError)
		return
	}
	if h.Provider == nil {
		http.Error(w, "credentials not configured", http.StatusInternalServerError)
		return
	}

	path := r.URL.Path
	if path == "" {
		path = "/"
	}

	// S3 Control tagging (Terraform aws_s3_bucket) and path-style S3 REST.
	if h.S3 != nil && s3buckets.IsS3ControlPath(path) && isS3ControlMethod(r.Method) {
		h.serveS3(w, r, true)
		return
	}
	// Lambda REST (CLI / Terraform). Checked before S3 so /2015-03-31/... is not treated as a bucket.
	if isLambdaRESTPath(path) && isLambdaRESTMethod(r.Method) {
		h.serveLambdaOrS3(w, r)
		return
	}
	if h.S3 != nil && isS3Method(r.Method) && isS3RESTPath(path) {
		h.serveS3(w, r, false)
		return
	}
	// ListBuckets: GET / (aws s3 ls with no bucket). POST / stays JSON 1.1.
	if h.S3 != nil && r.Method == http.MethodGet && path == "/" {
		h.serveS3(w, r, false)
		return
	}

	if r.Method == http.MethodPost && path == "/" {
		h.API.ServeHTTP(w, r)
		return
	}
	if r.Method == http.MethodPost {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
}

func isLambdaRESTPath(path string) bool {
	for _, p := range []string{
		"/2015-03-31/",
		"/2017-03-31/",
		"/2017-10-31/",
		"/2019-09-25/",
		"/2019-09-30/",
		"/2020-06-30/",
		"/2021-07-20/",
		"/2024-08-31/",
		"/2025-11-30/",
	} {
		if strings.HasPrefix(path, p) {
			return true
		}
	}
	return false
}

func isLambdaRESTMethod(method string) bool {
	switch method {
	case http.MethodGet, http.MethodPost, http.MethodPut, http.MethodDelete:
		return true
	default:
		return false
	}
}

func (h *PrimaryHandler) serveLambdaOrS3(w http.ResponseWriter, r *http.Request) {
	maxBytes := int64(16 << 20)
	body, err := io.ReadAll(io.LimitReader(r.Body, maxBytes+1))
	if err != nil {
		http.Error(w, "invalid body", http.StatusBadRequest)
		return
	}
	if int64(len(body)) > maxBytes {
		http.Error(w, "request body too large", http.StatusRequestEntityTooLarge)
		return
	}
	r.Body = io.NopCloser(bytes.NewReader(body))

	region, signingService, err := h.Provider.VerifyRequest(r, body, time.Now().UTC())
	if err != nil {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("x-amzn-ErrorType", "UnrecognizedClientException")
		w.WriteHeader(http.StatusForbidden)
		_ = json.NewEncoder(w).Encode(map[string]string{"Type": "User", "message": err.Error()})
		return
	}
	if signingService == "lambda" {
		if h.Lambda == nil {
			http.Error(w, "lambda not configured", http.StatusServiceUnavailable)
			return
		}
		h.Lambda.HandleREST(w, r, region, body)
		return
	}
	if signingService == "s3" && h.S3 != nil && isS3Method(r.Method) {
		h.S3.HandleS3REST(w, r, region, body)
		return
	}
	http.Error(w, "forbidden", http.StatusForbidden)
}

func (h *PrimaryHandler) serveS3(w http.ResponseWriter, r *http.Request, control bool) {
	var body []byte
	var err error
	if r.Method == http.MethodPut || r.Method == http.MethodPost {
		maxBytes := h.maxS3PutBodyBytes()
		body, err = io.ReadAll(io.LimitReader(r.Body, maxBytes+1))
		if err != nil {
			http.Error(w, "invalid body", http.StatusBadRequest)
			return
		}
		if int64(len(body)) > maxBytes {
			s3buckets.WriteRESTError(
				w,
				http.StatusBadRequest,
				"EntityTooLarge",
				fmt.Sprintf("Your proposed upload exceeds the maximum allowed object size (%d bytes).", maxBytes),
			)
			return
		}
	} else {
		_, _ = io.Copy(io.Discard, r.Body)
	}
	r.Body = io.NopCloser(bytes.NewReader(body))

	region, signingService, err := h.Provider.VerifyRequest(r, body, time.Now().UTC())
	if err != nil {
		s3buckets.WriteAccessDenied(w, err.Error())
		return
	}
	if control {
		if signingService != "s3" && signingService != "s3-control" {
			s3buckets.WriteRESTError(w, http.StatusForbidden, "AccessDenied", "The credential scope service must be s3 or s3-control for this request.")
			return
		}
		h.S3.HandleS3Control(w, r, region, body)
		return
	}
	if signingService != "s3" {
		s3buckets.WriteRESTError(w, http.StatusForbidden, "AccessDenied", "The credential scope service must be s3 for this request.")
		return
	}
	h.S3.HandleS3REST(w, r, region, body)
}

func isS3Method(method string) bool {
	switch method {
	case http.MethodGet, http.MethodHead, http.MethodPut, http.MethodDelete:
		return true
	default:
		return false
	}
}

func isS3ControlMethod(method string) bool {
	switch method {
	case http.MethodGet, http.MethodPost, http.MethodDelete:
		return true
	default:
		return false
	}
}

func isS3RESTPath(p string) bool {
	if p == "/health" || p == "/refresh" || p == "/readme" || p == "/readme.html" || p == "/console" || strings.HasPrefix(p, "/console/") {
		return false
	}
	if len(p) < 2 || p[0] != '/' {
		return false
	}
	rest := strings.Trim(p, "/")
	return rest != ""
}

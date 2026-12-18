package s3buckets

import (
	"encoding/xml"
	"net/http"
	"net/url"
	"strings"
)

const s3ControlPrefix = "/v20180820/"

// IsS3ControlPath reports whether path is an S3 Control REST request.
func IsS3ControlPath(path string) bool {
	return strings.HasPrefix(path, s3ControlPrefix)
}

// HandleS3Control handles the S3 Control tagging APIs used by Terraform aws_s3_bucket.
func (m *Manager) HandleS3Control(w http.ResponseWriter, r *http.Request, region string, body []byte) {
	if m == nil {
		http.Error(w, "s3 not configured", http.StatusInternalServerError)
		return
	}
	w.Header().Set("x-amz-request-id", newRequestID())

	arn, ok := s3ControlTagARN(r.URL.Path)
	if !ok {
		WriteRESTError(w, http.StatusNotFound, "NotFound", "The specified S3 Control resource was not found.")
		return
	}
	bucket, err := bucketFromARN(arn)
	if err != nil {
		WriteRESTError(w, http.StatusBadRequest, "BadRequest", err.Error())
		return
	}

	switch r.Method {
	case http.MethodGet:
		m.controlListTags(w, region, bucket)
	case http.MethodPost:
		m.controlTagResource(w, region, bucket, body)
	case http.MethodDelete:
		m.controlUntagResource(w, r, region, bucket)
	default:
		WriteRESTError(w, http.StatusMethodNotAllowed, "MethodNotAllowed", "The specified method is not allowed against this resource.")
	}
}

func s3ControlTagARN(path string) (string, bool) {
	const prefix = "/v20180820/tags/"
	if !strings.HasPrefix(path, prefix) {
		return "", false
	}
	raw := strings.TrimPrefix(path, prefix)
	if raw == "" {
		return "", false
	}
	decoded, err := url.PathUnescape(raw)
	if err != nil {
		decoded = raw
	}
	return decoded, true
}

func bucketFromARN(arn string) (string, error) {
	arn = strings.TrimSpace(arn)
	// arn:aws:s3:::bucket-name
	parts := strings.Split(arn, ":")
	if len(parts) < 6 || parts[0] != "arn" || parts[2] != "s3" {
		return "", errInvalidBucketARN
	}
	resource := strings.Join(parts[5:], ":")
	resource = strings.TrimPrefix(resource, "/")
	if resource == "" || strings.Contains(resource, "/") {
		return "", errInvalidBucketARN
	}
	if !IsValidBucketName(resource) {
		return "", ErrInvalidBucketName
	}
	return resource, nil
}

type invalidBucketARNError struct{}

func (invalidBucketARNError) Error() string { return "The specified resource ARN is not valid." }

var errInvalidBucketARN = invalidBucketARNError{}

type listTagsForResourceResultXML struct {
	XMLName xml.Name `xml:"ListTagsForResourceResult"`
	Tags    []tagXML `xml:"Tags>Tag"`
}

type tagResourceRequestXML struct {
	XMLName xml.Name `xml:"TagResourceRequest"`
	Tags    []tagXML `xml:"Tags>Tag"`
}

func (m *Manager) controlListTags(w http.ResponseWriter, region, bucket string) {
	if !m.requireBucket(w, region, bucket) {
		return
	}
	tags, err := m.loadBucketTags(region, bucket)
	if err != nil {
		WriteRESTError(w, http.StatusInternalServerError, "InternalError", err.Error())
		return
	}
	writeXML(w, http.StatusOK, listTagsForResourceResultXML{Tags: tagsToXML(tags)})
}

func (m *Manager) controlTagResource(w http.ResponseWriter, region, bucket string, body []byte) {
	if !m.requireBucket(w, region, bucket) {
		return
	}
	var req tagResourceRequestXML
	if len(body) > 0 {
		if err := xml.Unmarshal(body, &req); err != nil {
			WriteRESTError(w, http.StatusBadRequest, "MalformedXML", "The XML you provided was not well-formed or did not validate against our published schema.")
			return
		}
	}
	existing, err := m.loadBucketTags(region, bucket)
	if err != nil {
		WriteRESTError(w, http.StatusInternalServerError, "InternalError", err.Error())
		return
	}
	if err := m.saveBucketTags(region, bucket, mergeTags(existing, tagsFromXML(req.Tags))); err != nil {
		WriteRESTError(w, http.StatusInternalServerError, "InternalError", err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (m *Manager) controlUntagResource(w http.ResponseWriter, r *http.Request, region, bucket string) {
	if !m.requireBucket(w, region, bucket) {
		return
	}
	existing, err := m.loadBucketTags(region, bucket)
	if err != nil {
		WriteRESTError(w, http.StatusInternalServerError, "InternalError", err.Error())
		return
	}
	keys := r.URL.Query()["tagKeys"]
	if err := m.saveBucketTags(region, bucket, removeTagKeys(existing, keys)); err != nil {
		WriteRESTError(w, http.StatusInternalServerError, "InternalError", err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

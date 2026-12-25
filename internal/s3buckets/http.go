package s3buckets

import (
	"crypto/md5"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
)

// restError is the common S3 REST error body.
type restError struct {
	XMLName   xml.Name `xml:"Error"`
	Code      string   `xml:"Code"`
	Message   string   `xml:"Message"`
	Resource  string   `xml:"Resource,omitempty"`
	RequestID string   `xml:"RequestId,omitempty"`
}

// WriteRESTError writes an S3-style XML error (application/xml).
func WriteRESTError(w http.ResponseWriter, code int, awsCode, message string) {
	if message == "" {
		message = awsCode
	}
	w.Header().Set("Content-Type", "application/xml; charset=utf-8")
	w.Header().Set("x-amz-error-code", awsCode)
	w.WriteHeader(code)
	enc := xml.NewEncoder(w)
	enc.Indent("", "  ")
	_ = enc.Encode(restError{Code: awsCode, Message: message, RequestID: newRequestID()})
}

// WriteAccessDenied is used when SigV4 fails or key is not allowlisted.
func WriteAccessDenied(w http.ResponseWriter, message string) {
	WriteRESTError(w, http.StatusForbidden, "AccessDenied", message)
}

// HandleS3REST handles S3 path-style requests after authentication.
// putBody is the request body for PUT (verified by caller); it may be non-nil only for MethodPut.
func (m *Manager) HandleS3REST(w http.ResponseWriter, r *http.Request, region string, putBody []byte) {
	if m == nil {
		http.Error(w, "s3 not configured", http.StatusInternalServerError)
		return
	}
	rid := newRequestID()
	w.Header().Set("x-amz-request-id", rid)

	if r.URL.Path == "/" || r.URL.Path == "" {
		if r.Method == http.MethodGet {
			m.handleListBuckets(w, r, region)
			return
		}
		WriteRESTError(w, http.StatusMethodNotAllowed, "MethodNotAllowed", "The specified method is not allowed against this resource.")
		return
	}

	bucket, key, err := parseS3Path(r.URL.Path)
	if err != nil {
		WriteRESTError(w, http.StatusBadRequest, "InvalidRequest", err.Error())
		return
	}

	switch r.Method {
	case http.MethodPut:
		if key == "" {
			if m.handleBucketPUT(w, r, region, bucket, putBody) {
				return
			}
			m.createBucketFromRequest(w, r, region, bucket, putBody)
			return
		}
		err := m.PutObject(region, bucket, key, putBody)
		switch {
		case err == nil:
			sum := md5.Sum(putBody)
			etagHex := hex.EncodeToString(sum[:])
			w.Header().Set("ETag", fmt.Sprintf("%q", etagHex))
			w.WriteHeader(http.StatusOK)
		case errors.Is(err, ErrInvalidRegion), errors.Is(err, ErrInvalidBucketName), errors.Is(err, ErrInvalidObjectKey):
			WriteRESTError(w, http.StatusBadRequest, "InvalidRequest", err.Error())
		case errors.Is(err, ErrNoSuchBucket):
			WriteRESTError(w, http.StatusNotFound, "NoSuchBucket", "The specified bucket does not exist.")
		default:
			WriteRESTError(w, http.StatusInternalServerError, "InternalError", err.Error())
		}
		return

	case http.MethodDelete:
		if key == "" {
			if m.handleBucketDELETE(w, r, region, bucket) {
				return
			}
			err := m.DeleteBucket(region, bucket)
			switch {
			case err == nil:
				w.WriteHeader(http.StatusNoContent)
			case errors.Is(err, ErrInvalidRegion):
				WriteRESTError(w, http.StatusBadRequest, "InvalidRequest", "The region is not valid.")
			case errors.Is(err, ErrInvalidBucketName):
				WriteRESTError(w, http.StatusBadRequest, "InvalidBucketName", "The specified bucket is not valid.")
			case errors.Is(err, ErrNoSuchBucket):
				WriteRESTError(w, http.StatusNotFound, "NoSuchBucket", "The specified bucket does not exist.")
			case errors.Is(err, ErrBucketNotEmpty):
				WriteRESTError(w, http.StatusConflict, "BucketNotEmpty", "The bucket you tried to delete is not empty.")
			default:
				WriteRESTError(w, http.StatusInternalServerError, "InternalError", err.Error())
			}
			return
		}
		err := m.DeleteObject(region, bucket, key)
		switch {
		case err == nil:
			w.WriteHeader(http.StatusNoContent)
		case errors.Is(err, ErrNoSuchKey):
			WriteRESTError(w, http.StatusNotFound, "NoSuchKey", "The specified key does not exist.")
		case errors.Is(err, ErrInvalidRegion), errors.Is(err, ErrInvalidBucketName), errors.Is(err, ErrInvalidObjectKey):
			WriteRESTError(w, http.StatusBadRequest, "InvalidRequest", err.Error())
		case errors.Is(err, ErrNoSuchBucket):
			WriteRESTError(w, http.StatusNotFound, "NoSuchBucket", "The specified bucket does not exist.")
		default:
			WriteRESTError(w, http.StatusInternalServerError, "InternalError", err.Error())
		}
		return

	case http.MethodGet, http.MethodHead:
		if key == "" {
			if r.Method == http.MethodHead && !hasQuery(r.URL.Query(), "list-type") && len(bucketLevelQueryKeys(r.URL.Query())) == 0 {
				m.handleBucketHEAD(w, region, bucket)
				return
			}
			if r.Method == http.MethodGet && m.handleBucketGET(w, r, region, bucket) {
				return
			}
			if isNotificationSubrequest(r) {
				WriteRESTError(w, http.StatusMethodNotAllowed, "MethodNotAllowed", "A HEAD request was specified, but this cannot be used on this resource.")
				return
			}
			q := r.URL.Query()
			if r.Method == http.MethodGet {
				listType := q.Get("list-type")
				if listType == "" || listType == "2" {
					m.handleListObjects(w, r, region, bucket, listType == "2")
					return
				}
			}
			WriteRESTError(w, http.StatusNotImplemented, "NotImplemented", "A header you provided implies functionality that is not implemented.")
			return
		}
		opath, _, err := m.GetObjectFile(region, bucket, key)
		if err != nil {
			switch {
			case errors.Is(err, ErrNoSuchKey):
				WriteRESTError(w, http.StatusNotFound, "NoSuchKey", "The specified key does not exist.")
			case errors.Is(err, ErrNoSuchBucket):
				WriteRESTError(w, http.StatusNotFound, "NoSuchBucket", "The specified bucket does not exist.")
			case errors.Is(err, ErrInvalidRegion), errors.Is(err, ErrInvalidBucketName), errors.Is(err, ErrInvalidObjectKey):
				WriteRESTError(w, http.StatusBadRequest, "InvalidRequest", err.Error())
			default:
				WriteRESTError(w, http.StatusInternalServerError, "InternalError", err.Error())
			}
			return
		}
		if sum, serr := md5File(opath); serr == nil {
			w.Header().Set("ETag", fmt.Sprintf("%q", hex.EncodeToString(sum)))
		}
		http.ServeFile(w, r, opath)
		return

	default:
		w.Header().Set("Allow", "GET, HEAD, PUT, DELETE")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (m *Manager) handleListBuckets(w http.ResponseWriter, r *http.Request, region string) {
	prefix := r.URL.Query().Get("prefix")
	buckets, err := m.ListBucketsInRegion(region, prefix)
	if err != nil {
		if errors.Is(err, ErrInvalidRegion) {
			WriteRESTError(w, http.StatusBadRequest, "InvalidRequest", err.Error())
			return
		}
		WriteRESTError(w, http.StatusInternalServerError, "InternalError", err.Error())
		return
	}
	items := make([]listBucketXML, 0, len(buckets))
	for _, b := range buckets {
		items = append(items, listBucketXML{
			Name:         b.Name,
			CreationDate: b.CreationDate.UTC().Format("2006-01-02T15:04:05.000Z"),
			BucketRegion: b.Region,
		})
	}
	writeXML(w, http.StatusOK, listAllMyBucketsResult{
		Xmlns: s3XMLNS,
		Owner: aclOwnerXML{ID: defaultCanonicalUser, DisplayName: "twister"},
		Buckets: listBucketsXML{
			Bucket: items,
		},
	})
}

func (m *Manager) handleListObjects(w http.ResponseWriter, r *http.Request, region, bucket string, v2 bool) {
	q := r.URL.Query()
	encodingType := q.Get("encoding-type")
	if encodingType != "" && encodingType != "url" {
		WriteRESTError(w, http.StatusBadRequest, "InvalidArgument", "Invalid Encoding Method specified in Request")
		return
	}
	maxKeys := 1000
	if s := q.Get("max-keys"); s != "" {
		if n, err := strconv.Atoi(s); err == nil && n > 0 {
			maxKeys = n
		}
	}
	if maxKeys > 1000 {
		maxKeys = 1000
	}
	in := ListObjectsInput{
		Prefix:    q.Get("prefix"),
		Delimiter: q.Get("delimiter"),
		MaxKeys:   maxKeys,
	}
	if v2 {
		in.ContinuationToken = q.Get("continuation-token")
		in.StartAfter = q.Get("start-after")
	} else {
		in.Marker = q.Get("marker")
	}
	out, err := m.ListObjects(region, bucket, in)
	if err != nil {
		switch {
		case errors.Is(err, ErrNoSuchBucket):
			WriteRESTError(w, http.StatusNotFound, "NoSuchBucket", "The specified bucket does not exist.")
		case errors.Is(err, ErrInvalidRegion), errors.Is(err, ErrInvalidBucketName):
			WriteRESTError(w, http.StatusBadRequest, "InvalidRequest", err.Error())
		case errors.Is(err, ErrInvalidListContinuation):
			WriteRESTError(w, http.StatusBadRequest, "InvalidArgument", "The continuation token provided is not valid")
		default:
			WriteRESTError(w, http.StatusInternalServerError, "InternalError", err.Error())
		}
		return
	}

	prefix := encodeListValue(in.Prefix, encodingType)
	delimiter := encodeListValue(in.Delimiter, encodingType)
	contents := toListContentsXML(out.Objects, encodingType)
	commons := toCommonPrefixesXML(out.CommonPrefixes, encodingType)
	keyCount := len(contents) + len(commons)

	if v2 {
		writeXML(w, http.StatusOK, listBucketV2Result{
			Xmlns:                 s3XMLNS,
			Name:                  bucket,
			Prefix:                prefix,
			Delimiter:             delimiter,
			KeyCount:              keyCount,
			MaxKeys:               maxKeys,
			IsTruncated:           out.IsTruncated,
			ContinuationToken:     in.ContinuationToken,
			NextContinuationToken: out.NextContinuationToken,
			StartAfter:            encodeListValue(in.StartAfter, encodingType),
			EncodingType:          encodingType,
			Contents:              contents,
			CommonPrefixes:        commons,
		})
		return
	}
	writeXML(w, http.StatusOK, listBucketV1Result{
		Xmlns:          s3XMLNS,
		Name:           bucket,
		Prefix:         prefix,
		Marker:         encodeListValue(in.Marker, encodingType),
		NextMarker:     encodeListValue(out.NextMarker, encodingType),
		Delimiter:      delimiter,
		MaxKeys:        maxKeys,
		IsTruncated:    out.IsTruncated,
		EncodingType:   encodingType,
		Contents:       contents,
		CommonPrefixes: commons,
	})
}

type listAllMyBucketsResult struct {
	XMLName xml.Name       `xml:"ListAllMyBucketsResult"`
	Xmlns   string         `xml:"xmlns,attr"`
	Owner   aclOwnerXML    `xml:"Owner"`
	Buckets listBucketsXML `xml:"Buckets"`
}

type listBucketsXML struct {
	Bucket []listBucketXML `xml:"Bucket"`
}

type listBucketXML struct {
	Name         string `xml:"Name"`
	CreationDate string `xml:"CreationDate"`
	BucketRegion string `xml:"BucketRegion,omitempty"`
}

type listBucketV2Result struct {
	XMLName               xml.Name          `xml:"ListBucketResult"`
	Xmlns                 string            `xml:"xmlns,attr"`
	Name                  string            `xml:"Name"`
	Prefix                string            `xml:"Prefix"`
	Delimiter             string            `xml:"Delimiter,omitempty"`
	KeyCount              int               `xml:"KeyCount"`
	MaxKeys               int               `xml:"MaxKeys"`
	IsTruncated           bool              `xml:"IsTruncated"`
	ContinuationToken     string            `xml:"ContinuationToken,omitempty"`
	NextContinuationToken string            `xml:"NextContinuationToken,omitempty"`
	StartAfter            string            `xml:"StartAfter,omitempty"`
	EncodingType          string            `xml:"EncodingType,omitempty"`
	Contents              []listContentXML  `xml:"Contents,omitempty"`
	CommonPrefixes        []commonPrefixXML `xml:"CommonPrefixes,omitempty"`
}

type listBucketV1Result struct {
	XMLName        xml.Name          `xml:"ListBucketResult"`
	Xmlns          string            `xml:"xmlns,attr"`
	Name           string            `xml:"Name"`
	Prefix         string            `xml:"Prefix"`
	Marker         string            `xml:"Marker"`
	NextMarker     string            `xml:"NextMarker,omitempty"`
	Delimiter      string            `xml:"Delimiter,omitempty"`
	MaxKeys        int               `xml:"MaxKeys"`
	IsTruncated    bool              `xml:"IsTruncated"`
	EncodingType   string            `xml:"EncodingType,omitempty"`
	Contents       []listContentXML  `xml:"Contents,omitempty"`
	CommonPrefixes []commonPrefixXML `xml:"CommonPrefixes,omitempty"`
}

type listContentXML struct {
	Key          string `xml:"Key"`
	LastModified string `xml:"LastModified"`
	ETag         string `xml:"ETag"`
	Size         int64  `xml:"Size"`
	StorageClass string `xml:"StorageClass"`
}

type commonPrefixXML struct {
	Prefix string `xml:"Prefix"`
}

func toListContentsXML(objs []ListedObject, encodingType string) []listContentXML {
	out := make([]listContentXML, 0, len(objs))
	for _, o := range objs {
		out = append(out, listContentXML{
			Key:          encodeListValue(o.Key, encodingType),
			LastModified: o.LastModified.UTC().Format("2006-01-02T15:04:05.000Z"),
			ETag:         o.ETag,
			Size:         o.Size,
			StorageClass: "STANDARD",
		})
	}
	return out
}

func toCommonPrefixesXML(prefixes []string, encodingType string) []commonPrefixXML {
	out := make([]commonPrefixXML, 0, len(prefixes))
	for _, p := range prefixes {
		out = append(out, commonPrefixXML{Prefix: encodeListValue(p, encodingType)})
	}
	return out
}

func md5File(path string) ([]byte, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	sum := md5.Sum(b)
	return sum[:], nil
}

// parseS3Path splits path-style URL /bucket or /bucket/object/key into bucket and object key.
// A single segment is bucket-only (key == ""). More segments: first is bucket, rest joined with "/".
func bucketLevelQueryKeys(q url.Values) []string {
	var keys []string
	for k := range q {
		if strings.EqualFold(k, "x-id") {
			continue
		}
		keys = append(keys, k)
	}
	return keys
}

func parseS3Path(p string) (bucket, key string, err error) {
	if p == "" {
		return "", "", fmt.Errorf("empty path")
	}
	if p[0] != '/' {
		return "", "", fmt.Errorf("path must be absolute")
	}
	return parseS3PathRest(p)
}

func parseS3PathRest(p string) (bucket, key string, err error) {
	p = strings.Trim(p, "/")
	if p == "" {
		return "", "", fmt.Errorf("missing bucket name")
	}
	parts := strings.Split(p, "/")
	if len(parts) < 1 {
		return "", "", fmt.Errorf("missing bucket name")
	}
	bucket = parts[0]
	if bucket == "" || bucket == "." || bucket == ".." {
		return "", "", fmt.Errorf("invalid bucket name")
	}
	if len(parts) == 1 {
		return bucket, "", nil
	}
	key = strings.Join(parts[1:], "/")
	if err := validateObjectKey(key); err != nil {
		return "", "", err
	}
	return bucket, key, nil
}

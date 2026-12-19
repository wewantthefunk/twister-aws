package s3buckets

import (
	"bytes"
	"encoding/xml"
	"errors"
	"net/http"
	"net/url"
	"strings"
)

const (
	s3XMLNS              = "http://s3.amazonaws.com/doc/2006-03-01/"
	defaultCanonicalUser = "75aa57f09aa0c8caeab4f8c24e99d10f8e7faeebf76c078efc7c6caea54ba06a"
)

type tagXML struct {
	Key   string `xml:"Key"`
	Value string `xml:"Value"`
}

func hasQuery(q url.Values, name string) bool {
	_, ok := q[name]
	return ok
}

func writeXML(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/xml; charset=utf-8")
	var buf bytes.Buffer
	buf.WriteString(xml.Header)
	enc := xml.NewEncoder(&buf)
	enc.Indent("", "  ")
	_ = enc.Encode(v)
	_ = enc.Flush()
	w.WriteHeader(status)
	_, _ = w.Write(buf.Bytes())
}

func (m *Manager) writeBucketLookupError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, ErrNoSuchBucket):
		WriteRESTError(w, http.StatusNotFound, "NoSuchBucket", "The specified bucket does not exist.")
	case errors.Is(err, ErrInvalidRegion), errors.Is(err, ErrInvalidBucketName):
		WriteRESTError(w, http.StatusBadRequest, "InvalidRequest", err.Error())
	default:
		WriteRESTError(w, http.StatusInternalServerError, "InternalError", err.Error())
	}
}

func (m *Manager) requireBucket(w http.ResponseWriter, region, bucket string) bool {
	if err := m.BucketExists(region, bucket); err != nil {
		m.writeBucketLookupError(w, err)
		return false
	}
	return true
}

func setBucketRegionHeader(w http.ResponseWriter, region string) {
	w.Header().Set("x-amz-bucket-region", NormalizeRegion(region))
}

func (m *Manager) handleBucketHEAD(w http.ResponseWriter, region, bucket string) {
	setBucketRegionHeader(w, region)
	if err := m.BucketExists(region, bucket); err != nil {
		if errors.Is(err, ErrNoSuchBucket) {
			w.Header().Set("x-amz-error-code", "NoSuchBucket")
			w.WriteHeader(http.StatusNotFound)
			return
		}
		m.writeBucketLookupError(w, err)
		return
	}
	w.WriteHeader(http.StatusOK)
}

func (m *Manager) handleBucketGET(w http.ResponseWriter, r *http.Request, region, bucket string) bool {
	q := r.URL.Query()
	switch {
	case isNotificationSubrequest(r):
		m.getBucketNotification(w, region, bucket)
		return true
	case hasQuery(q, "location"):
		m.getBucketLocation(w, region, bucket)
		return true
	case hasQuery(q, "tagging"):
		m.getBucketTagging(w, region, bucket)
		return true
	case hasQuery(q, "acl"):
		m.getBucketACL(w, region, bucket)
		return true
	case hasQuery(q, "policy"):
		if m.requireBucket(w, region, bucket) {
			WriteRESTError(w, http.StatusNotFound, "NoSuchBucketPolicy", "The bucket policy does not exist.")
		}
		return true
	case hasQuery(q, "cors"):
		if m.requireBucket(w, region, bucket) {
			WriteRESTError(w, http.StatusNotFound, "NoSuchCORSConfiguration", "The CORS configuration does not exist.")
		}
		return true
	case hasQuery(q, "website"):
		if m.requireBucket(w, region, bucket) {
			WriteRESTError(w, http.StatusNotFound, "NoSuchWebsiteConfiguration", "The specified bucket does not have a website configuration.")
		}
		return true
	case hasQuery(q, "versioning"):
		if m.requireBucket(w, region, bucket) {
			writeXML(w, http.StatusOK, versioningXML{XMLName: xml.Name{Local: "VersioningConfiguration"}, Xmlns: s3XMLNS})
		}
		return true
	case hasQuery(q, "accelerate"):
		if m.requireBucket(w, region, bucket) {
			writeXML(w, http.StatusOK, accelerateXML{XMLName: xml.Name{Local: "AccelerateConfiguration"}, Xmlns: s3XMLNS})
		}
		return true
	case hasQuery(q, "requestPayment"):
		if m.requireBucket(w, region, bucket) {
			writeXML(w, http.StatusOK, requestPaymentXML{XMLName: xml.Name{Local: "RequestPaymentConfiguration"}, Xmlns: s3XMLNS, Payer: "BucketOwner"})
		}
		return true
	case hasQuery(q, "logging"):
		if m.requireBucket(w, region, bucket) {
			writeXML(w, http.StatusOK, loggingXML{XMLName: xml.Name{Local: "BucketLoggingStatus"}, Xmlns: s3XMLNS})
		}
		return true
	case hasQuery(q, "lifecycle"):
		if m.requireBucket(w, region, bucket) {
			WriteRESTError(w, http.StatusNotFound, "NoSuchLifecycleConfiguration", "The lifecycle configuration does not exist.")
		}
		return true
	case hasQuery(q, "replication"):
		if m.requireBucket(w, region, bucket) {
			WriteRESTError(w, http.StatusNotFound, "ReplicationConfigurationNotFoundError", "The replication configuration was not found.")
		}
		return true
	case hasQuery(q, "encryption"):
		if m.requireBucket(w, region, bucket) {
			WriteRESTError(w, http.StatusNotFound, "ServerSideEncryptionConfigurationNotFoundError", "The server side encryption configuration was not found.")
		}
		return true
	case hasQuery(q, "object-lock"):
		if m.requireBucket(w, region, bucket) {
			WriteRESTError(w, http.StatusNotFound, "ObjectLockConfigurationNotFoundError", "Object Lock configuration does not exist for this bucket.")
		}
		return true
	case hasQuery(q, "publicAccessBlock"):
		if m.requireBucket(w, region, bucket) {
			WriteRESTError(w, http.StatusNotFound, "NoSuchPublicAccessBlockConfiguration", "The public access block configuration was not found.")
		}
		return true
	case hasQuery(q, "ownershipControls"):
		if m.requireBucket(w, region, bucket) {
			WriteRESTError(w, http.StatusNotFound, "OwnershipControlsNotFoundError", "The bucket ownership controls were not found.")
		}
		return true
	}
	return false
}

func (m *Manager) handleBucketPUT(w http.ResponseWriter, r *http.Request, region, bucket string, putBody []byte) bool {
	q := r.URL.Query()
	switch {
	case isNotificationSubrequest(r):
		m.putBucketNotification(w, r, region, bucket, putBody)
		return true
	case hasQuery(q, "tagging"):
		m.putBucketTagging(w, region, bucket, putBody)
		return true
	case hasQuery(q, "acl"):
		if m.requireBucket(w, region, bucket) {
			w.WriteHeader(http.StatusOK)
		}
		return true
	case bucketSubresourcePUT(q):
		WriteRESTError(w, http.StatusNotImplemented, "NotImplemented", "A header you provided implies functionality that is not implemented.")
		return true
	}
	return false
}

func (m *Manager) handleBucketDELETE(w http.ResponseWriter, r *http.Request, region, bucket string) bool {
	q := r.URL.Query()
	if hasQuery(q, "tagging") {
		m.deleteBucketTagging(w, region, bucket)
		return true
	}
	if bucketSubresourceDELETE(q) {
		if m.requireBucket(w, region, bucket) {
			w.WriteHeader(http.StatusNoContent)
		}
		return true
	}
	return false
}

func bucketSubresourcePUT(q url.Values) bool {
	for _, name := range []string{"policy", "cors", "website", "versioning", "accelerate", "requestPayment", "logging", "lifecycle", "replication", "encryption", "object-lock", "publicAccessBlock", "ownershipControls"} {
		if hasQuery(q, name) {
			return true
		}
	}
	return false
}

func bucketSubresourceDELETE(q url.Values) bool {
	for _, name := range []string{"policy", "cors", "website", "lifecycle", "replication", "encryption", "publicAccessBlock", "ownershipControls"} {
		if hasQuery(q, name) {
			return true
		}
	}
	return false
}

func (m *Manager) createBucketFromRequest(w http.ResponseWriter, r *http.Request, region, bucket string, putBody []byte) {
	tags := parseCreateBucketTags(putBody)
	if hdr := parseAmzTaggingHeader(r.Header.Get("x-amz-tagging")); len(hdr) > 0 {
		tags = mergeTags(tags, hdr)
	}
	err := m.CreateBucket(region, bucket)
	switch {
	case err == nil:
		if len(tags) > 0 {
			if serr := m.saveBucketTags(region, bucket, tags); serr != nil {
				WriteRESTError(w, http.StatusInternalServerError, "InternalError", serr.Error())
				return
			}
		}
		w.Header().Set("Location", "/"+bucket)
		w.WriteHeader(http.StatusOK)
	case errors.Is(err, ErrInvalidRegion):
		WriteRESTError(w, http.StatusBadRequest, "InvalidRequest", "The region is not valid.")
	case errors.Is(err, ErrInvalidBucketName):
		WriteRESTError(w, http.StatusBadRequest, "InvalidBucketName", "The specified bucket is not valid.")
	case errors.Is(err, ErrBucketAlreadyExists):
		WriteRESTError(w, http.StatusConflict, "BucketAlreadyOwnedByYou", "Your previous request to create the named bucket succeeded and you already own it.")
	default:
		WriteRESTError(w, http.StatusInternalServerError, "InternalError", err.Error())
	}
}

type createBucketConfigurationXML struct {
	LocationConstraint string   `xml:"LocationConstraint"`
	Tags               []tagXML `xml:"Tags>Tag"`
}

func parseCreateBucketTags(body []byte) []Tag {
	body = bytes.TrimSpace(body)
	if len(body) == 0 {
		return nil
	}
	var cfg createBucketConfigurationXML
	if err := xml.Unmarshal(body, &cfg); err != nil {
		return nil
	}
	return tagsFromXML(cfg.Tags)
}

func tagsFromXML(in []tagXML) []Tag {
	out := make([]Tag, 0, len(in))
	for _, t := range in {
		k := strings.TrimSpace(t.Key)
		if k == "" {
			continue
		}
		out = append(out, Tag{Key: k, Value: t.Value})
	}
	return cloneTags(out)
}

type locationConstraintXML struct {
	XMLName xml.Name `xml:"LocationConstraint"`
	Xmlns   string   `xml:"xmlns,attr"`
	Value   string   `xml:",chardata"`
}

func (m *Manager) getBucketLocation(w http.ResponseWriter, region, bucket string) {
	if !m.requireBucket(w, region, bucket) {
		return
	}
	loc := NormalizeRegion(region)
	if loc == DefaultRegion {
		loc = ""
	}
	writeXML(w, http.StatusOK, locationConstraintXML{Xmlns: s3XMLNS, Value: loc})
}

type taggingXML struct {
	XMLName xml.Name `xml:"Tagging"`
	Xmlns   string   `xml:"xmlns,attr,omitempty"`
	TagSet  []tagXML `xml:"TagSet>Tag"`
}

func tagsToXML(tags []Tag) []tagXML {
	out := make([]tagXML, 0, len(tags))
	for _, t := range tags {
		out = append(out, tagXML{Key: t.Key, Value: t.Value})
	}
	return out
}

func (m *Manager) getBucketTagging(w http.ResponseWriter, region, bucket string) {
	if !m.requireBucket(w, region, bucket) {
		return
	}
	tags, err := m.loadBucketTags(region, bucket)
	if err != nil {
		WriteRESTError(w, http.StatusInternalServerError, "InternalError", err.Error())
		return
	}
	writeXML(w, http.StatusOK, taggingXML{Xmlns: s3XMLNS, TagSet: tagsToXML(tags)})
}

func (m *Manager) putBucketTagging(w http.ResponseWriter, region, bucket string, body []byte) {
	if !m.requireBucket(w, region, bucket) {
		return
	}
	var x taggingXML
	if err := xml.Unmarshal(body, &x); err != nil {
		WriteRESTError(w, http.StatusBadRequest, "MalformedXML", "The XML you provided was not well-formed or did not validate against our published schema.")
		return
	}
	if err := m.saveBucketTags(region, bucket, tagsFromXML(x.TagSet)); err != nil {
		WriteRESTError(w, http.StatusInternalServerError, "InternalError", err.Error())
		return
	}
	w.WriteHeader(http.StatusOK)
}

func (m *Manager) deleteBucketTagging(w http.ResponseWriter, region, bucket string) {
	if !m.requireBucket(w, region, bucket) {
		return
	}
	if err := m.saveBucketTags(region, bucket, nil); err != nil {
		WriteRESTError(w, http.StatusInternalServerError, "InternalError", err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

type accessControlPolicyXML struct {
	XMLName           xml.Name      `xml:"AccessControlPolicy"`
	Xmlns             string        `xml:"xmlns,attr"`
	Owner             aclOwnerXML   `xml:"Owner"`
	AccessControlList []aclGrantXML `xml:"AccessControlList>Grant"`
}

type aclOwnerXML struct {
	ID          string `xml:"ID"`
	DisplayName string `xml:"DisplayName"`
}

type aclGrantXML struct {
	Grantee    aclGranteeXML `xml:"Grantee"`
	Permission string        `xml:"Permission"`
}

type aclGranteeXML struct {
	XMLNSXSI    string `xml:"xmlns:xsi,attr"`
	Type        string `xml:"xsi:type,attr"`
	ID          string `xml:"ID"`
	DisplayName string `xml:"DisplayName"`
}

func (m *Manager) getBucketACL(w http.ResponseWriter, region, bucket string) {
	if !m.requireBucket(w, region, bucket) {
		return
	}
	writeXML(w, http.StatusOK, accessControlPolicyXML{
		Xmlns: s3XMLNS,
		Owner: aclOwnerXML{ID: defaultCanonicalUser, DisplayName: "twister"},
		AccessControlList: []aclGrantXML{{
			Grantee: aclGranteeXML{
				XMLNSXSI:    "http://www.w3.org/2001/XMLSchema-instance",
				Type:        "CanonicalUser",
				ID:          defaultCanonicalUser,
				DisplayName: "twister",
			},
			Permission: "FULL_CONTROL",
		}},
	})
}

type versioningXML struct {
	XMLName xml.Name `xml:"VersioningConfiguration"`
	Xmlns   string   `xml:"xmlns,attr"`
	Status  string   `xml:"Status,omitempty"`
}

type accelerateXML struct {
	XMLName xml.Name `xml:"AccelerateConfiguration"`
	Xmlns   string   `xml:"xmlns,attr"`
	Status  string   `xml:"Status,omitempty"`
}

type requestPaymentXML struct {
	XMLName xml.Name `xml:"RequestPaymentConfiguration"`
	Xmlns   string   `xml:"xmlns,attr"`
	Payer   string   `xml:"Payer"`
}

type loggingXML struct {
	XMLName xml.Name `xml:"BucketLoggingStatus"`
	Xmlns   string   `xml:"xmlns,attr"`
}

package sts

import (
	"bytes"
	"encoding/xml"
	"net/http"
	"net/url"
	"strings"
)

const (
	xmlNS        = "https://sts.amazonaws.com/doc/2011-06-15/"
	queryVersion = "2011-06-15"
	accountID    = "000000000000"
	defaultUser  = "default"
)

// Service handles STS Query API requests (form-encoded) after SigV4 verification.
type Service struct{}

// New returns an STS service.
func New() *Service {
	return &Service{}
}

// Handle implements the STS portion of the AWS single-endpoint flow (POST /, form body).
func (s *Service) Handle(w http.ResponseWriter, r *http.Request, body []byte, requestID string) {
	if s == nil {
		http.Error(w, "not configured", http.StatusInternalServerError)
		return
	}
	ct := r.Header.Get("Content-Type")
	if !strings.HasPrefix(strings.ToLower(ct), "application/x-www-form-urlencoded") {
		writeXMLError(w, http.StatusBadRequest, "InvalidParameterValue", "Content-Type must be application/x-www-form-urlencoded", requestID)
		return
	}
	q, err := url.ParseQuery(string(body))
	if err != nil {
		writeXMLError(w, http.StatusBadRequest, "MalformedQueryString", "invalid form body", requestID)
		return
	}
	if v := q.Get("Version"); v != "" && v != queryVersion {
		writeXMLError(w, http.StatusBadRequest, "InvalidParameterValue", "unsupported Version "+v, requestID)
		return
	}
	switch strings.TrimSpace(q.Get("Action")) {
	case "GetCallerIdentity":
		s.getCallerIdentity(w, r, requestID)
	case "":
		writeXMLError(w, http.StatusBadRequest, "MissingAction", "Action is required", requestID)
	default:
		writeXMLError(w, http.StatusBadRequest, "InvalidAction", "unsupported Action "+q.Get("Action"), requestID)
	}
}

func (s *Service) getCallerIdentity(w http.ResponseWriter, r *http.Request, requestID string) {
	ak := accessKeyFromRequest(r)
	if ak == "" {
		ak = defaultUser
	}
	resp := getCallerIdentityResponse{
		XMLName: xml.Name{Local: "GetCallerIdentityResponse"},
		Xmlns:   xmlNS,
		GetCallerIdentityResult: getCallerIdentityResult{
			Arn:     "arn:aws:iam::" + accountID + ":user/" + defaultUser,
			UserId:  ak,
			Account: accountID,
		},
		ResponseMetadata: responseMetadata{RequestId: requestID},
	}
	var buf bytes.Buffer
	buf.WriteString(xml.Header)
	enc := xml.NewEncoder(&buf)
	enc.Indent("", "  ")
	if err := enc.Encode(resp); err != nil {
		writeXMLError(w, http.StatusInternalServerError, "InternalFailure", err.Error(), requestID)
		return
	}
	_ = enc.Flush()
	w.Header().Set("Content-Type", "text/xml; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(buf.Bytes())
}

func accessKeyFromRequest(r *http.Request) string {
	if r == nil {
		return ""
	}
	auth := r.Header.Get("Authorization")
	for _, part := range strings.Split(auth, ",") {
		part = strings.TrimSpace(part)
		part = strings.TrimPrefix(part, "AWS4-HMAC-SHA256 ")
		if !strings.HasPrefix(part, "Credential=") {
			continue
		}
		cred := strings.TrimPrefix(part, "Credential=")
		ak, _, _ := strings.Cut(cred, "/")
		return strings.TrimSpace(ak)
	}
	return ""
}

type getCallerIdentityResponse struct {
	XMLName                 xml.Name                `xml:"GetCallerIdentityResponse"`
	Xmlns                   string                  `xml:"xmlns,attr"`
	GetCallerIdentityResult getCallerIdentityResult `xml:"GetCallerIdentityResult"`
	ResponseMetadata        responseMetadata        `xml:"ResponseMetadata"`
}

type getCallerIdentityResult struct {
	Arn     string `xml:"Arn"`
	UserId  string `xml:"UserId"`
	Account string `xml:"Account"`
}

type responseMetadata struct {
	RequestId string `xml:"RequestId"`
}

type errRespXML struct {
	XMLName   xml.Name `xml:"ErrorResponse"`
	Xmlns     string   `xml:"xmlns,attr"`
	Error     errBody  `xml:"Error"`
	RequestId string   `xml:"RequestId"`
}

type errBody struct {
	Type    string `xml:"Type"`
	Code    string `xml:"Code"`
	Message string `xml:"Message"`
}

func writeXMLError(w http.ResponseWriter, status int, code, message, requestID string) {
	w.Header().Set("Content-Type", "text/xml; charset=utf-8")
	w.WriteHeader(status)
	er := errRespXML{
		XMLName: xml.Name{Local: "ErrorResponse"},
		Xmlns:   xmlNS,
		Error: errBody{
			Type:    "Sender",
			Code:    code,
			Message: message,
		},
		RequestId: requestID,
	}
	var buf bytes.Buffer
	buf.WriteString(xml.Header)
	enc := xml.NewEncoder(&buf)
	_ = enc.Encode(&er)
	_ = enc.Flush()
	_, _ = w.Write(buf.Bytes())
}

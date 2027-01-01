package iam

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/wewantthefunk/twister-aws/internal/credentials"
)

// Service handles IAM Query API requests (form-encoded) after SigV4 verification.
type Service struct {
	Provider *credentials.Provider
	store    *store
}

// New returns an IAM service that persists users and access keys next to credentials.csv.
func New(provider *credentials.Provider) *Service {
	s := &Service{Provider: provider}
	path := ""
	if provider != nil {
		if csv := provider.CredentialCSVPath(); csv != "" {
			path = filepath.Join(filepath.Dir(csv), "iam.json")
		}
	}
	s.store = newStore(path)
	_ = s.store.load(provider)
	return s
}

// Reload reloads iam.json and re-syncs credential metadata. Used by /refresh.
func (s *Service) Reload() error {
	if s == nil || s.store == nil {
		return nil
	}
	return s.store.load(s.Provider)
}

const xmlNS = "https://iam.amazonaws.com/doc/2010-05-08/"

// Handle implements the IAM portion of the AWS single-endpoint flow (POST /, form body).
func (s *Service) Handle(w http.ResponseWriter, r *http.Request, body []byte, requestID string) {
	if s == nil || s.Provider == nil {
		http.Error(w, "not configured", http.StatusInternalServerError)
		return
	}
	if s.store == nil {
		s.store = newStore("")
		_ = s.store.load(s.Provider)
	}

	ct := r.Header.Get("Content-Type")
	if !isFormCT(ct) {
		writeXMLError(w, http.StatusBadRequest, "InvalidParameterValue", "Content-Type must be application/x-www-form-urlencoded", requestID)
		return
	}

	q, err := url.ParseQuery(string(body))
	if err != nil {
		writeXMLError(w, http.StatusBadRequest, "MalformedQueryString", "invalid form body", requestID)
		return
	}
	if v := q.Get("Version"); v != "" && v != "2010-05-08" {
		writeXMLError(w, http.StatusBadRequest, "InvalidInput", fmt.Sprintf("unsupported Version %q (expected 2010-05-08)", v), requestID)
		return
	}

	switch strings.TrimSpace(q.Get("Action")) {
	case "CreateAccessKey":
		s.createAccessKey(w, r, q, requestID)
	case "ListAccessKeys":
		s.listAccessKeys(w, r, q, requestID)
	case "DeleteAccessKey":
		s.deleteAccessKey(w, r, q, requestID)
	case "UpdateAccessKey":
		s.updateAccessKey(w, r, q, requestID)
	case "GetAccessKeyLastUsed":
		s.getAccessKeyLastUsed(w, q, requestID)
	case "CreateUser":
		s.createUser(w, q, requestID)
	case "ListUsers":
		s.listUsers(w, q, requestID)
	case "GetUser":
		s.getUser(w, r, q, requestID)
	case "DeleteUser":
		s.deleteUser(w, q, requestID)
	case "UpdateUser":
		s.updateUser(w, q, requestID)
	case "ListUserTags":
		s.listUserTags(w, q, requestID)
	case "TagUser":
		s.tagUser(w, q, requestID)
	case "UntagUser":
		s.untagUser(w, q, requestID)
	case "ListGroupsForUser":
		s.requireUserThenEmptyList(w, q, "ListGroupsForUserResponse", "ListGroupsForUserResult", "Groups", requestID)
	case "ListUserPolicies":
		s.requireUserThenEmptyNames(w, q, "ListUserPoliciesResponse", "ListUserPoliciesResult", "PolicyNames", requestID)
	case "ListAttachedUserPolicies":
		s.requireUserThenEmptyList(w, q, "ListAttachedUserPoliciesResponse", "ListAttachedUserPoliciesResult", "AttachedPolicies", requestID)
	case "ListSSHPublicKeys":
		s.requireUserThenEmptyList(w, q, "ListSSHPublicKeysResponse", "ListSSHPublicKeysResult", "SSHPublicKeys", requestID)
	case "ListMFADevices":
		s.requireUserThenEmptyList(w, q, "ListMFADevicesResponse", "ListMFADevicesResult", "MFADevices", requestID)
	case "ListSigningCertificates":
		s.requireUserThenEmptyList(w, q, "ListSigningCertificatesResponse", "ListSigningCertificatesResult", "Certificates", requestID)
	case "ListServiceSpecificCredentials":
		s.requireUserThenEmptyList(w, q, "ListServiceSpecificCredentialsResponse", "ListServiceSpecificCredentialsResult", "ServiceSpecificCredentials", requestID)
	case "GetLoginProfile":
		s.getLoginProfile(w, q, requestID)
	default:
		act := q.Get("Action")
		if act == "" {
			writeXMLError(w, http.StatusBadRequest, "InvalidQueryParameter", "Action is required", requestID)
			return
		}
		writeXMLError(w, http.StatusBadRequest, "InvalidAction", "unsupported Action "+act, requestID)
	}
}

func isFormCT(ct string) bool {
	ct = strings.ToLower(ct)
	return strings.HasPrefix(ct, "application/x-www-form-urlencoded")
}

// IsBootstrapCreateAccessKey reports whether the request looks like IAM CreateAccessKey on the Query API.
// The router uses it when the credential allowlist is empty: SigV4 cannot be verified without a known secret,
// so the first key is created without a prior server-side key (same as “no secrets file” for empty stores).
func IsBootstrapCreateAccessKey(r *http.Request, body []byte) bool {
	if r == nil || !isFormCT(r.Header.Get("Content-Type")) {
		return false
	}
	q, err := url.ParseQuery(string(body))
	if err != nil {
		return false
	}
	return strings.TrimSpace(q.Get("Action")) == "CreateAccessKey"
}

func (s *Service) createAccessKey(w http.ResponseWriter, r *http.Request, q url.Values, requestID string) {
	userName := strings.TrimSpace(q.Get("UserName"))
	if userName == "" {
		userName = s.callerUser(r)
	}
	if _, err := s.store.getUser(userName); err != nil {
		writeStoreError(w, err, "The user with name "+userName+" cannot be found.", requestID)
		return
	}
	accessKey, secret, err := newKeyPair()
	if err != nil {
		writeXMLError(w, http.StatusInternalServerError, "ServiceFailure", err.Error(), requestID)
		return
	}
	meta, err := s.store.addKey(userName, accessKey)
	if err != nil {
		writeStoreError(w, err, limitOrUserMessage(err, userName), requestID)
		return
	}
	if err := s.Provider.AddAccessKeyAndPersist(accessKey, secret); err != nil {
		_ = s.store.deleteKey(userName, accessKey)
		writeXMLError(w, http.StatusInternalServerError, "ServiceFailure", err.Error(), requestID)
		return
	}

	resp := createAccessKeyResult{
		XMLName: xml.Name{Local: "CreateAccessKeyResponse"},
		Xmlns:   xmlNS,
		CreateAccessKeyResult: cakrInner{
			AccessKey: keyXML{
				UserName:        userName,
				AccessKeyId:     accessKey,
				Status:          meta.Status,
				SecretAccessKey: secret,
				CreateDate:      meta.CreateDate,
			},
		},
		ResponseMetadata: responseMetadata{RequestId: requestID},
	}
	writeXML(w, resp, requestID)
}

func (s *Service) listAccessKeys(w http.ResponseWriter, r *http.Request, q url.Values, requestID string) {
	userName := strings.TrimSpace(q.Get("UserName"))
	if userName == "" {
		userName = s.callerUser(r)
	}
	keys, err := s.store.listUserKeys(userName)
	if err != nil {
		writeStoreError(w, err, "The user with name "+userName+" cannot be found.", requestID)
		return
	}
	members := make([]accessKeyMetadataXML, 0, len(keys))
	for _, k := range keys {
		members = append(members, accessKeyMetadataXML{
			UserName:    k.UserName,
			AccessKeyId: k.AccessKeyID,
			Status:      k.Status,
			CreateDate:  k.CreateDate,
		})
	}
	writeXML(w, listAccessKeysResponse{
		Xmlns: xmlNS,
		Result: listAccessKeysResult{
			AccessKeyMetadata: members,
			IsTruncated:       false,
		},
		ResponseMetadata: responseMetadata{RequestId: requestID},
	}, requestID)
}

func (s *Service) deleteAccessKey(w http.ResponseWriter, r *http.Request, q url.Values, requestID string) {
	ak := strings.TrimSpace(q.Get("AccessKeyId"))
	if ak == "" {
		writeXMLError(w, http.StatusBadRequest, "InvalidInput", "AccessKeyId is required", requestID)
		return
	}
	userName := strings.TrimSpace(q.Get("UserName"))
	if userName == "" {
		userName = s.callerUser(r)
	}
	if err := s.store.deleteKey(userName, ak); err != nil {
		writeStoreError(w, err, "The Access Key with id "+ak+" cannot be found.", requestID)
		return
	}
	if err := s.Provider.DeleteAccessKeyAndPersist(ak); err != nil {
		writeXMLError(w, http.StatusInternalServerError, "ServiceFailure", err.Error(), requestID)
		return
	}
	writeXML(w, simpleResponse{XMLName: xml.Name{Local: "DeleteAccessKeyResponse"}, Xmlns: xmlNS, ResponseMetadata: responseMetadata{RequestId: requestID}}, requestID)
}

func (s *Service) updateAccessKey(w http.ResponseWriter, r *http.Request, q url.Values, requestID string) {
	ak := strings.TrimSpace(q.Get("AccessKeyId"))
	status := strings.TrimSpace(q.Get("Status"))
	userName := strings.TrimSpace(q.Get("UserName"))
	if userName == "" {
		userName = s.callerUser(r)
	}
	if err := s.store.updateKeyStatus(userName, ak, status); err != nil {
		writeStoreError(w, err, "The Access Key with id "+ak+" cannot be found.", requestID)
		return
	}
	s.Provider.SetAccessKeyDisabled(ak, status != "Active")
	writeXML(w, simpleResponse{XMLName: xml.Name{Local: "UpdateAccessKeyResponse"}, Xmlns: xmlNS, ResponseMetadata: responseMetadata{RequestId: requestID}}, requestID)
}

func (s *Service) getAccessKeyLastUsed(w http.ResponseWriter, q url.Values, requestID string) {
	ak := strings.TrimSpace(q.Get("AccessKeyId"))
	k, err := s.store.getKey(ak)
	if err != nil {
		writeStoreError(w, err, "The Access Key with id "+ak+" cannot be found.", requestID)
		return
	}
	writeXML(w, getAccessKeyLastUsedResponse{
		Xmlns: xmlNS,
		Result: getAccessKeyLastUsedResult{
			UserName: k.UserName,
			AccessKeyLastUsed: accessKeyLastUsedXML{
				ServiceName: "N/A",
				Region:      "N/A",
			},
		},
		ResponseMetadata: responseMetadata{RequestId: requestID},
	}, requestID)
}

func (s *Service) createUser(w http.ResponseWriter, q url.Values, requestID string) {
	name := strings.TrimSpace(q.Get("UserName"))
	path := strings.TrimSpace(q.Get("Path"))
	u, err := s.store.createUser(name, path, parseTags(q))
	if err != nil {
		msg := "Invalid user name"
		if errors.Is(err, errEntityAlreadyExists) {
			msg = "User with name " + name + " already exists."
		}
		writeStoreError(w, err, msg, requestID)
		return
	}
	writeXML(w, createUserResponse{
		Xmlns:            xmlNS,
		Result:           userResult{User: userXMLFrom(u)},
		ResponseMetadata: responseMetadata{RequestId: requestID},
	}, requestID)
}

func (s *Service) listUsers(w http.ResponseWriter, q url.Values, requestID string) {
	prefix := strings.TrimSpace(q.Get("PathPrefix"))
	if prefix == "" {
		prefix = defaultPath
	}
	if !validPathPrefix(prefix) {
		writeXMLError(w, http.StatusBadRequest, "ValidationError", "The specified value for PathPrefix is invalid.", requestID)
		return
	}
	maxItems := 100
	if raw := strings.TrimSpace(q.Get("MaxItems")); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > 1000 {
			writeXMLError(w, http.StatusBadRequest, "ValidationError", "MaxItems must be between 1 and 1000.", requestID)
			return
		}
		maxItems = n
	}
	marker := strings.TrimSpace(q.Get("Marker"))

	users := s.store.listUsers()
	filtered := make([]userRecord, 0, len(users))
	for _, u := range users {
		if !strings.HasPrefix(u.Path, prefix) {
			continue
		}
		if marker != "" && u.Name <= marker {
			continue
		}
		filtered = append(filtered, u)
	}

	truncated := false
	nextMarker := ""
	if len(filtered) > maxItems {
		truncated = true
		filtered = filtered[:maxItems]
		nextMarker = filtered[len(filtered)-1].Name
	}

	members := make([]listUserXML, 0, len(filtered))
	for i := range filtered {
		u := userXMLFrom(&filtered[i])
		members = append(members, listUserXML{
			Path:       u.Path,
			UserName:   u.UserName,
			UserId:     u.UserId,
			Arn:        u.Arn,
			CreateDate: u.CreateDate,
		})
	}
	writeXML(w, listUsersResponse{
		Xmlns: xmlNS,
		Result: listUsersResult{
			Users:       members,
			IsTruncated: truncated,
			Marker:      nextMarker,
		},
		ResponseMetadata: responseMetadata{RequestId: requestID},
	}, requestID)
}

func (s *Service) getUser(w http.ResponseWriter, r *http.Request, q url.Values, requestID string) {
	name := strings.TrimSpace(q.Get("UserName"))
	if name == "" {
		name = s.callerUser(r)
	}
	u, err := s.store.getUser(name)
	if err != nil {
		writeStoreError(w, err, "The user with name "+name+" cannot be found.", requestID)
		return
	}
	writeXML(w, getUserResponse{
		Xmlns:            xmlNS,
		Result:           userResult{User: userXMLFrom(u)},
		ResponseMetadata: responseMetadata{RequestId: requestID},
	}, requestID)
}

func (s *Service) deleteUser(w http.ResponseWriter, q url.Values, requestID string) {
	name := strings.TrimSpace(q.Get("UserName"))
	if err := s.store.deleteUser(name); err != nil {
		msg := "The user with name " + name + " cannot be found."
		if errors.Is(err, errDeleteConflict) {
			msg = "Cannot delete entity, must delete access keys first."
		}
		writeStoreError(w, err, msg, requestID)
		return
	}
	writeXML(w, simpleResponse{XMLName: xml.Name{Local: "DeleteUserResponse"}, Xmlns: xmlNS, ResponseMetadata: responseMetadata{RequestId: requestID}}, requestID)
}

func (s *Service) updateUser(w http.ResponseWriter, q url.Values, requestID string) {
	name := strings.TrimSpace(q.Get("UserName"))
	if err := s.store.updateUser(name, strings.TrimSpace(q.Get("NewUserName")), strings.TrimSpace(q.Get("NewPath"))); err != nil {
		writeStoreError(w, err, "The user with name "+name+" cannot be found.", requestID)
		return
	}
	writeXML(w, simpleResponse{XMLName: xml.Name{Local: "UpdateUserResponse"}, Xmlns: xmlNS, ResponseMetadata: responseMetadata{RequestId: requestID}}, requestID)
}

func (s *Service) listUserTags(w http.ResponseWriter, q url.Values, requestID string) {
	name := strings.TrimSpace(q.Get("UserName"))
	u, err := s.store.getUser(name)
	if err != nil {
		writeStoreError(w, err, "The user with name "+name+" cannot be found.", requestID)
		return
	}
	keys := make([]string, 0, len(u.Tags))
	for k := range u.Tags {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	members := make([]tagXML, 0, len(keys))
	for _, k := range keys {
		members = append(members, tagXML{Key: k, Value: u.Tags[k]})
	}
	writeXML(w, listUserTagsResponse{
		Xmlns: xmlNS,
		Result: listUserTagsResult{
			Tags:        members,
			IsTruncated: false,
		},
		ResponseMetadata: responseMetadata{RequestId: requestID},
	}, requestID)
}

func (s *Service) tagUser(w http.ResponseWriter, q url.Values, requestID string) {
	name := strings.TrimSpace(q.Get("UserName"))
	if err := s.store.tagUser(name, parseTags(q)); err != nil {
		writeStoreError(w, err, "The user with name "+name+" cannot be found.", requestID)
		return
	}
	writeXML(w, simpleResponse{XMLName: xml.Name{Local: "TagUserResponse"}, Xmlns: xmlNS, ResponseMetadata: responseMetadata{RequestId: requestID}}, requestID)
}

func (s *Service) untagUser(w http.ResponseWriter, q url.Values, requestID string) {
	name := strings.TrimSpace(q.Get("UserName"))
	if err := s.store.untagUser(name, parseTagKeys(q)); err != nil {
		writeStoreError(w, err, "The user with name "+name+" cannot be found.", requestID)
		return
	}
	writeXML(w, simpleResponse{XMLName: xml.Name{Local: "UntagUserResponse"}, Xmlns: xmlNS, ResponseMetadata: responseMetadata{RequestId: requestID}}, requestID)
}

func (s *Service) requireUserThenEmptyList(w http.ResponseWriter, q url.Values, respName, resultName, listName, requestID string) {
	name := strings.TrimSpace(q.Get("UserName"))
	if name == "" {
		name = defaultUser
	}
	if _, err := s.store.getUser(name); err != nil {
		writeStoreError(w, err, "The user with name "+name+" cannot be found.", requestID)
		return
	}
	var buf bytes.Buffer
	buf.WriteString(xml.Header)
	fmt.Fprintf(&buf, "<%s xmlns=%q>\n  <%s>\n    <%s></%s>\n    <IsTruncated>false</IsTruncated>\n  </%s>\n  <ResponseMetadata><RequestId>%s</RequestId></ResponseMetadata>\n</%s>\n",
		respName, xmlNS, resultName, listName, listName, resultName, requestID, respName)
	w.Header().Set("Content-Type", "text/xml; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(buf.Bytes())
}

func (s *Service) requireUserThenEmptyNames(w http.ResponseWriter, q url.Values, respName, resultName, listName, requestID string) {
	s.requireUserThenEmptyList(w, q, respName, resultName, listName, requestID)
}

func (s *Service) getLoginProfile(w http.ResponseWriter, q url.Values, requestID string) {
	name := strings.TrimSpace(q.Get("UserName"))
	if _, err := s.store.getUser(name); err != nil {
		writeStoreError(w, err, "The user with name "+name+" cannot be found.", requestID)
		return
	}
	writeXMLError(w, http.StatusNotFound, "NoSuchEntity", "Login Profile for User "+name+" cannot be found.", requestID)
}

func (s *Service) callerUser(r *http.Request) string {
	ak := accessKeyFromRequest(r)
	if ak == "" {
		return defaultUser
	}
	return s.store.userForKey(ak)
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

func parseTags(q url.Values) map[string]string {
	out := map[string]string{}
	for i := 1; i <= 50; i++ {
		k := q.Get("Tags.member." + strconv.Itoa(i) + ".Key")
		if k == "" {
			continue
		}
		out[k] = q.Get("Tags.member." + strconv.Itoa(i) + ".Value")
	}
	return out
}

func parseTagKeys(q url.Values) []string {
	var keys []string
	for i := 1; i <= 50; i++ {
		k := q.Get("TagKeys.member." + strconv.Itoa(i))
		if k == "" {
			continue
		}
		keys = append(keys, k)
	}
	return keys
}

func limitOrUserMessage(err error, userName string) string {
	if errors.Is(err, errLimitExceeded) {
		return "Cannot exceed quota for AccessKeysPerUser: 2"
	}
	return "The user with name " + userName + " cannot be found."
}

func writeStoreError(w http.ResponseWriter, err error, message, requestID string) {
	switch {
	case errors.Is(err, errNoSuchEntity):
		writeXMLError(w, http.StatusNotFound, "NoSuchEntity", message, requestID)
	case errors.Is(err, errEntityAlreadyExists):
		writeXMLError(w, http.StatusConflict, "EntityAlreadyExists", message, requestID)
	case errors.Is(err, errDeleteConflict):
		writeXMLError(w, http.StatusConflict, "DeleteConflict", message, requestID)
	case errors.Is(err, errLimitExceeded):
		writeXMLError(w, http.StatusConflict, "LimitExceeded", message, requestID)
	case errors.Is(err, errInvalidInput):
		writeXMLError(w, http.StatusBadRequest, "InvalidInput", message, requestID)
	default:
		writeXMLError(w, http.StatusInternalServerError, "ServiceFailure", err.Error(), requestID)
	}
}

// newKeyPair returns an access key (AKIA + 16 hex) and 40 character secret.
func newKeyPair() (accessKeyID, secretAccessKey string, err error) {
	ak, err := randomAKIA()
	if err != nil {
		return "", "", err
	}
	sk, err := randomSecret40()
	if err != nil {
		return "", "", err
	}
	return ak, sk, nil
}

func randomAKIA() (string, error) {
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return "AKIA" + strings.ToUpper(hex.EncodeToString(b)), nil
}

func randomSecret40() (string, error) {
	b := make([]byte, 30)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawStdEncoding.EncodeToString(b), nil
}

type createAccessKeyResult struct {
	XMLName               xml.Name         `xml:"CreateAccessKeyResponse"`
	Xmlns                 string           `xml:"xmlns,attr"`
	CreateAccessKeyResult cakrInner        `xml:"CreateAccessKeyResult"`
	ResponseMetadata      responseMetadata `xml:"ResponseMetadata"`
}

type cakrInner struct {
	AccessKey keyXML `xml:"AccessKey"`
}

type keyXML struct {
	UserName        string    `xml:"UserName"`
	AccessKeyId     string    `xml:"AccessKeyId"`
	Status          string    `xml:"Status"`
	SecretAccessKey string    `xml:"SecretAccessKey"`
	CreateDate      time.Time `xml:"CreateDate"`
}

type accessKeyMetadataXML struct {
	UserName    string    `xml:"UserName"`
	AccessKeyId string    `xml:"AccessKeyId"`
	Status      string    `xml:"Status"`
	CreateDate  time.Time `xml:"CreateDate"`
}

type listAccessKeysResponse struct {
	XMLName          xml.Name             `xml:"ListAccessKeysResponse"`
	Xmlns            string               `xml:"xmlns,attr"`
	Result           listAccessKeysResult `xml:"ListAccessKeysResult"`
	ResponseMetadata responseMetadata     `xml:"ResponseMetadata"`
}

type listAccessKeysResult struct {
	AccessKeyMetadata []accessKeyMetadataXML `xml:"AccessKeyMetadata>member"`
	IsTruncated       bool                   `xml:"IsTruncated"`
}

type getAccessKeyLastUsedResponse struct {
	XMLName          xml.Name                   `xml:"GetAccessKeyLastUsedResponse"`
	Xmlns            string                     `xml:"xmlns,attr"`
	Result           getAccessKeyLastUsedResult `xml:"GetAccessKeyLastUsedResult"`
	ResponseMetadata responseMetadata           `xml:"ResponseMetadata"`
}

type getAccessKeyLastUsedResult struct {
	UserName          string               `xml:"UserName"`
	AccessKeyLastUsed accessKeyLastUsedXML `xml:"AccessKeyLastUsed"`
}

type accessKeyLastUsedXML struct {
	ServiceName string `xml:"ServiceName"`
	Region      string `xml:"Region"`
}

type createUserResponse struct {
	XMLName          xml.Name         `xml:"CreateUserResponse"`
	Xmlns            string           `xml:"xmlns,attr"`
	Result           userResult       `xml:"CreateUserResult"`
	ResponseMetadata responseMetadata `xml:"ResponseMetadata"`
}

type getUserResponse struct {
	XMLName          xml.Name         `xml:"GetUserResponse"`
	Xmlns            string           `xml:"xmlns,attr"`
	Result           userResult       `xml:"GetUserResult"`
	ResponseMetadata responseMetadata `xml:"ResponseMetadata"`
}

type listUsersResponse struct {
	XMLName          xml.Name         `xml:"ListUsersResponse"`
	Xmlns            string           `xml:"xmlns,attr"`
	Result           listUsersResult  `xml:"ListUsersResult"`
	ResponseMetadata responseMetadata `xml:"ResponseMetadata"`
}

type listUsersResult struct {
	Users       []listUserXML `xml:"Users>member"`
	IsTruncated bool          `xml:"IsTruncated"`
	Marker      string        `xml:"Marker,omitempty"`
}

type listUserXML struct {
	Path       string    `xml:"Path"`
	UserName   string    `xml:"UserName"`
	UserId     string    `xml:"UserId"`
	Arn        string    `xml:"Arn"`
	CreateDate time.Time `xml:"CreateDate"`
}

type userResult struct {
	User userXML `xml:"User"`
}

type userXML struct {
	Path       string    `xml:"Path"`
	UserName   string    `xml:"UserName"`
	UserId     string    `xml:"UserId"`
	Arn        string    `xml:"Arn"`
	CreateDate time.Time `xml:"CreateDate"`
	Tags       []tagXML  `xml:"Tags>member,omitempty"`
}

func userXMLFrom(u *userRecord) userXML {
	keys := make([]string, 0, len(u.Tags))
	for k := range u.Tags {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	tags := make([]tagXML, 0, len(keys))
	for _, k := range keys {
		tags = append(tags, tagXML{Key: k, Value: u.Tags[k]})
	}
	return userXML{
		Path:       u.Path,
		UserName:   u.Name,
		UserId:     u.UserID,
		Arn:        userARN(u),
		CreateDate: u.CreateDate,
		Tags:       tags,
	}
}

type listUserTagsResponse struct {
	XMLName          xml.Name           `xml:"ListUserTagsResponse"`
	Xmlns            string             `xml:"xmlns,attr"`
	Result           listUserTagsResult `xml:"ListUserTagsResult"`
	ResponseMetadata responseMetadata   `xml:"ResponseMetadata"`
}

type listUserTagsResult struct {
	Tags        []tagXML `xml:"Tags>member"`
	IsTruncated bool     `xml:"IsTruncated"`
}

type tagXML struct {
	Key   string `xml:"Key"`
	Value string `xml:"Value"`
}

type simpleResponse struct {
	XMLName          xml.Name
	Xmlns            string           `xml:"xmlns,attr"`
	ResponseMetadata responseMetadata `xml:"ResponseMetadata"`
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

func writeXML(w http.ResponseWriter, v any, requestID string) {
	var buf bytes.Buffer
	buf.WriteString(xml.Header)
	enc := xml.NewEncoder(&buf)
	enc.Indent("", "  ")
	if err := enc.Encode(v); err != nil {
		writeXMLError(w, http.StatusInternalServerError, "ServiceFailure", err.Error(), requestID)
		return
	}
	_ = enc.Flush()
	w.Header().Set("Content-Type", "text/xml; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(buf.Bytes())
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

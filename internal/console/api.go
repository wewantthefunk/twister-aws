package console

import (
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/wewantthefunk/twister-aws/internal/paramstore"
	"github.com/wewantthefunk/twister-aws/internal/secretstore"
)

func (s *Server) routeAPI(w http.ResponseWriter, r *http.Request) {
	path := r.URL.Path
	switch {
	case path == "/console/api/overview" && r.Method == http.MethodGet:
		s.handleOverview(w, r)
	case path == "/console/api/refresh" && r.Method == http.MethodPost:
		s.handleRefresh(w, r)
	case path == "/console/api/secrets" && r.Method == http.MethodGet:
		s.handleListSecrets(w, r)
	case path == "/console/api/secrets" && r.Method == http.MethodPost:
		s.handleCreateSecret(w, r)
	case path == "/console/api/secrets/reveal" && r.Method == http.MethodPost:
		s.handleRevealSecret(w, r)
	case path == "/console/api/secrets" && r.Method == http.MethodDelete:
		s.handleDeleteSecret(w, r)
	case path == "/console/api/parameters" && r.Method == http.MethodGet:
		s.handleListParameters(w, r)
	case path == "/console/api/parameters" && r.Method == http.MethodPost:
		s.handlePutParameter(w, r)
	case path == "/console/api/parameters/reveal" && r.Method == http.MethodPost:
		s.handleRevealParameter(w, r)
	case path == "/console/api/parameters" && r.Method == http.MethodDelete:
		s.handleDeleteParameter(w, r)
	case path == "/console/api/iam/users" && r.Method == http.MethodGet:
		s.handleListUsers(w, r)
	case path == "/console/api/iam/users" && r.Method == http.MethodPost:
		s.handleCreateUser(w, r)
	case path == "/console/api/iam/users" && r.Method == http.MethodDelete:
		s.handleDeleteUser(w, r)
	case path == "/console/api/iam/keys" && r.Method == http.MethodGet:
		s.handleListKeys(w, r)
	case path == "/console/api/iam/keys" && r.Method == http.MethodPost:
		s.handleCreateKey(w, r)
	case path == "/console/api/iam/keys" && r.Method == http.MethodPatch:
		s.handlePatchKey(w, r)
	case path == "/console/api/iam/keys" && r.Method == http.MethodDelete:
		s.handleDeleteKey(w, r)
	case path == "/console/api/s3/buckets" && r.Method == http.MethodGet:
		s.handleListBuckets(w, r)
	case path == "/console/api/s3/buckets" && r.Method == http.MethodPost:
		s.handleCreateBucket(w, r)
	case path == "/console/api/s3/buckets" && r.Method == http.MethodDelete:
		s.handleDeleteBucket(w, r)
	case path == "/console/api/s3/objects" && r.Method == http.MethodGet:
		s.handleListObjects(w, r)
	case path == "/console/api/s3/objects" && r.Method == http.MethodDelete:
		s.handleDeleteObject(w, r)
	case path == "/console/api/sqs/queues" && r.Method == http.MethodGet:
		s.handleListQueues(w, r)
	case path == "/console/api/sqs/queues" && r.Method == http.MethodPost:
		s.handleCreateQueue(w, r)
	case path == "/console/api/sqs/queues" && r.Method == http.MethodDelete:
		s.handleDeleteQueue(w, r)
	case path == "/console/api/lambda/functions" && r.Method == http.MethodGet:
		s.handleListFunctions(w, r)
	case path == "/console/api/lambda/functions" && r.Method == http.MethodDelete:
		s.handleDeleteFunction(w, r)
	case path == "/console/api/ec2" && r.Method == http.MethodGet:
		s.handleEC2(w, r)
	default:
		writeJSON(w, http.StatusNotFound, map[string]any{"ok": false, "error": "not found"})
	}
}

func (s *Server) handleOverview(w http.ResponseWriter, r *http.Request) {
	out := map[string]any{"ok": true}
	if s.Secrets != nil {
		out["secrets"] = s.Secrets.Count()
	}
	if s.Parameters != nil {
		out["parameters"] = s.Parameters.Count()
	}
	if s.AccessKeyCount != nil {
		out["accessKeys"] = s.AccessKeyCount()
	}
	if s.IAM != nil {
		out["iamUsers"] = len(s.IAM.ConsoleUsers())
	}
	if s.S3 != nil {
		if buckets, err := s.S3.ListBuckets(); err == nil {
			out["buckets"] = len(buckets)
		}
	}
	if s.SQS != nil {
		n := 0
		if regions, err := s.SQS.ListRegions(); err == nil {
			for _, region := range regions {
				names, err := s.SQS.ListQueues(region, "")
				if err == nil {
					n += len(names)
				}
			}
		}
		out["queues"] = n
	}
	if s.Lambda != nil && s.Lambda.Reg != nil {
		if names, err := s.Lambda.Reg.List(); err == nil {
			out["functions"] = len(names)
		}
	}
	if s.EC2 != nil {
		snap := s.EC2.ConsoleSnapshot()
		out["instances"] = len(snap.Instances)
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleRefresh(w http.ResponseWriter, r *http.Request) {
	rf := s.Refresh
	if rf == nil || rf.Provider == nil || rf.Store == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "error": "refresh not configured"})
		return
	}
	if err := rf.Provider.ReloadFromFile(); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": "could not reload credentials"})
		return
	}
	if rf.IAM != nil {
		if err := rf.IAM.Reload(); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": "could not reload iam"})
			return
		}
	}
	if err := rf.Store.ReloadFromFiles(rf.SecretsCSVPath, rf.SecretsJSONPath); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": "could not reload secrets"})
		return
	}
	if rf.ParamStore != nil {
		if err := rf.ParamStore.ReloadFromFiles(rf.ParametersCSVPath, rf.ParametersJSONPath); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": "could not reload parameters"})
			return
		}
	}
	if rf.EC2 != nil {
		if err := rf.EC2.ReloadState(); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": "could not reload ec2"})
			return
		}
	}
	out := map[string]any{
		"ok":         true,
		"accessKeys": rf.Provider.AccessKeyCount(),
		"secrets":    rf.Store.Count(),
		"parameters": 0,
	}
	if rf.ParamStore != nil {
		out["parameters"] = rf.ParamStore.Count()
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleListSecrets(w http.ResponseWriter, r *http.Request) {
	if s.Secrets == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "error": "secrets not configured"})
		return
	}
	type row struct {
		Name        string            `json:"name"`
		Region      string            `json:"region"`
		Description string            `json:"description,omitempty"`
		VersionID   string            `json:"versionId,omitempty"`
		CreatedDate string            `json:"createdDate,omitempty"`
		Tags        map[string]string `json:"tags,omitempty"`
	}
	list := s.Secrets.List()
	out := make([]row, 0, len(list))
	for _, rec := range list {
		out = append(out, row{
			Name:        rec.Name,
			Region:      rec.Region,
			Description: rec.Description,
			VersionID:   rec.VersionID,
			CreatedDate: rec.CreatedDate.UTC().Format(time.RFC3339),
			Tags:        rec.Tags,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "secrets": out})
}

func (s *Server) handleCreateSecret(w http.ResponseWriter, r *http.Request) {
	if s.Secrets == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "error": "secrets not configured"})
		return
	}
	var in struct {
		Name         string `json:"name"`
		Region       string `json:"region"`
		SecretString string `json:"secretString"`
		Description  string `json:"description"`
	}
	if err := decodeJSON(w, r, &in); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "invalid request"})
		return
	}
	name := strings.TrimSpace(in.Name)
	if name == "" || in.SecretString == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "name and secretString are required"})
		return
	}
	region := regionOrDefault(in.Region)
	if s.Secrets.LookupInRegion(name, region) != nil {
		writeJSON(w, http.StatusConflict, map[string]any{"ok": false, "error": "secret already exists"})
		return
	}
	now := time.Now().UTC()
	rec := &secretstore.SecretRecord{
		Region:          region,
		Name:            name,
		SecretString:    in.SecretString,
		CreatedDate:     now,
		LastChangedDate: now,
		VersionID:       secretstore.NewRandomVersionID(),
		Description:     strings.TrimSpace(in.Description),
	}
	if err := s.Secrets.UpsertPersist(s.SecretsCSV, rec); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": "could not persist secret"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleRevealSecret(w http.ResponseWriter, r *http.Request) {
	if s.Secrets == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "error": "secrets not configured"})
		return
	}
	var in struct {
		Name   string `json:"name"`
		Region string `json:"region"`
	}
	if err := decodeJSON(w, r, &in); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "invalid request"})
		return
	}
	rec := s.Secrets.LookupInRegion(strings.TrimSpace(in.Name), regionOrDefault(in.Region))
	if rec == nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"ok": false, "error": "secret not found"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "secretString": rec.SecretString})
}

func (s *Server) handleDeleteSecret(w http.ResponseWriter, r *http.Request) {
	if s.Secrets == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "error": "secrets not configured"})
		return
	}
	var in struct {
		Name   string `json:"name"`
		Region string `json:"region"`
	}
	if err := decodeJSON(w, r, &in); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "invalid request"})
		return
	}
	ok, err := s.Secrets.DeletePersist(s.SecretsCSV, strings.TrimSpace(in.Name), regionOrDefault(in.Region))
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": "could not delete secret"})
		return
	}
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]any{"ok": false, "error": "secret not found"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleListParameters(w http.ResponseWriter, r *http.Request) {
	if s.Parameters == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "error": "parameters not configured"})
		return
	}
	type row struct {
		Name         string            `json:"name"`
		Region       string            `json:"region"`
		Type         string            `json:"type"`
		Version      int               `json:"version"`
		LastModified string            `json:"lastModified,omitempty"`
		Description  string            `json:"description,omitempty"`
		Tags         map[string]string `json:"tags,omitempty"`
	}
	list := s.Parameters.ListAll()
	out := make([]row, 0, len(list))
	for _, rec := range list {
		out = append(out, row{
			Name:         rec.Name,
			Region:       rec.Region,
			Type:         rec.Type,
			Version:      rec.Version,
			LastModified: rec.LastModified.UTC().Format(time.RFC3339),
			Description:  rec.Description,
			Tags:         rec.Tags,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "parameters": out})
}

func (s *Server) handlePutParameter(w http.ResponseWriter, r *http.Request) {
	if s.Parameters == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "error": "parameters not configured"})
		return
	}
	var in struct {
		Name        string `json:"name"`
		Region      string `json:"region"`
		Value       string `json:"value"`
		Type        string `json:"type"`
		Description string `json:"description"`
		Overwrite   bool   `json:"overwrite"`
	}
	if err := decodeJSON(w, r, &in); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "invalid request"})
		return
	}
	name := strings.TrimSpace(in.Name)
	if name == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "name is required"})
		return
	}
	region := regionOrDefault(in.Region)
	typ := strings.TrimSpace(in.Type)
	if typ == "" {
		typ = "String"
	}
	if typ != "String" && typ != "StringList" && typ != "SecureString" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "type must be String, StringList, or SecureString"})
		return
	}
	existing := s.Parameters.LookupInRegion(name, region)
	if existing != nil && !in.Overwrite {
		writeJSON(w, http.StatusConflict, map[string]any{"ok": false, "error": "parameter already exists"})
		return
	}
	version := 1
	if existing != nil {
		version = existing.Version + 1
	}
	rec := &paramstore.ParameterRecord{
		Region:       region,
		Name:         name,
		Type:         typ,
		Value:        in.Value,
		Version:      version,
		LastModified: time.Now().UTC(),
		Description:  strings.TrimSpace(in.Description),
	}
	if existing != nil {
		rec.Tags = existing.Tags
		rec.DataType = existing.DataType
		rec.Tier = existing.Tier
		rec.AllowedPattern = existing.AllowedPattern
		rec.KeyID = existing.KeyID
	}
	if err := s.Parameters.UpsertPersist(s.ParametersCSV, rec); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": "could not persist parameter"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleRevealParameter(w http.ResponseWriter, r *http.Request) {
	if s.Parameters == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "error": "parameters not configured"})
		return
	}
	var in struct {
		Name   string `json:"name"`
		Region string `json:"region"`
	}
	if err := decodeJSON(w, r, &in); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "invalid request"})
		return
	}
	rec := s.Parameters.LookupInRegion(strings.TrimSpace(in.Name), regionOrDefault(in.Region))
	if rec == nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"ok": false, "error": "parameter not found"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "value": rec.Value, "type": rec.Type})
}

func (s *Server) handleDeleteParameter(w http.ResponseWriter, r *http.Request) {
	if s.Parameters == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "error": "parameters not configured"})
		return
	}
	var in struct {
		Name   string `json:"name"`
		Region string `json:"region"`
	}
	if err := decodeJSON(w, r, &in); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "invalid request"})
		return
	}
	ok, err := s.Parameters.DeletePersist(s.ParametersCSV, strings.TrimSpace(in.Name), regionOrDefault(in.Region))
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": "could not delete parameter"})
		return
	}
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]any{"ok": false, "error": "parameter not found"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleListUsers(w http.ResponseWriter, r *http.Request) {
	if s.IAM == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "error": "iam not configured"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "users": s.IAM.ConsoleUsers()})
}

func (s *Server) handleCreateUser(w http.ResponseWriter, r *http.Request) {
	if s.IAM == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "error": "iam not configured"})
		return
	}
	var in struct {
		Name string `json:"name"`
	}
	if err := decodeJSON(w, r, &in); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "invalid request"})
		return
	}
	if err := s.IAM.ConsoleCreateUser(strings.TrimSpace(in.Name)); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "could not create user"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleDeleteUser(w http.ResponseWriter, r *http.Request) {
	if s.IAM == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "error": "iam not configured"})
		return
	}
	var in struct {
		Name string `json:"name"`
	}
	if err := decodeJSON(w, r, &in); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "invalid request"})
		return
	}
	if err := s.IAM.ConsoleDeleteUser(strings.TrimSpace(in.Name)); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "could not delete user"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleListKeys(w http.ResponseWriter, r *http.Request) {
	if s.IAM == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "error": "iam not configured"})
		return
	}
	user := strings.TrimSpace(r.URL.Query().Get("user"))
	if user == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "user is required"})
		return
	}
	keys, err := s.IAM.ConsoleKeys(user)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"ok": false, "error": "user not found"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "keys": keys})
}

func (s *Server) handleCreateKey(w http.ResponseWriter, r *http.Request) {
	if s.IAM == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "error": "iam not configured"})
		return
	}
	var in struct {
		User string `json:"user"`
	}
	if err := decodeJSON(w, r, &in); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "invalid request"})
		return
	}
	ak, sk, err := s.IAM.ConsoleCreateAccessKey(strings.TrimSpace(in.User))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "could not create access key"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "accessKeyId": ak, "secretAccessKey": sk})
}

func (s *Server) handlePatchKey(w http.ResponseWriter, r *http.Request) {
	if s.IAM == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "error": "iam not configured"})
		return
	}
	var in struct {
		User        string `json:"user"`
		AccessKeyID string `json:"accessKeyId"`
		Status      string `json:"status"`
	}
	if err := decodeJSON(w, r, &in); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "invalid request"})
		return
	}
	if err := s.IAM.ConsoleSetAccessKeyStatus(strings.TrimSpace(in.User), strings.TrimSpace(in.AccessKeyID), strings.TrimSpace(in.Status)); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "could not update access key"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleDeleteKey(w http.ResponseWriter, r *http.Request) {
	if s.IAM == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "error": "iam not configured"})
		return
	}
	var in struct {
		User        string `json:"user"`
		AccessKeyID string `json:"accessKeyId"`
	}
	if err := decodeJSON(w, r, &in); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "invalid request"})
		return
	}
	if err := s.IAM.ConsoleDeleteAccessKey(strings.TrimSpace(in.User), strings.TrimSpace(in.AccessKeyID)); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "could not delete access key"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleListBuckets(w http.ResponseWriter, r *http.Request) {
	if s.S3 == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "error": "s3 not configured"})
		return
	}
	buckets, err := s.S3.ListBuckets()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": "could not list buckets"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "buckets": buckets})
}

func (s *Server) handleCreateBucket(w http.ResponseWriter, r *http.Request) {
	if s.S3 == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "error": "s3 not configured"})
		return
	}
	var in struct {
		Name   string `json:"name"`
		Region string `json:"region"`
	}
	if err := decodeJSON(w, r, &in); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "invalid request"})
		return
	}
	if err := s.S3.CreateBucket(regionOrDefault(in.Region), strings.TrimSpace(in.Name)); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "could not create bucket"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleDeleteBucket(w http.ResponseWriter, r *http.Request) {
	if s.S3 == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "error": "s3 not configured"})
		return
	}
	var in struct {
		Name   string `json:"name"`
		Region string `json:"region"`
	}
	if err := decodeJSON(w, r, &in); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "invalid request"})
		return
	}
	if err := s.S3.DeleteBucket(regionOrDefault(in.Region), strings.TrimSpace(in.Name)); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "could not delete bucket"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleListObjects(w http.ResponseWriter, r *http.Request) {
	if s.S3 == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "error": "s3 not configured"})
		return
	}
	region := regionOrDefault(r.URL.Query().Get("region"))
	bucket := strings.TrimSpace(r.URL.Query().Get("bucket"))
	objs, _, _, err := s.S3.ListObjectsV2(region, bucket, "", 1000, "")
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "could not list objects"})
		return
	}
	type row struct {
		Key          string `json:"key"`
		Size         int64  `json:"size"`
		LastModified string `json:"lastModified"`
	}
	out := make([]row, 0, len(objs))
	for _, o := range objs {
		out = append(out, row{Key: o.Key, Size: o.Size, LastModified: o.LastModified.UTC().Format(time.RFC3339)})
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "objects": out})
}

func (s *Server) handleDeleteObject(w http.ResponseWriter, r *http.Request) {
	if s.S3 == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "error": "s3 not configured"})
		return
	}
	var in struct {
		Region string `json:"region"`
		Bucket string `json:"bucket"`
		Key    string `json:"key"`
	}
	if err := decodeJSON(w, r, &in); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "invalid request"})
		return
	}
	if err := s.S3.DeleteObject(regionOrDefault(in.Region), strings.TrimSpace(in.Bucket), in.Key); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "could not delete object"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleListQueues(w http.ResponseWriter, r *http.Request) {
	if s.SQS == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "error": "sqs not configured"})
		return
	}
	regions, err := s.SQS.ListRegions()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": "could not list queues"})
		return
	}
	type row struct {
		Region       string `json:"region"`
		Name         string `json:"name"`
		MessageCount int    `json:"messageCount"`
	}
	var out []row
	for _, region := range regions {
		names, err := s.SQS.ListQueues(region, "")
		if err != nil {
			continue
		}
		sort.Strings(names)
		for _, name := range names {
			count := 0
			if snap, err := s.SQS.GetQueue(region, name); err == nil && snap != nil {
				count = snap.MessageCount
			}
			out = append(out, row{Region: region, Name: name, MessageCount: count})
		}
	}
	if out == nil {
		out = []row{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "queues": out})
}

func (s *Server) handleCreateQueue(w http.ResponseWriter, r *http.Request) {
	if s.SQS == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "error": "sqs not configured"})
		return
	}
	var in struct {
		Name   string `json:"name"`
		Region string `json:"region"`
	}
	if err := decodeJSON(w, r, &in); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "invalid request"})
		return
	}
	if err := s.SQS.CreateQueue(regionOrDefault(in.Region), strings.TrimSpace(in.Name)); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "could not create queue"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleDeleteQueue(w http.ResponseWriter, r *http.Request) {
	if s.SQS == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "error": "sqs not configured"})
		return
	}
	var in struct {
		Name   string `json:"name"`
		Region string `json:"region"`
	}
	if err := decodeJSON(w, r, &in); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "invalid request"})
		return
	}
	if err := s.SQS.DeleteQueue(regionOrDefault(in.Region), strings.TrimSpace(in.Name)); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "could not delete queue"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleListFunctions(w http.ResponseWriter, r *http.Request) {
	if s.Lambda == nil || s.Lambda.Reg == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "error": "lambda not configured"})
		return
	}
	names, err := s.Lambda.Reg.List()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": "could not list functions"})
		return
	}
	sort.Strings(names)
	type row struct {
		Name         string `json:"name"`
		Region       string `json:"region,omitempty"`
		ImageURI     string `json:"imageUri,omitempty"`
		Timeout      int    `json:"timeout,omitempty"`
		MemorySize   int    `json:"memorySize,omitempty"`
		LastModified string `json:"lastModified,omitempty"`
	}
	out := make([]row, 0, len(names))
	for _, name := range names {
		cfg, err := s.Lambda.Reg.Get(name)
		if err != nil || cfg == nil {
			continue
		}
		out = append(out, row{
			Name:         cfg.FunctionName,
			Region:       cfg.Region,
			ImageURI:     cfg.ImageURI,
			Timeout:      cfg.Timeout,
			MemorySize:   cfg.MemorySize,
			LastModified: cfg.LastModified,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "functions": out})
}

func (s *Server) handleDeleteFunction(w http.ResponseWriter, r *http.Request) {
	if s.Lambda == nil || s.Lambda.Reg == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "error": "lambda not configured"})
		return
	}
	var in struct {
		Name string `json:"name"`
	}
	if err := decodeJSON(w, r, &in); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "invalid request"})
		return
	}
	if err := s.Lambda.Reg.Delete(strings.TrimSpace(in.Name)); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "could not delete function"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleEC2(w http.ResponseWriter, r *http.Request) {
	if s.EC2 == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "error": "ec2 not configured"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "ec2": s.EC2.ConsoleSnapshot()})
}

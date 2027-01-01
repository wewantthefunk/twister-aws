package secretsmanager

import (
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/wewantthefunk/twister-aws/internal/awsserver"
	"github.com/wewantthefunk/twister-aws/internal/secretstore"
)

// Service implements AWS Secrets Manager JSON API operations for this emulator.
type Service struct {
	Store      *secretstore.Store
	SecretsCSV string // path to secrets.csv; used to persist creates/updates
}

// New returns a Service backed by the given secret store and CSV path for persistence.
func New(store *secretstore.Store, secretsCSVPath string) *Service {
	return &Service{Store: store, SecretsCSV: secretsCSVPath}
}

// ServiceName returns "secretsmanager".
func (s *Service) ServiceName() string {
	return "secretsmanager"
}

// Handle dispatches on the operation name (e.g. GetSecretValue, CreateSecret).
func (s *Service) Handle(w http.ResponseWriter, r *http.Request, op string, body []byte) {
	switch op {
	case "GetSecretValue":
		s.getSecretValue(w, r, body)
	case "CreateSecret":
		s.createSecret(w, r, body)
	case "DescribeSecret":
		s.describeSecret(w, r, body)
	case "PutSecretValue":
		s.putSecretValue(w, r, body)
	case "UpdateSecret":
		s.updateSecret(w, r, body)
	case "DeleteSecret":
		s.deleteSecret(w, r, body)
	case "GetResourcePolicy":
		s.getResourcePolicy(w, r, body)
	case "PutResourcePolicy":
		s.putResourcePolicy(w, r, body)
	case "DeleteResourcePolicy":
		s.deleteResourcePolicy(w, r, body)
	case "TagResource":
		s.tagResource(w, r, body)
	case "UntagResource":
		s.untagResource(w, r, body)
	case "ListSecretVersionIds":
		s.listSecretVersionIds(w, r, body)
	case "UpdateSecretVersionStage":
		s.updateSecretVersionStage(w, r, body)
	default:
		awsserver.WriteJSON(w, http.StatusBadRequest, awsserver.ErrorResponse{
			Type:    "InvalidParameterException",
			Message: "Unknown operation for service secretsmanager: " + op,
		})
	}
}

type tagKV struct {
	Key   string `json:"Key"`
	Value string `json:"Value"`
}

type getSecretValueRequest struct {
	SecretId     string `json:"SecretId"`
	VersionId    string `json:"VersionId,omitempty"`
	VersionStage string `json:"VersionStage,omitempty"`
}

type getSecretValueResponse struct {
	ARN           string   `json:"ARN"`
	Name          string   `json:"Name"`
	SecretString  string   `json:"SecretString"`
	CreatedDate   float64  `json:"CreatedDate"`
	VersionId     string   `json:"VersionId"`
	VersionStages []string `json:"VersionStages"`
}

type createSecretRequest struct {
	Name               string  `json:"Name"`
	SecretString       string  `json:"SecretString,omitempty"`
	SecretBinary       string  `json:"SecretBinary,omitempty"`
	Description        string  `json:"Description,omitempty"`
	KmsKeyId           string  `json:"KmsKeyId,omitempty"`
	ClientRequestToken string  `json:"ClientRequestToken,omitempty"`
	Tags               []tagKV `json:"Tags,omitempty"`
}

type createSecretResponse struct {
	ARN       string `json:"ARN"`
	Name      string `json:"Name"`
	VersionId string `json:"VersionId,omitempty"`
}

func (s *Service) getSecretValue(w http.ResponseWriter, r *http.Request, body []byte) {
	var req getSecretValueRequest
	if err := json.Unmarshal(body, &req); err != nil || strings.TrimSpace(req.SecretId) == "" {
		writeErr(w, "InvalidParameterException", "SecretId is required")
		return
	}

	region := awsserver.RegionFromContext(r.Context())
	rec := s.Store.LookupInRegion(req.SecretId, region)
	if rec == nil {
		writeErr(w, "ResourceNotFoundException", "Secrets Manager can't find the specified secret.")
		return
	}
	if strings.TrimSpace(rec.SecretString) == "" || strings.TrimSpace(rec.VersionID) == "" {
		writeErr(w, "ResourceNotFoundException", "Secrets Manager can't find the specified secret value for staging label: AWSCURRENT")
		return
	}
	if vid := strings.TrimSpace(req.VersionId); vid != "" && vid != rec.VersionID {
		writeErr(w, "ResourceNotFoundException", "Secrets Manager can't find the specified secret value for VersionId: "+vid)
		return
	}
	if stage := strings.TrimSpace(req.VersionStage); stage != "" && stage != "AWSCURRENT" {
		writeErr(w, "ResourceNotFoundException", "Secrets Manager can't find the specified secret value for staging label: "+stage)
		return
	}

	awsserver.WriteJSON(w, http.StatusOK, getSecretValueResponse{
		ARN:           secretstore.SynthesizeARN(region, rec.Name),
		Name:          rec.Name,
		SecretString:  rec.SecretString,
		CreatedDate:   secretstore.CreatedDateFloat(rec.CreatedDate),
		VersionId:     rec.VersionID,
		VersionStages: []string{"AWSCURRENT"},
	})
}

func (s *Service) createSecret(w http.ResponseWriter, r *http.Request, body []byte) {
	var req createSecretRequest
	if err := json.Unmarshal(body, &req); err != nil {
		writeErr(w, "InvalidParameterException", "invalid JSON body")
		return
	}

	name := strings.TrimSpace(req.Name)
	if name == "" {
		writeErr(w, "InvalidParameterException", "Name is required")
		return
	}
	if strings.TrimSpace(req.SecretString) == "" && strings.TrimSpace(req.SecretBinary) != "" {
		writeErr(w, "InvalidParameterException", "SecretString is required for this endpoint (SecretBinary not supported)")
		return
	}

	region := secretstore.NormalizeRegion(awsserver.RegionFromContext(r.Context()))
	if s.Store.LookupInRegion(name, region) != nil {
		writeErr(w, "ResourceExistsException", "A resource with the ID you requested already exists.")
		return
	}

	now := time.Now().UTC()
	vid := ""
	secretStr := req.SecretString
	if strings.TrimSpace(secretStr) != "" {
		vid = strings.TrimSpace(req.ClientRequestToken)
		if vid == "" {
			vid = secretstore.NewRandomVersionID()
		}
	}

	rec := &secretstore.SecretRecord{
		Region:          region,
		Name:            name,
		SecretString:    secretStr,
		CreatedDate:     now,
		VersionID:       vid,
		Description:     strings.TrimSpace(req.Description),
		KmsKeyID:        strings.TrimSpace(req.KmsKeyId),
		Tags:            tagsFromKV(req.Tags),
		LastChangedDate: now,
	}

	if err := s.Store.UpsertPersist(s.SecretsCSV, rec); err != nil {
		writeErrStatus(w, http.StatusInternalServerError, "InternalServiceError", err.Error())
		return
	}

	awsserver.WriteJSON(w, http.StatusOK, createSecretResponse{
		ARN:       secretstore.SynthesizeARN(region, name),
		Name:      name,
		VersionId: vid,
	})
}

type describeSecretResponse struct {
	ARN                string              `json:"ARN"`
	Name               string              `json:"Name"`
	Description        string              `json:"Description,omitempty"`
	KmsKeyId           string              `json:"KmsKeyId,omitempty"`
	CreatedDate        float64             `json:"CreatedDate"`
	LastChangedDate    float64             `json:"LastChangedDate"`
	RotationEnabled    bool                `json:"RotationEnabled"`
	Tags               []tagKV             `json:"Tags,omitempty"`
	VersionIdsToStages map[string][]string `json:"VersionIdsToStages,omitempty"`
}

func (s *Service) describeSecret(w http.ResponseWriter, r *http.Request, body []byte) {
	rec, region, ok := s.lookupSecret(w, r, body)
	if !ok {
		return
	}
	changed := rec.LastChangedDate
	if changed.IsZero() {
		changed = rec.CreatedDate
	}
	resp := describeSecretResponse{
		ARN:             secretstore.SynthesizeARN(region, rec.Name),
		Name:            rec.Name,
		Description:     rec.Description,
		KmsKeyId:        rec.KmsKeyID,
		CreatedDate:     secretstore.CreatedDateFloat(rec.CreatedDate),
		LastChangedDate: secretstore.CreatedDateFloat(changed),
		RotationEnabled: false,
		Tags:            tagsToKV(rec.Tags),
	}
	if rec.VersionID != "" && rec.SecretString != "" {
		resp.VersionIdsToStages = map[string][]string{rec.VersionID: {"AWSCURRENT"}}
	}
	awsserver.WriteJSON(w, http.StatusOK, resp)
}

type putSecretValueRequest struct {
	SecretId           string   `json:"SecretId"`
	SecretString       string   `json:"SecretString,omitempty"`
	SecretBinary       string   `json:"SecretBinary,omitempty"`
	ClientRequestToken string   `json:"ClientRequestToken,omitempty"`
	VersionStages      []string `json:"VersionStages,omitempty"`
}

func (s *Service) putSecretValue(w http.ResponseWriter, r *http.Request, body []byte) {
	var req putSecretValueRequest
	if err := json.Unmarshal(body, &req); err != nil || strings.TrimSpace(req.SecretId) == "" {
		writeErr(w, "InvalidParameterException", "SecretId is required")
		return
	}
	if strings.TrimSpace(req.SecretString) == "" && strings.TrimSpace(req.SecretBinary) != "" {
		writeErr(w, "InvalidParameterException", "SecretString is required for this endpoint (SecretBinary not supported)")
		return
	}
	if strings.TrimSpace(req.SecretString) == "" {
		writeErr(w, "InvalidParameterException", "You must provide SecretString.")
		return
	}
	region := awsserver.RegionFromContext(r.Context())
	rec := s.Store.LookupInRegion(req.SecretId, region)
	if rec == nil {
		writeErr(w, "ResourceNotFoundException", "Secrets Manager can't find the specified secret.")
		return
	}
	vid := strings.TrimSpace(req.ClientRequestToken)
	if vid == "" {
		vid = secretstore.NewRandomVersionID()
	}
	rec.SecretString = req.SecretString
	rec.VersionID = vid
	rec.LastChangedDate = time.Now().UTC()
	if err := s.Store.UpsertPersist(s.SecretsCSV, rec); err != nil {
		writeErrStatus(w, http.StatusInternalServerError, "InternalServiceError", err.Error())
		return
	}
	awsserver.WriteJSON(w, http.StatusOK, struct {
		ARN           string   `json:"ARN"`
		Name          string   `json:"Name"`
		VersionId     string   `json:"VersionId"`
		VersionStages []string `json:"VersionStages"`
	}{
		ARN:           secretstore.SynthesizeARN(region, rec.Name),
		Name:          rec.Name,
		VersionId:     vid,
		VersionStages: []string{"AWSCURRENT"},
	})
}

type updateSecretRequest struct {
	SecretId           string  `json:"SecretId"`
	Description        *string `json:"Description,omitempty"`
	KmsKeyId           string  `json:"KmsKeyId,omitempty"`
	SecretString       string  `json:"SecretString,omitempty"`
	SecretBinary       string  `json:"SecretBinary,omitempty"`
	ClientRequestToken string  `json:"ClientRequestToken,omitempty"`
}

func (s *Service) updateSecret(w http.ResponseWriter, r *http.Request, body []byte) {
	var req updateSecretRequest
	if err := json.Unmarshal(body, &req); err != nil || strings.TrimSpace(req.SecretId) == "" {
		writeErr(w, "InvalidParameterException", "SecretId is required")
		return
	}
	if strings.TrimSpace(req.SecretString) == "" && strings.TrimSpace(req.SecretBinary) != "" {
		writeErr(w, "InvalidParameterException", "SecretString is required for this endpoint (SecretBinary not supported)")
		return
	}
	region := awsserver.RegionFromContext(r.Context())
	rec := s.Store.LookupInRegion(req.SecretId, region)
	if rec == nil {
		writeErr(w, "ResourceNotFoundException", "Secrets Manager can't find the specified secret.")
		return
	}
	if req.Description != nil {
		rec.Description = strings.TrimSpace(*req.Description)
	}
	if kid := strings.TrimSpace(req.KmsKeyId); kid != "" {
		rec.KmsKeyID = kid
	}
	if strings.TrimSpace(req.SecretString) != "" {
		vid := strings.TrimSpace(req.ClientRequestToken)
		if vid == "" {
			vid = secretstore.NewRandomVersionID()
		}
		rec.SecretString = req.SecretString
		rec.VersionID = vid
	}
	rec.LastChangedDate = time.Now().UTC()
	if err := s.Store.UpsertPersist(s.SecretsCSV, rec); err != nil {
		writeErrStatus(w, http.StatusInternalServerError, "InternalServiceError", err.Error())
		return
	}
	resp := struct {
		ARN       string `json:"ARN"`
		Name      string `json:"Name"`
		VersionId string `json:"VersionId,omitempty"`
	}{
		ARN:  secretstore.SynthesizeARN(region, rec.Name),
		Name: rec.Name,
	}
	if rec.VersionID != "" && rec.SecretString != "" {
		resp.VersionId = rec.VersionID
	}
	awsserver.WriteJSON(w, http.StatusOK, resp)
}

type deleteSecretRequest struct {
	SecretId                   string `json:"SecretId"`
	ForceDeleteWithoutRecovery bool   `json:"ForceDeleteWithoutRecovery,omitempty"`
	RecoveryWindowInDays       *int64 `json:"RecoveryWindowInDays,omitempty"`
}

func (s *Service) deleteSecret(w http.ResponseWriter, r *http.Request, body []byte) {
	var req deleteSecretRequest
	if err := json.Unmarshal(body, &req); err != nil || strings.TrimSpace(req.SecretId) == "" {
		writeErr(w, "InvalidParameterException", "SecretId is required")
		return
	}
	region := awsserver.RegionFromContext(r.Context())
	rec := s.Store.LookupInRegion(req.SecretId, region)
	if rec == nil {
		writeErr(w, "ResourceNotFoundException", "Secrets Manager can't find the specified secret.")
		return
	}
	ok, err := s.Store.DeletePersist(s.SecretsCSV, req.SecretId, region)
	if err != nil {
		writeErrStatus(w, http.StatusInternalServerError, "InternalServiceError", err.Error())
		return
	}
	if !ok {
		writeErr(w, "ResourceNotFoundException", "Secrets Manager can't find the specified secret.")
		return
	}
	now := time.Now().UTC()
	awsserver.WriteJSON(w, http.StatusOK, struct {
		ARN          string  `json:"ARN"`
		Name         string  `json:"Name"`
		DeletionDate float64 `json:"DeletionDate"`
	}{
		ARN:          secretstore.SynthesizeARN(region, rec.Name),
		Name:         rec.Name,
		DeletionDate: secretstore.CreatedDateFloat(now),
	})
}

func (s *Service) getResourcePolicy(w http.ResponseWriter, r *http.Request, body []byte) {
	rec, region, ok := s.lookupSecret(w, r, body)
	if !ok {
		return
	}
	awsserver.WriteJSON(w, http.StatusOK, struct {
		ARN            string `json:"ARN"`
		Name           string `json:"Name"`
		PolicyName     string `json:"PolicyName"`
		ResourcePolicy string `json:"ResourcePolicy,omitempty"`
	}{
		ARN:            secretstore.SynthesizeARN(region, rec.Name),
		Name:           rec.Name,
		PolicyName:     "default",
		ResourcePolicy: rec.ResourcePolicy,
	})
}

func (s *Service) putResourcePolicy(w http.ResponseWriter, r *http.Request, body []byte) {
	var req struct {
		SecretId       string `json:"SecretId"`
		ResourcePolicy string `json:"ResourcePolicy"`
	}
	if err := json.Unmarshal(body, &req); err != nil || strings.TrimSpace(req.SecretId) == "" {
		writeErr(w, "InvalidParameterException", "SecretId is required")
		return
	}
	if strings.TrimSpace(req.ResourcePolicy) == "" {
		writeErr(w, "InvalidParameterException", "ResourcePolicy is required")
		return
	}
	region := awsserver.RegionFromContext(r.Context())
	rec := s.Store.LookupInRegion(req.SecretId, region)
	if rec == nil {
		writeErr(w, "ResourceNotFoundException", "Secrets Manager can't find the specified secret.")
		return
	}
	rec.ResourcePolicy = req.ResourcePolicy
	rec.LastChangedDate = time.Now().UTC()
	if err := s.Store.UpsertPersist(s.SecretsCSV, rec); err != nil {
		writeErrStatus(w, http.StatusInternalServerError, "InternalServiceError", err.Error())
		return
	}
	awsserver.WriteJSON(w, http.StatusOK, struct {
		ARN  string `json:"ARN"`
		Name string `json:"Name"`
	}{ARN: secretstore.SynthesizeARN(region, rec.Name), Name: rec.Name})
}

func (s *Service) deleteResourcePolicy(w http.ResponseWriter, r *http.Request, body []byte) {
	rec, region, ok := s.lookupSecret(w, r, body)
	if !ok {
		return
	}
	rec.ResourcePolicy = ""
	rec.LastChangedDate = time.Now().UTC()
	if err := s.Store.UpsertPersist(s.SecretsCSV, rec); err != nil {
		writeErrStatus(w, http.StatusInternalServerError, "InternalServiceError", err.Error())
		return
	}
	awsserver.WriteJSON(w, http.StatusOK, struct {
		ARN  string `json:"ARN"`
		Name string `json:"Name"`
	}{ARN: secretstore.SynthesizeARN(region, rec.Name), Name: rec.Name})
}

func (s *Service) tagResource(w http.ResponseWriter, r *http.Request, body []byte) {
	var req struct {
		SecretId string  `json:"SecretId"`
		Tags     []tagKV `json:"Tags"`
	}
	if err := json.Unmarshal(body, &req); err != nil || strings.TrimSpace(req.SecretId) == "" {
		writeErr(w, "InvalidParameterException", "SecretId is required")
		return
	}
	region := awsserver.RegionFromContext(r.Context())
	rec := s.Store.LookupInRegion(req.SecretId, region)
	if rec == nil {
		writeErr(w, "ResourceNotFoundException", "Secrets Manager can't find the specified secret.")
		return
	}
	if rec.Tags == nil {
		rec.Tags = make(map[string]string)
	}
	for k, v := range tagsFromKV(req.Tags) {
		rec.Tags[k] = v
	}
	if err := s.Store.UpsertPersist(s.SecretsCSV, rec); err != nil {
		writeErrStatus(w, http.StatusInternalServerError, "InternalServiceError", err.Error())
		return
	}
	awsserver.WriteJSON(w, http.StatusOK, struct{}{})
}

func (s *Service) untagResource(w http.ResponseWriter, r *http.Request, body []byte) {
	var req struct {
		SecretId string   `json:"SecretId"`
		TagKeys  []string `json:"TagKeys"`
	}
	if err := json.Unmarshal(body, &req); err != nil || strings.TrimSpace(req.SecretId) == "" {
		writeErr(w, "InvalidParameterException", "SecretId is required")
		return
	}
	region := awsserver.RegionFromContext(r.Context())
	rec := s.Store.LookupInRegion(req.SecretId, region)
	if rec == nil {
		writeErr(w, "ResourceNotFoundException", "Secrets Manager can't find the specified secret.")
		return
	}
	for _, k := range req.TagKeys {
		delete(rec.Tags, k)
	}
	if err := s.Store.UpsertPersist(s.SecretsCSV, rec); err != nil {
		writeErrStatus(w, http.StatusInternalServerError, "InternalServiceError", err.Error())
		return
	}
	awsserver.WriteJSON(w, http.StatusOK, struct{}{})
}

func (s *Service) listSecretVersionIds(w http.ResponseWriter, r *http.Request, body []byte) {
	rec, region, ok := s.lookupSecret(w, r, body)
	if !ok {
		return
	}
	type versionEntry struct {
		VersionId     string   `json:"VersionId"`
		VersionStages []string `json:"VersionStages"`
	}
	versions := make([]versionEntry, 0, 1)
	if rec.VersionID != "" && rec.SecretString != "" {
		versions = append(versions, versionEntry{VersionId: rec.VersionID, VersionStages: []string{"AWSCURRENT"}})
	}
	awsserver.WriteJSON(w, http.StatusOK, struct {
		ARN      string         `json:"ARN"`
		Name     string         `json:"Name"`
		Versions []versionEntry `json:"Versions"`
	}{
		ARN:      secretstore.SynthesizeARN(region, rec.Name),
		Name:     rec.Name,
		Versions: versions,
	})
}

func (s *Service) updateSecretVersionStage(w http.ResponseWriter, r *http.Request, body []byte) {
	var req struct {
		SecretId            string `json:"SecretId"`
		VersionStage        string `json:"VersionStage"`
		MoveToVersionId     string `json:"MoveToVersionId,omitempty"`
		RemoveFromVersionId string `json:"RemoveFromVersionId,omitempty"`
	}
	if err := json.Unmarshal(body, &req); err != nil || strings.TrimSpace(req.SecretId) == "" {
		writeErr(w, "InvalidParameterException", "SecretId is required")
		return
	}
	region := awsserver.RegionFromContext(r.Context())
	rec := s.Store.LookupInRegion(req.SecretId, region)
	if rec == nil {
		writeErr(w, "ResourceNotFoundException", "Secrets Manager can't find the specified secret.")
		return
	}
	if strings.TrimSpace(req.VersionStage) == "" {
		writeErr(w, "InvalidParameterException", "VersionStage is required")
		return
	}
	if move := strings.TrimSpace(req.MoveToVersionId); move != "" && rec.VersionID != "" && move != rec.VersionID {
		writeErr(w, "InvalidParameterException", "MoveToVersionId does not match a stored secret version")
		return
	}
	awsserver.WriteJSON(w, http.StatusOK, struct {
		ARN  string `json:"ARN"`
		Name string `json:"Name"`
	}{ARN: secretstore.SynthesizeARN(region, rec.Name), Name: rec.Name})
}

func (s *Service) lookupSecret(w http.ResponseWriter, r *http.Request, body []byte) (*secretstore.SecretRecord, string, bool) {
	var req struct {
		SecretId string `json:"SecretId"`
	}
	if err := json.Unmarshal(body, &req); err != nil || strings.TrimSpace(req.SecretId) == "" {
		writeErr(w, "InvalidParameterException", "SecretId is required")
		return nil, "", false
	}
	region := awsserver.RegionFromContext(r.Context())
	rec := s.Store.LookupInRegion(req.SecretId, region)
	if rec == nil {
		writeErr(w, "ResourceNotFoundException", "Secrets Manager can't find the specified secret.")
		return nil, "", false
	}
	return rec, secretstore.NormalizeRegion(region), true
}

func tagsFromKV(in []tagKV) map[string]string {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]string, len(in))
	for _, t := range in {
		k := strings.TrimSpace(t.Key)
		if k == "" {
			continue
		}
		out[k] = t.Value
	}
	return out
}

func tagsToKV(tags map[string]string) []tagKV {
	if len(tags) == 0 {
		return nil
	}
	out := make([]tagKV, 0, len(tags))
	for k, v := range tags {
		out = append(out, tagKV{Key: k, Value: v})
	}
	return out
}

func writeErr(w http.ResponseWriter, typ, msg string) {
	writeErrStatus(w, http.StatusBadRequest, typ, msg)
}

func writeErrStatus(w http.ResponseWriter, status int, typ, msg string) {
	awsserver.WriteJSON(w, status, awsserver.ErrorResponse{Type: typ, Message: msg})
}

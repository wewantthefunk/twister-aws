package ssm

import (
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/wewantthefunk/twister-aws/internal/awsserver"
	"github.com/wewantthefunk/twister-aws/internal/paramstore"
)

// Service implements SSM (Parameter Store) JSON 1.1 for selected operations.
type Service struct {
	Store         *paramstore.Store
	ParametersCSV string
}

// New returns a service backed by the parameter store; ParametersCSV is used to persist writes.
func New(store *paramstore.Store, parametersCSV string) *Service {
	return &Service{Store: store, ParametersCSV: parametersCSV}
}

// ServiceName returns the SigV4 / X-Amz-Target service prefix "ssm".
func (s *Service) ServiceName() string {
	return "ssm"
}

// Handle dispatches ssm.SomeOperation.
func (s *Service) Handle(w http.ResponseWriter, r *http.Request, op string, body []byte) {
	switch op {
	case "GetParameter":
		s.getParameter(w, r, body)
	case "PutParameter":
		s.putParameter(w, r, body)
	case "DeleteParameter":
		s.deleteParameter(w, r, body)
	case "DescribeParameters":
		s.describeParameters(w, r, body)
	case "ListTagsForResource":
		s.listTagsForResource(w, r, body)
	case "AddTagsToResource":
		s.addTagsToResource(w, r, body)
	case "RemoveTagsFromResource":
		s.removeTagsFromResource(w, r, body)
	default:
		awsserver.WriteJSON(w, http.StatusBadRequest, awsserver.ErrorResponse{
			Type:    "InvalidRequestException",
			Message: "Unknown operation for service ssm: " + op,
		})
	}
}

type getParameterRequest struct {
	Name           string `json:"Name"`
	WithDecryption bool   `json:"WithDecryption"`
}

type getParameterResponse struct {
	Parameter parameterBody `json:"Parameter"`
}

type parameterBody struct {
	ARN              string  `json:"ARN"`
	Name             string  `json:"Name"`
	Type             string  `json:"Type"`
	Value            string  `json:"Value"`
	Version          int     `json:"Version"`
	DataType         string  `json:"DataType"`
	LastModifiedDate float64 `json:"LastModifiedDate"`
}

type putParameterRequest struct {
	Name           string  `json:"Name"`
	Value          string  `json:"Value"`
	Type           string  `json:"Type"`
	Overwrite      bool    `json:"Overwrite"`
	Description    string  `json:"Description"`
	DataType       string  `json:"DataType"`
	Tier           string  `json:"Tier"`
	AllowedPattern string  `json:"AllowedPattern"`
	KeyId          string  `json:"KeyId"`
	Tags           []tagKV `json:"Tags"`
}

type putParameterResponse struct {
	Version int    `json:"Version"`
	Tier    string `json:"Tier"`
}

type tagKV struct {
	Key   string `json:"Key"`
	Value string `json:"Value"`
}

func (s *Service) getParameter(w http.ResponseWriter, r *http.Request, body []byte) {
	var req getParameterRequest
	if err := json.Unmarshal(body, &req); err != nil || strings.TrimSpace(req.Name) == "" {
		awsserver.WriteJSON(w, http.StatusBadRequest, awsserver.ErrorResponse{
			Type:    "InvalidRequestException",
			Message: "Name is required for GetParameter",
		})
		return
	}
	region := awsserver.RegionFromContext(r.Context())
	rec := s.Store.LookupInRegion(req.Name, region)
	if rec == nil {
		awsserver.WriteJSON(w, http.StatusBadRequest, awsserver.ErrorResponse{
			Type:    "ParameterNotFound",
			Message: "Parameter " + req.Name + " not found",
		})
		return
	}
	if rec.Type == "SecureString" && !req.WithDecryption {
		awsserver.WriteJSON(w, http.StatusBadRequest, awsserver.ErrorResponse{
			Type:    "InvalidRequestException",
			Message: "WithDecryption must be true when GetParameter is called for a SecureString.",
		})
		return
	}
	arn := paramstore.SynthesizeParameterARN(region, rec.Name)
	awsserver.WriteJSON(w, http.StatusOK, getParameterResponse{
		Parameter: parameterBody{
			ARN:              arn,
			Name:             rec.Name,
			Type:             rec.Type,
			Value:            rec.Value,
			Version:          rec.Version,
			DataType:         dataTypeOrDefault(rec.DataType),
			LastModifiedDate: paramstore.LastModifiedFloat(rec.LastModified),
		},
	})
}

func (s *Service) putParameter(w http.ResponseWriter, r *http.Request, body []byte) {
	var req putParameterRequest
	if err := json.Unmarshal(body, &req); err != nil {
		awsserver.WriteJSON(w, http.StatusBadRequest, awsserver.ErrorResponse{
			Type:    "InvalidRequestException",
			Message: "invalid JSON body for PutParameter",
		})
		return
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		awsserver.WriteJSON(w, http.StatusBadRequest, awsserver.ErrorResponse{
			Type:    "InvalidRequestException",
			Message: "Name is required for PutParameter",
		})
		return
	}
	region := paramstore.NormalizeRegion(awsserver.RegionFromContext(r.Context()))
	ptype := strings.TrimSpace(req.Type)
	if ptype == "" {
		ptype = "String"
	}
	if ptype != "String" && ptype != "StringList" && ptype != "SecureString" {
		awsserver.WriteJSON(w, http.StatusBadRequest, awsserver.ErrorResponse{
			Type:    "InvalidRequestException",
			Message: "Type must be String, StringList, or SecureString",
		})
		return
	}
	existing := s.Store.LookupInRegion(name, region)
	if existing != nil && !req.Overwrite {
		awsserver.WriteJSON(w, http.StatusBadRequest, awsserver.ErrorResponse{
			Type:    "ParameterAlreadyExists",
			Message: "A parameter with this name is already in use",
		})
		return
	}
	if existing != nil && req.Overwrite && len(req.Tags) > 0 {
		awsserver.WriteJSON(w, http.StatusBadRequest, awsserver.ErrorResponse{
			Type:    "InvalidParameterException",
			Message: "Tags can only be specified on create. Use AddTagsToResource to tag an existing parameter.",
		})
		return
	}
	ver := 1
	if existing != nil {
		ver = existing.Version + 1
	}
	now := time.Now().UTC()

	rec := &paramstore.ParameterRecord{
		Region:         region,
		Name:           name,
		Type:           ptype,
		Value:          req.Value,
		Version:        ver,
		LastModified:   now,
		Description:    strings.TrimSpace(req.Description),
		DataType:       dataTypeOrDefault(req.DataType),
		Tier:           tierOrDefault(req.Tier),
		AllowedPattern: strings.TrimSpace(req.AllowedPattern),
		KeyID:          strings.TrimSpace(req.KeyId),
		Tags:           tagsFromKV(req.Tags),
	}
	if existing != nil {
		if rec.Description == "" {
			rec.Description = existing.Description
		}
		if strings.TrimSpace(req.DataType) == "" {
			rec.DataType = dataTypeOrDefault(existing.DataType)
		}
		if strings.TrimSpace(req.Tier) == "" {
			rec.Tier = tierOrDefault(existing.Tier)
		}
		if rec.AllowedPattern == "" {
			rec.AllowedPattern = existing.AllowedPattern
		}
		if rec.KeyID == "" {
			rec.KeyID = existing.KeyID
		}
		if len(rec.Tags) == 0 {
			rec.Tags = existing.Tags
		}
	}
	if err := s.Store.UpsertPersist(s.ParametersCSV, rec); err != nil {
		awsserver.WriteJSON(w, http.StatusInternalServerError, awsserver.ErrorResponse{
			Type:    "InternalServiceError",
			Message: err.Error(),
		})
		return
	}
	awsserver.WriteJSON(w, http.StatusOK, putParameterResponse{Version: ver, Tier: rec.Tier})
}

func (s *Service) deleteParameter(w http.ResponseWriter, r *http.Request, body []byte) {
	var req struct {
		Name string `json:"Name"`
	}
	if err := json.Unmarshal(body, &req); err != nil || strings.TrimSpace(req.Name) == "" {
		awsserver.WriteJSON(w, http.StatusBadRequest, awsserver.ErrorResponse{
			Type:    "InvalidRequestException",
			Message: "Name is required for DeleteParameter",
		})
		return
	}
	region := awsserver.RegionFromContext(r.Context())
	ok, err := s.Store.DeletePersist(s.ParametersCSV, req.Name, region)
	if err != nil {
		awsserver.WriteJSON(w, http.StatusInternalServerError, awsserver.ErrorResponse{
			Type:    "InternalServiceError",
			Message: err.Error(),
		})
		return
	}
	if !ok {
		awsserver.WriteJSON(w, http.StatusBadRequest, awsserver.ErrorResponse{
			Type:    "ParameterNotFound",
			Message: "Parameter " + req.Name + " not found",
		})
		return
	}
	awsserver.WriteJSON(w, http.StatusOK, struct{}{})
}

type describeParametersRequest struct {
	Filters          []parametersFilter      `json:"Filters"`
	ParameterFilters []parameterStringFilter `json:"ParameterFilters"`
	MaxResults       int                     `json:"MaxResults"`
	NextToken        string                  `json:"NextToken"`
}

type parametersFilter struct {
	Key    string   `json:"Key"`
	Values []string `json:"Values"`
}

type parameterStringFilter struct {
	Key    string   `json:"Key"`
	Option string   `json:"Option"`
	Values []string `json:"Values"`
}

type parameterMetadata struct {
	Name             string  `json:"Name"`
	ARN              string  `json:"ARN,omitempty"`
	Type             string  `json:"Type"`
	LastModifiedDate float64 `json:"LastModifiedDate"`
	Version          int     `json:"Version"`
	Description      string  `json:"Description,omitempty"`
	DataType         string  `json:"DataType"`
	Tier             string  `json:"Tier"`
	AllowedPattern   string  `json:"AllowedPattern,omitempty"`
	KeyId            string  `json:"KeyId,omitempty"`
}

func (s *Service) describeParameters(w http.ResponseWriter, r *http.Request, body []byte) {
	var req describeParametersRequest
	if len(body) > 0 {
		if err := json.Unmarshal(body, &req); err != nil {
			awsserver.WriteJSON(w, http.StatusBadRequest, awsserver.ErrorResponse{
				Type:    "InvalidRequestException",
				Message: "invalid JSON body for DescribeParameters",
			})
			return
		}
	}
	region := awsserver.RegionFromContext(r.Context())
	recs := s.Store.ListInRegion(region)
	var matched []*paramstore.ParameterRecord
	for _, rec := range recs {
		if parameterMatchesFilters(rec, req.ParameterFilters, req.Filters) {
			matched = append(matched, rec)
		}
	}
	start := 0
	if tok := strings.TrimSpace(req.NextToken); tok != "" {
		for i, rec := range matched {
			if rec.Name == tok {
				start = i
				break
			}
		}
	}
	limit := req.MaxResults
	if limit <= 0 || limit > 50 {
		limit = 50
	}
	end := start + limit
	if end > len(matched) {
		end = len(matched)
	}
	page := matched[start:end]
	out := make([]parameterMetadata, 0, len(page))
	for _, rec := range page {
		out = append(out, parameterMetadata{
			Name:             rec.Name,
			ARN:              paramstore.SynthesizeParameterARN(region, rec.Name),
			Type:             rec.Type,
			LastModifiedDate: paramstore.LastModifiedFloat(rec.LastModified),
			Version:          rec.Version,
			Description:      rec.Description,
			DataType:         dataTypeOrDefault(rec.DataType),
			Tier:             tierOrDefault(rec.Tier),
			AllowedPattern:   rec.AllowedPattern,
			KeyId:            rec.KeyID,
		})
	}
	resp := struct {
		Parameters []parameterMetadata `json:"Parameters"`
		NextToken  string              `json:"NextToken,omitempty"`
	}{Parameters: out}
	if end < len(matched) {
		resp.NextToken = matched[end].Name
	}
	awsserver.WriteJSON(w, http.StatusOK, resp)
}

func parameterMatchesFilters(rec *paramstore.ParameterRecord, pfilters []parameterStringFilter, legacy []parametersFilter) bool {
	for _, f := range pfilters {
		if !matchParameterFilter(rec, f.Key, f.Option, f.Values) {
			return false
		}
	}
	for _, f := range legacy {
		if !matchParameterFilter(rec, f.Key, "Equals", f.Values) {
			return false
		}
	}
	return true
}

func matchParameterFilter(rec *paramstore.ParameterRecord, key, option string, values []string) bool {
	if rec == nil {
		return false
	}
	opt := strings.TrimSpace(option)
	if opt == "" {
		opt = "Equals"
	}
	switch strings.TrimSpace(key) {
	case "Name":
		for _, v := range values {
			name, _ := paramstore.NameAndRegionFromID(v)
			switch opt {
			case "Equals":
				if rec.Name == name {
					return true
				}
			case "BeginsWith":
				if strings.HasPrefix(rec.Name, name) {
					return true
				}
			}
		}
		return false
	case "Type":
		if opt != "Equals" {
			return false
		}
		for _, v := range values {
			if rec.Type == v {
				return true
			}
		}
		return false
	default:
		return true
	}
}

type resourceTagsRequest struct {
	ResourceType string   `json:"ResourceType"`
	ResourceId   string   `json:"ResourceId"`
	Tags         []tagKV  `json:"Tags"`
	TagKeys      []string `json:"TagKeys"`
}

func (s *Service) listTagsForResource(w http.ResponseWriter, r *http.Request, body []byte) {
	req, rec, ok := s.lookupTaggedParameter(w, r, body)
	if !ok {
		return
	}
	_ = req
	list := make([]tagKV, 0, len(rec.Tags))
	for k, v := range rec.Tags {
		list = append(list, tagKV{Key: k, Value: v})
	}
	awsserver.WriteJSON(w, http.StatusOK, struct {
		TagList []tagKV `json:"TagList"`
	}{TagList: list})
}

func (s *Service) addTagsToResource(w http.ResponseWriter, r *http.Request, body []byte) {
	req, _, ok := s.lookupTaggedParameter(w, r, body)
	if !ok {
		return
	}
	region := awsserver.RegionFromContext(r.Context())
	if err := s.Store.AddTagsPersist(s.ParametersCSV, req.ResourceId, region, tagsFromKV(req.Tags)); err != nil {
		writeTagStoreErr(w, err)
		return
	}
	awsserver.WriteJSON(w, http.StatusOK, struct{}{})
}

func (s *Service) removeTagsFromResource(w http.ResponseWriter, r *http.Request, body []byte) {
	req, _, ok := s.lookupTaggedParameter(w, r, body)
	if !ok {
		return
	}
	region := awsserver.RegionFromContext(r.Context())
	if err := s.Store.RemoveTagsPersist(s.ParametersCSV, req.ResourceId, region, req.TagKeys); err != nil {
		writeTagStoreErr(w, err)
		return
	}
	awsserver.WriteJSON(w, http.StatusOK, struct{}{})
}

func (s *Service) lookupTaggedParameter(w http.ResponseWriter, r *http.Request, body []byte) (resourceTagsRequest, *paramstore.ParameterRecord, bool) {
	var req resourceTagsRequest
	if err := json.Unmarshal(body, &req); err != nil {
		awsserver.WriteJSON(w, http.StatusBadRequest, awsserver.ErrorResponse{
			Type:    "InvalidRequestException",
			Message: "invalid JSON body",
		})
		return req, nil, false
	}
	if strings.TrimSpace(req.ResourceType) != "Parameter" {
		awsserver.WriteJSON(w, http.StatusBadRequest, awsserver.ErrorResponse{
			Type:    "InvalidResourceType",
			Message: "ResourceType must be Parameter",
		})
		return req, nil, false
	}
	if strings.TrimSpace(req.ResourceId) == "" {
		awsserver.WriteJSON(w, http.StatusBadRequest, awsserver.ErrorResponse{
			Type:    "InvalidResourceId",
			Message: "ResourceId is required",
		})
		return req, nil, false
	}
	region := awsserver.RegionFromContext(r.Context())
	rec := s.Store.LookupInRegion(req.ResourceId, region)
	if rec == nil {
		awsserver.WriteJSON(w, http.StatusBadRequest, awsserver.ErrorResponse{
			Type:    "InvalidResourceId",
			Message: "Parameter " + req.ResourceId + " not found",
		})
		return req, nil, false
	}
	return req, rec, true
}

func writeTagStoreErr(w http.ResponseWriter, err error) {
	if paramstore.IsParameterNotFound(err) {
		awsserver.WriteJSON(w, http.StatusBadRequest, awsserver.ErrorResponse{
			Type:    "InvalidResourceId",
			Message: err.Error(),
		})
		return
	}
	awsserver.WriteJSON(w, http.StatusInternalServerError, awsserver.ErrorResponse{
		Type:    "InternalServiceError",
		Message: err.Error(),
	})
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

func dataTypeOrDefault(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return "text"
	}
	return s
}

func tierOrDefault(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return "Standard"
	}
	return s
}

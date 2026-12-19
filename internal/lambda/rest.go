package lambda

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
)

// IsRESTPath reports whether path is a Lambda REST API request.
func IsRESTPath(path string) bool {
	for _, p := range lambdaRESTPrefixes {
		if strings.HasPrefix(path, p) {
			return true
		}
	}
	return false
}

var lambdaRESTPrefixes = []string{
	"/2015-03-31/",
	"/2017-03-31/",
	"/2017-10-31/",
	"/2019-09-25/",
	"/2019-09-30/",
	"/2020-06-30/",
	"/2021-07-20/",
	"/2024-08-31/",
	"/2025-11-30/",
}

// HandleREST serves the Lambda rest-json API used by the AWS CLI and Terraform.
func (s *Service) HandleREST(w http.ResponseWriter, r *http.Request, region string, body []byte) {
	if s == nil {
		http.Error(w, "not configured", http.StatusInternalServerError)
		return
	}
	path := r.URL.Path
	switch {
	case strings.HasPrefix(path, "/2017-03-31/tags/"):
		s.restTags(w, r, path, body)
	case strings.HasPrefix(path, "/2017-10-31/functions/") || strings.HasPrefix(path, "/2019-09-30/functions/"):
		s.restConcurrency(w, r, path, body)
	case strings.HasPrefix(path, "/2020-06-30/functions/"):
		s.restCodeSigning(w, r, path)
	case strings.HasPrefix(path, "/2015-03-31/event-source-mappings"):
		s.restEventSourceMappings(w, r, region, body)
	case strings.HasPrefix(path, "/2015-03-31/functions"):
		s.restFunctions(w, r, region, body)
	default:
		writeRESTError(w, errInvalid("unsupported Lambda path"))
	}
}

func writeRESTJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if v == nil {
		return
	}
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
}

func writeRESTError(w http.ResponseWriter, err *apiError) {
	if err == nil {
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("x-amzn-ErrorType", err.typ)
	w.WriteHeader(err.status)
	_ = json.NewEncoder(w).Encode(map[string]string{
		"Type":    "User",
		"message": err.message,
		"Message": err.message,
		"__type":  err.typ,
	})
}

func restParts(path string) []string {
	path = strings.Trim(path, "/")
	if path == "" {
		return nil
	}
	raw := strings.Split(path, "/")
	out := make([]string, 0, len(raw))
	for _, p := range raw {
		if u, err := url.PathUnescape(p); err == nil {
			out = append(out, u)
		} else {
			out = append(out, p)
		}
	}
	return out
}

func (s *Service) restFunctions(w http.ResponseWriter, r *http.Request, region string, body []byte) {
	parts := restParts(r.URL.Path)
	// 2015-03-31 / functions / [name] / [sub]
	if len(parts) < 2 || parts[1] != "functions" {
		writeRESTError(w, errInvalid("unsupported Lambda path"))
		return
	}
	if len(parts) == 2 {
		switch r.Method {
		case http.MethodGet:
			s.restListFunctions(w, region)
		case http.MethodPost:
			var in createFunctionInput
			if err := json.Unmarshal(body, &in); err != nil {
				writeRESTError(w, errInvalid(err.Error()))
				return
			}
			cfg, aerr := s.createFunction(in, region)
			if aerr != nil {
				writeRESTError(w, aerr)
				return
			}
			writeRESTJSON(w, http.StatusCreated, cfg.configuration(region, "$LATEST"))
		default:
			writeRESTError(w, errInvalid("method not allowed"))
		}
		return
	}
	name := parts[2]
	if len(parts) == 3 {
		switch r.Method {
		case http.MethodGet:
			cfg, aerr := s.loadFunction(name)
			if aerr != nil {
				writeRESTError(w, aerr)
				return
			}
			writeRESTJSON(w, http.StatusOK, cfg.getFunctionOutput(region))
		case http.MethodDelete:
			if aerr := s.deleteFunction(name); aerr != nil {
				writeRESTError(w, aerr)
				return
			}
			writeRESTJSON(w, http.StatusOK, map[string]any{})
		default:
			writeRESTError(w, errInvalid("method not allowed"))
		}
		return
	}
	sub := parts[3]
	switch sub {
	case "configuration":
		if r.Method == http.MethodGet {
			cfg, aerr := s.loadFunction(name)
			if aerr != nil {
				writeRESTError(w, aerr)
				return
			}
			writeRESTJSON(w, http.StatusOK, cfg.configuration(region, "$LATEST"))
			return
		}
		if r.Method == http.MethodPut {
			var in updateConfigInput
			if err := json.Unmarshal(body, &in); err != nil {
				writeRESTError(w, errInvalid(err.Error()))
				return
			}
			cfg, aerr := s.updateFunctionConfiguration(name, in)
			if aerr != nil {
				writeRESTError(w, aerr)
				return
			}
			writeRESTJSON(w, http.StatusOK, cfg.configuration(region, "$LATEST"))
			return
		}
	case "code":
		if r.Method == http.MethodPut {
			var in updateCodeInput
			if err := json.Unmarshal(body, &in); err != nil {
				writeRESTError(w, errInvalid(err.Error()))
				return
			}
			cfg, aerr := s.updateFunctionCode(name, in)
			if aerr != nil {
				writeRESTError(w, aerr)
				return
			}
			writeRESTJSON(w, http.StatusOK, cfg.configuration(region, "$LATEST"))
			return
		}
	case "versions":
		if r.Method == http.MethodGet {
			vers, aerr := s.listVersions(name, region)
			if aerr != nil {
				writeRESTError(w, aerr)
				return
			}
			writeRESTJSON(w, http.StatusOK, map[string]any{"Versions": vers})
			return
		}
		if r.Method == http.MethodPost {
			cfg, aerr := s.loadFunction(name)
			if aerr != nil {
				writeRESTError(w, aerr)
				return
			}
			if aerr := s.publishVersion(cfg); aerr != nil {
				writeRESTError(w, aerr)
				return
			}
			got, err := s.Reg.Get(cfg.FunctionName)
			if err != nil || got == nil || len(got.PublishedVersions) == 0 {
				writeRESTError(w, errService("publish failed"))
				return
			}
			writeRESTJSON(w, http.StatusCreated, got.configuration(region, got.PublishedVersions[len(got.PublishedVersions)-1]))
			return
		}
	case "invocations":
		if r.Method == http.MethodPost {
			s.restInvoke(w, name, region, body)
			return
		}
	}
	writeRESTError(w, errInvalid("unsupported Lambda path"))
}

func (s *Service) restListFunctions(w http.ResponseWriter, region string) {
	names, err := s.Reg.List()
	if err != nil {
		writeRESTError(w, errService(err.Error()))
		return
	}
	var out []functionConfiguration
	for _, n := range names {
		c, err := s.Reg.Get(n)
		if err != nil || c == nil {
			continue
		}
		out = append(out, c.configuration(region, "$LATEST"))
	}
	writeRESTJSON(w, http.StatusOK, map[string]any{"Functions": out})
}

func (s *Service) restInvoke(w http.ResponseWriter, name, region string, payload []byte) {
	parsed, aerr := parseFunctionName(name)
	if aerr != nil {
		writeRESTError(w, aerr)
		return
	}
	if len(payload) == 0 {
		payload = []byte("{}")
	}
	if !DockerCLIAvailable() {
		writeRESTError(w, errService("lambda: docker CLI not in PATH"))
		return
	}
	out, status, err := s.InvokeWithPayload(context.Background(), parsed, region, payload)
	if err != nil {
		if strings.Contains(err.Error(), "function not found") {
			writeRESTError(w, errNotFound(err.Error()))
			return
		}
		if status == 502 {
			writeRESTError(w, errService(err.Error()))
			return
		}
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("X-Amz-Executed-Version", "$LATEST")
	if err != nil {
		code := "Unhandled"
		if e, ok := err.(*invokeErr); ok {
			code = e.code
		}
		w.Header().Set("X-Amz-Function-Error", code)
	}
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(out)
}

func (s *Service) restTags(w http.ResponseWriter, r *http.Request, path string, body []byte) {
	arn := strings.TrimPrefix(path, "/2017-03-31/tags/")
	if u, err := url.PathUnescape(arn); err == nil {
		arn = u
	}
	switch r.Method {
	case http.MethodGet:
		tags, aerr := s.listTags(arn)
		if aerr != nil {
			writeRESTError(w, aerr)
			return
		}
		writeRESTJSON(w, http.StatusOK, map[string]any{"Tags": tags})
	case http.MethodPost:
		var in struct {
			Tags map[string]string `json:"Tags"`
		}
		if err := json.Unmarshal(body, &in); err != nil {
			writeRESTError(w, errInvalid(err.Error()))
			return
		}
		if aerr := s.tagResource(arn, in.Tags); aerr != nil {
			writeRESTError(w, aerr)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	case http.MethodDelete:
		keys := r.URL.Query()["tagKeys"]
		if len(keys) == 0 {
			keys = r.URL.Query()["TagKeys"]
		}
		if aerr := s.untagResource(arn, keys); aerr != nil {
			writeRESTError(w, aerr)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	default:
		writeRESTError(w, errInvalid("method not allowed"))
	}
}

func (s *Service) restConcurrency(w http.ResponseWriter, r *http.Request, path string, body []byte) {
	parts := restParts(path)
	// version / functions / name / concurrency
	if len(parts) < 4 || parts[1] != "functions" || parts[3] != "concurrency" {
		writeRESTError(w, errInvalid("unsupported Lambda path"))
		return
	}
	name := parts[2]
	switch r.Method {
	case http.MethodGet:
		cfg, aerr := s.loadFunction(name)
		if aerr != nil {
			writeRESTError(w, aerr)
			return
		}
		out := map[string]any{}
		if cfg.ReservedConcurrentExecutions != nil {
			out["ReservedConcurrentExecutions"] = *cfg.ReservedConcurrentExecutions
		}
		writeRESTJSON(w, http.StatusOK, out)
	case http.MethodPut:
		var in struct {
			ReservedConcurrentExecutions *int `json:"ReservedConcurrentExecutions"`
		}
		if err := json.Unmarshal(body, &in); err != nil {
			writeRESTError(w, errInvalid(err.Error()))
			return
		}
		if in.ReservedConcurrentExecutions == nil {
			writeRESTError(w, errInvalid("ReservedConcurrentExecutions is required"))
			return
		}
		if aerr := s.putConcurrency(name, *in.ReservedConcurrentExecutions); aerr != nil {
			writeRESTError(w, aerr)
			return
		}
		writeRESTJSON(w, http.StatusOK, map[string]any{"ReservedConcurrentExecutions": *in.ReservedConcurrentExecutions})
	case http.MethodDelete:
		if aerr := s.deleteConcurrency(name); aerr != nil {
			writeRESTError(w, aerr)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	default:
		writeRESTError(w, errInvalid("method not allowed"))
	}
}

func (s *Service) restCodeSigning(w http.ResponseWriter, r *http.Request, path string) {
	parts := restParts(path)
	if len(parts) < 4 || parts[3] != "code-signing-config" {
		writeRESTError(w, errInvalid("unsupported Lambda path"))
		return
	}
	cfg, aerr := s.loadFunction(parts[2])
	if aerr != nil {
		writeRESTError(w, aerr)
		return
	}
	if r.Method != http.MethodGet {
		writeRESTError(w, errInvalid("Twister does not implement Lambda code signing updates"))
		return
	}
	writeRESTJSON(w, http.StatusOK, map[string]any{
		"CodeSigningConfigArn": "",
		"FunctionName":         cfg.FunctionName,
	})
}

func (s *Service) restEventSourceMappings(w http.ResponseWriter, r *http.Request, region string, body []byte) {
	parts := restParts(r.URL.Path)
	// 2015-03-31 / event-source-mappings / [uuid]
	if len(parts) == 2 {
		switch r.Method {
		case http.MethodGet:
			q := r.URL.Query()
			payload, _ := json.Marshal(map[string]string{
				"FunctionName":   q.Get("FunctionName"),
				"EventSourceArn": q.Get("EventSourceArn"),
			})
			s.handleListEventSourceMappingsREST(w, payload, region)
		case http.MethodPost:
			var in createESMReq
			if err := json.Unmarshal(body, &in); err != nil {
				writeRESTError(w, errInvalid(err.Error()))
				return
			}
			m, aerr := s.createMapping(in, region)
			if aerr != nil {
				writeRESTError(w, aerr)
				return
			}
			writeRESTJSON(w, http.StatusAccepted, s.mappingResponse(m, region))
		default:
			writeRESTError(w, errInvalid("method not allowed"))
		}
		return
	}
	if len(parts) < 3 {
		writeRESTError(w, errInvalid("unsupported Lambda path"))
		return
	}
	uuid := parts[2]
	switch r.Method {
	case http.MethodGet:
		m, err := s.Events.GetByUUID(uuid)
		if err != nil {
			writeRESTError(w, errService(err.Error()))
			return
		}
		if m == nil {
			writeRESTError(w, errNotFound("event source mapping not found"))
			return
		}
		writeRESTJSON(w, http.StatusOK, s.mappingResponse(*m, region))
	case http.MethodPut:
		m, aerr := s.updateMapping(uuid, body, region)
		if aerr != nil {
			writeRESTError(w, aerr)
			return
		}
		writeRESTJSON(w, http.StatusAccepted, s.mappingResponse(m, region))
	case http.MethodDelete:
		m, err := s.Events.GetByUUID(uuid)
		if err != nil {
			writeRESTError(w, errService(err.Error()))
			return
		}
		if m == nil {
			writeRESTError(w, errNotFound("event source mapping not found"))
			return
		}
		if err := s.Events.DeleteByUUID(uuid); err != nil {
			writeRESTError(w, errNotFound(err.Error()))
			return
		}
		m.State = "Deleting"
		writeRESTJSON(w, http.StatusAccepted, s.mappingResponse(*m, region))
	default:
		writeRESTError(w, errInvalid("method not allowed"))
	}
}

func (s *Service) handleListEventSourceMappingsREST(w http.ResponseWriter, body []byte, region string) {
	list, err := s.Events.ListEventSourceMappings()
	if err != nil {
		writeRESTError(w, errService(err.Error()))
		return
	}
	var in struct {
		FunctionName   string `json:"FunctionName"`
		EventSourceArn string `json:"EventSourceArn"`
	}
	_ = json.Unmarshal(body, &in)
	out := make([]map[string]any, 0, len(list))
	for _, m := range list {
		if in.FunctionName != "" && m.FunctionName != in.FunctionName && m.FunctionArn != in.FunctionName {
			continue
		}
		if in.EventSourceArn != "" && m.EventSourceArn != in.EventSourceArn {
			continue
		}
		out = append(out, s.mappingResponse(m, region))
	}
	writeRESTJSON(w, http.StatusOK, map[string]any{"EventSourceMappings": out})
}

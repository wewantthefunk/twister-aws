package lambda

import (
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/wewantthefunk/twister-aws/internal/s3buckets"
)

type apiError struct {
	status  int
	typ     string
	message string
}

func (e *apiError) Error() string {
	if e == nil {
		return ""
	}
	return e.message
}

func errInvalid(msg string) *apiError {
	return &apiError{status: 400, typ: "InvalidParameterValueException", message: msg}
}

func errNotFound(msg string) *apiError {
	return &apiError{status: 404, typ: "ResourceNotFoundException", message: msg}
}

func errConflict(msg string) *apiError {
	return &apiError{status: 409, typ: "ResourceConflictException", message: msg}
}

func errService(msg string) *apiError {
	return &apiError{status: 500, typ: "ServiceException", message: msg}
}

type functionConfiguration struct {
	FunctionName     string            `json:"FunctionName"`
	FunctionArn      string            `json:"FunctionArn"`
	Runtime          string            `json:"Runtime,omitempty"`
	Role             string            `json:"Role,omitempty"`
	Handler          string            `json:"Handler,omitempty"`
	CodeSize         int64             `json:"CodeSize"`
	Description      string            `json:"Description,omitempty"`
	Timeout          int               `json:"Timeout"`
	MemorySize       int               `json:"MemorySize"`
	LastModified     string            `json:"LastModified"`
	CodeSha256       string            `json:"CodeSha256"`
	Version          string            `json:"Version"`
	PackageType      string            `json:"PackageType"`
	Architectures    []string          `json:"Architectures,omitempty"`
	State            string            `json:"State"`
	LastUpdateStatus string            `json:"LastUpdateStatus"`
	Environment      *environmentBlock `json:"Environment,omitempty"`
	TracingConfig    *tracingConfig    `json:"TracingConfig,omitempty"`
}

type environmentBlock struct {
	Variables map[string]string `json:"Variables,omitempty"`
}

type tracingConfig struct {
	Mode string `json:"Mode"`
}

type functionCodeLocation struct {
	RepositoryType   string `json:"RepositoryType,omitempty"`
	ImageUri         string `json:"ImageUri,omitempty"`
	ResolvedImageUri string `json:"ResolvedImageUri,omitempty"`
}

type getFunctionOutput struct {
	Configuration functionConfiguration `json:"Configuration"`
	Code          functionCodeLocation  `json:"Code"`
	Tags          map[string]string     `json:"Tags,omitempty"`
	Concurrency   *concurrencyBlock     `json:"Concurrency,omitempty"`
}

type concurrencyBlock struct {
	ReservedConcurrentExecutions int `json:"ReservedConcurrentExecutions"`
}

func parseFunctionName(raw string) (string, *apiError) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", errInvalid("FunctionName is required")
	}
	if unesc, err := url.PathUnescape(raw); err == nil {
		raw = unesc
	}
	if strings.HasPrefix(raw, "arn:") {
		// arn:aws:lambda:region:account:function:name[:qualifier]
		parts := strings.Split(raw, ":")
		if len(parts) < 7 || parts[5] != "function" {
			return "", errInvalid("invalid function ARN")
		}
		raw = parts[6]
	}
	if i := strings.IndexByte(raw, ':'); i >= 0 {
		raw = raw[:i]
	}
	if !functionNameRe.MatchString(raw) {
		return "", errInvalid("invalid FunctionName")
	}
	return raw, nil
}

func functionNameFromARN(arn string) (string, *apiError) {
	arn = strings.TrimSpace(arn)
	if unesc, err := url.PathUnescape(arn); err == nil {
		arn = unesc
	}
	if !strings.HasPrefix(arn, "arn:") {
		return parseFunctionName(arn)
	}
	return parseFunctionName(arn)
}

func mappingUUIDFromARN(arn string) string {
	arn = strings.TrimSpace(arn)
	if unesc, err := url.PathUnescape(arn); err == nil {
		arn = unesc
	}
	const marker = ":event-source-mapping:"
	i := strings.LastIndex(arn, marker)
	if i < 0 {
		return ""
	}
	return arn[i+len(marker):]
}

func (s *Service) loadFunction(name string) (*FunctionConfig, *apiError) {
	parsed, aerr := parseFunctionName(name)
	if aerr != nil {
		return nil, aerr
	}
	cfg, err := s.Reg.Get(parsed)
	if err != nil {
		return nil, errService(err.Error())
	}
	if cfg == nil {
		return nil, errNotFound("Function not found: " + parsed)
	}
	return cfg, nil
}

func (cfg *FunctionConfig) regionOr(fallback string) string {
	if cfg != nil && cfg.Region != "" {
		return s3buckets.NormalizeRegion(cfg.Region)
	}
	return s3buckets.NormalizeRegion(fallback)
}

func (cfg *FunctionConfig) configuration(region, version string) functionConfiguration {
	if version == "" {
		version = "$LATEST"
	}
	arn := functionArnFor(cfg.regionOr(region), cfg.FunctionName)
	if version != "$LATEST" {
		arn = arn + ":" + version
	}
	out := functionConfiguration{
		FunctionName:     cfg.FunctionName,
		FunctionArn:      arn,
		Runtime:          cfg.Runtime,
		Role:             cfg.Role,
		Handler:          cfg.Handler,
		CodeSize:         cfg.CodeSize,
		Description:      cfg.Description,
		Timeout:          cfg.Timeout,
		MemorySize:       cfg.MemorySize,
		LastModified:     cfg.LastModified,
		CodeSha256:       cfg.CodeSha256,
		Version:          version,
		PackageType:      cfg.PackageType,
		Architectures:    cfg.Architectures,
		State:            "Active",
		LastUpdateStatus: "Successful",
		TracingConfig:    &tracingConfig{Mode: "PassThrough"},
	}
	if len(cfg.Environment) > 0 {
		out.Environment = &environmentBlock{Variables: cfg.Environment}
	}
	return out
}

func (cfg *FunctionConfig) getFunctionOutput(region string) getFunctionOutput {
	uri := cfg.ImageURI
	out := getFunctionOutput{
		Configuration: cfg.configuration(region, "$LATEST"),
		Code: functionCodeLocation{
			RepositoryType:   "ECR",
			ImageUri:         uri,
			ResolvedImageUri: uri,
		},
		Tags: cfg.Tags,
	}
	if cfg.ReservedConcurrentExecutions != nil {
		out.Concurrency = &concurrencyBlock{ReservedConcurrentExecutions: *cfg.ReservedConcurrentExecutions}
	}
	if out.Tags == nil {
		out.Tags = map[string]string{}
	}
	return out
}

type createFunctionInput struct {
	FunctionName  *string           `json:"FunctionName"`
	Code          *codeLocation     `json:"Code"`
	PackageType   *string           `json:"PackageType"`
	Handler       *string           `json:"Handler"`
	Role          *string           `json:"Role"`
	Timeout       *int              `json:"Timeout"`
	MemorySize    *int              `json:"MemorySize"`
	Architectures []string          `json:"Architectures"`
	Description   *string           `json:"Description"`
	Runtime       *string           `json:"Runtime"`
	Tags          map[string]string `json:"Tags"`
	Environment   *environmentBlock `json:"Environment"`
	Publish       *bool             `json:"Publish"`
}

func (s *Service) createFunction(in createFunctionInput, region string) (*FunctionConfig, *apiError) {
	if in.FunctionName == nil || *in.FunctionName == "" {
		return nil, errInvalid("FunctionName is required")
	}
	name, aerr := parseFunctionName(*in.FunctionName)
	if aerr != nil {
		return nil, aerr
	}
	pkg := "Image"
	if in.PackageType != nil && *in.PackageType != "" {
		pkg = *in.PackageType
	}
	if !strings.EqualFold(pkg, "Image") {
		return nil, errInvalid("Twister Lambda v1 supports PackageType Image only")
	}
	if in.Code == nil || in.Code.ImageUri == nil || strings.TrimSpace(*in.Code.ImageUri) == "" {
		return nil, errInvalid("Code.ImageUri is required (v1: container image only)")
	}
	cfg := &FunctionConfig{
		FunctionName:  name,
		Region:        s3buckets.NormalizeRegion(region),
		ImageURI:      strings.TrimSpace(*in.Code.ImageUri),
		Handler:       derefString(in.Handler),
		Timeout:       derefInt(in.Timeout, 30),
		MemorySize:    derefInt(in.MemorySize, 128),
		PackageType:   "Image",
		Role:          derefString(in.Role),
		Architectures: in.Architectures,
		Description:   derefString(in.Description),
		Runtime:       derefString(in.Runtime),
		Tags:          in.Tags,
		LastModified:  time.Now().UTC().Format(time.RFC3339),
	}
	if in.Environment != nil {
		cfg.Environment = in.Environment.Variables
	}
	if err := s.Reg.Create(cfg); err != nil {
		if err == errFunctionExists {
			return nil, errConflict("Function already exist: " + name)
		}
		return nil, errInvalid(err.Error())
	}
	if in.Publish != nil && *in.Publish {
		if aerr := s.publishVersion(cfg); aerr != nil {
			return nil, aerr
		}
	}
	got, err := s.Reg.Get(name)
	if err != nil || got == nil {
		return cfg, nil
	}
	return got, nil
}

type updateCodeInput struct {
	ImageUri      *string  `json:"ImageUri"`
	Architectures []string `json:"Architectures"`
}

func (s *Service) updateFunctionCode(name string, in updateCodeInput) (*FunctionConfig, *apiError) {
	cfg, aerr := s.loadFunction(name)
	if aerr != nil {
		return nil, aerr
	}
	if in.ImageUri == nil || strings.TrimSpace(*in.ImageUri) == "" {
		return nil, errInvalid("ImageUri is required (v1: container image only)")
	}
	cfg.ImageURI = strings.TrimSpace(*in.ImageUri)
	cfg.CodeSha256 = ""
	cfg.CodeSize = 0
	if len(in.Architectures) > 0 {
		cfg.Architectures = in.Architectures
	}
	cfg.LastModified = time.Now().UTC().Format(time.RFC3339)
	if err := s.Reg.Put(cfg); err != nil {
		return nil, errService(err.Error())
	}
	return cfg, nil
}

type updateConfigInput struct {
	Role        *string           `json:"Role"`
	Handler     *string           `json:"Handler"`
	Timeout     *int              `json:"Timeout"`
	MemorySize  *int              `json:"MemorySize"`
	Description *string           `json:"Description"`
	Runtime     *string           `json:"Runtime"`
	Environment *environmentBlock `json:"Environment"`
}

func (s *Service) updateFunctionConfiguration(name string, in updateConfigInput) (*FunctionConfig, *apiError) {
	cfg, aerr := s.loadFunction(name)
	if aerr != nil {
		return nil, aerr
	}
	if in.Role != nil {
		cfg.Role = *in.Role
	}
	if in.Handler != nil {
		cfg.Handler = *in.Handler
	}
	if in.Timeout != nil {
		cfg.Timeout = *in.Timeout
	}
	if in.MemorySize != nil {
		cfg.MemorySize = *in.MemorySize
	}
	if in.Description != nil {
		cfg.Description = *in.Description
	}
	if in.Runtime != nil {
		cfg.Runtime = *in.Runtime
	}
	if in.Environment != nil {
		cfg.Environment = in.Environment.Variables
	}
	cfg.LastModified = time.Now().UTC().Format(time.RFC3339)
	if err := s.Reg.Put(cfg); err != nil {
		return nil, errService(err.Error())
	}
	return cfg, nil
}

func (s *Service) deleteFunction(name string) *apiError {
	cfg, aerr := s.loadFunction(name)
	if aerr != nil {
		return aerr
	}
	if err := s.Reg.Delete(cfg.FunctionName); err != nil {
		return errService(err.Error())
	}
	return nil
}

func (s *Service) listVersions(name, region string) ([]functionConfiguration, *apiError) {
	cfg, aerr := s.loadFunction(name)
	if aerr != nil {
		return nil, aerr
	}
	out := []functionConfiguration{cfg.configuration(region, "$LATEST")}
	for _, v := range cfg.PublishedVersions {
		out = append(out, cfg.configuration(region, v))
	}
	return out, nil
}

func (s *Service) publishVersion(cfg *FunctionConfig) *apiError {
	next := 1
	if n := len(cfg.PublishedVersions); n > 0 {
		fmt.Sscanf(cfg.PublishedVersions[n-1], "%d", &next)
		next++
	}
	cfg.PublishedVersions = append(cfg.PublishedVersions, fmt.Sprintf("%d", next))
	cfg.LastModified = time.Now().UTC().Format(time.RFC3339)
	if err := s.Reg.Put(cfg); err != nil {
		return errService(err.Error())
	}
	return nil
}

func (s *Service) tagResource(arn string, tags map[string]string) *apiError {
	if uuid := mappingUUIDFromARN(arn); uuid != "" {
		m, err := s.Events.GetByUUID(uuid)
		if err != nil {
			return errService(err.Error())
		}
		if m == nil {
			return errNotFound("event source mapping not found")
		}
		if m.Tags == nil {
			m.Tags = map[string]string{}
		}
		for k, v := range tags {
			m.Tags[k] = v
		}
		if err := s.Events.UpdateByUUID(*m); err != nil {
			return errService(err.Error())
		}
		return nil
	}
	name, aerr := functionNameFromARN(arn)
	if aerr != nil {
		return aerr
	}
	cfg, aerr := s.loadFunction(name)
	if aerr != nil {
		return aerr
	}
	if cfg.Tags == nil {
		cfg.Tags = map[string]string{}
	}
	for k, v := range tags {
		cfg.Tags[k] = v
	}
	if err := s.Reg.Put(cfg); err != nil {
		return errService(err.Error())
	}
	return nil
}

func (s *Service) untagResource(arn string, keys []string) *apiError {
	if uuid := mappingUUIDFromARN(arn); uuid != "" {
		m, err := s.Events.GetByUUID(uuid)
		if err != nil {
			return errService(err.Error())
		}
		if m == nil {
			return errNotFound("event source mapping not found")
		}
		for _, k := range keys {
			delete(m.Tags, k)
		}
		if err := s.Events.UpdateByUUID(*m); err != nil {
			return errService(err.Error())
		}
		return nil
	}
	name, aerr := functionNameFromARN(arn)
	if aerr != nil {
		return aerr
	}
	cfg, aerr := s.loadFunction(name)
	if aerr != nil {
		return aerr
	}
	for _, k := range keys {
		delete(cfg.Tags, k)
	}
	if err := s.Reg.Put(cfg); err != nil {
		return errService(err.Error())
	}
	return nil
}

func (s *Service) listTags(arn string) (map[string]string, *apiError) {
	if uuid := mappingUUIDFromARN(arn); uuid != "" {
		m, err := s.Events.GetByUUID(uuid)
		if err != nil {
			return nil, errService(err.Error())
		}
		if m == nil {
			return nil, errNotFound("event source mapping not found")
		}
		if m.Tags == nil {
			return map[string]string{}, nil
		}
		return m.Tags, nil
	}
	name, aerr := functionNameFromARN(arn)
	if aerr != nil {
		return nil, aerr
	}
	cfg, aerr := s.loadFunction(name)
	if aerr != nil {
		return nil, aerr
	}
	if cfg.Tags == nil {
		return map[string]string{}, nil
	}
	return cfg.Tags, nil
}

func (s *Service) putConcurrency(name string, n int) *apiError {
	cfg, aerr := s.loadFunction(name)
	if aerr != nil {
		return aerr
	}
	cfg.ReservedConcurrentExecutions = &n
	if err := s.Reg.Put(cfg); err != nil {
		return errService(err.Error())
	}
	return nil
}

func (s *Service) deleteConcurrency(name string) *apiError {
	cfg, aerr := s.loadFunction(name)
	if aerr != nil {
		return aerr
	}
	cfg.ReservedConcurrentExecutions = nil
	if err := s.Reg.Put(cfg); err != nil {
		return errService(err.Error())
	}
	return nil
}

func mappingARN(region, uuid string) string {
	return "arn:aws:lambda:" + s3buckets.NormalizeRegion(region) + ":000000000000:event-source-mapping:" + uuid
}

func (s *Service) mappingResponse(m EventSourceMapping, region string) map[string]any {
	fnARN := m.FunctionArn
	if fnARN == "" {
		fnARN = functionArnFor(region, m.FunctionName)
	}
	last := time.Now().UTC().Unix()
	if m.LastModified != "" {
		if t, err := time.Parse(time.RFC3339, m.LastModified); err == nil {
			last = t.Unix()
		}
	}
	out := map[string]any{
		"UUID":                  m.UUID,
		"EventSourceArn":        m.EventSourceArn,
		"FunctionArn":           fnARN,
		"State":                 m.State,
		"BatchSize":             m.BatchSize,
		"LastModified":          last,
		"LastProcessingResult":  "OK",
		"StateTransitionReason": "User action",
		"EventSourceMappingArn": mappingARN(region, m.UUID),
	}
	if len(m.Tags) > 0 {
		out["Tags"] = m.Tags
	}
	return out
}

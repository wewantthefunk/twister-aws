package lambda

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/wewantthefunk/twister-aws/internal/awsserver"
	"github.com/wewantthefunk/twister-aws/internal/s3buckets"
	"github.com/wewantthefunk/twister-aws/internal/sqs"
)

// Service implements awsserver.Service for the Lambda JSON API (X-Amz-Target Lambda_20150331.*).
type Service struct {
	Reg     *Registry
	Events  *EventSourceStore
	Invoker *Invoker
}

// NewService wires registry, event source store, and invoker.
func NewService(registryRoot string) *Service {
	return &Service{
		Reg:     NewRegistry(registryRoot),
		Events:  NewEventSourceStore(registryRoot),
		Invoker: &Invoker{},
	}
}

// ServiceName implements awsserver.Service.
func (s *Service) ServiceName() string { return "lambda" }

// Handle implements awsserver.Service (op is e.g. "Invoke", "CreateFunction").
func (s *Service) Handle(w http.ResponseWriter, r *http.Request, op string, body []byte) {
	if s == nil {
		http.Error(w, "not configured", http.StatusInternalServerError)
		return
	}
	region := awsserver.RegionFromContext(r.Context())
	switch op {
	case "CreateFunction":
		s.handleCreateFunction(w, body, region)
	case "Invoke":
		s.handleInvoke(w, body, region)
	case "GetFunction":
		s.handleGetFunction(w, body, region)
	case "GetFunctionConfiguration":
		s.handleGetFunctionConfiguration(w, body, region)
	case "DeleteFunction":
		s.handleDeleteFunction(w, body)
	case "ListFunctions":
		s.handleListFunctions(w, r, region)
	case "UpdateFunctionCode":
		s.handleUpdateFunctionCode(w, body, region)
	case "UpdateFunctionConfiguration":
		s.handleUpdateFunctionConfiguration(w, body, region)
	case "ListVersionsByFunction":
		s.handleListVersions(w, body, region)
	case "PublishVersion":
		s.handlePublishVersion(w, body, region)
	case "ListTags":
		s.handleListTags(w, body)
	case "TagResource":
		s.handleTagResource(w, body)
	case "UntagResource":
		s.handleUntagResource(w, body)
	case "GetFunctionConcurrency":
		s.handleGetConcurrency(w, body)
	case "PutFunctionConcurrency":
		s.handlePutConcurrency(w, body)
	case "DeleteFunctionConcurrency":
		s.handleDeleteConcurrency(w, body)
	case "CreateEventSourceMapping":
		s.handleCreateEventSourceMapping(w, body, region)
	case "GetEventSourceMapping":
		s.handleGetEventSourceMapping(w, r, body, region)
	case "UpdateEventSourceMapping":
		s.handleUpdateEventSourceMapping(w, r, body, region)
	case "DeleteEventSourceMapping":
		s.handleDeleteEventSourceMapping(w, r, body, region)
	case "ListEventSourceMappings":
		s.handleListEventSourceMappings(w, body, region)
	default:
		awsserver.WriteJSON(w, http.StatusBadRequest, awsserver.ErrorResponse{
			Type:    "InvalidParameterValueException",
			Message: "unknown operation: " + op,
		})
	}
}

func writeAPIErrorJSON(w http.ResponseWriter, err *apiError) {
	if err == nil {
		return
	}
	awsserver.WriteJSON(w, err.status, awsserver.ErrorResponse{Type: err.typ, Message: err.message})
}

// OnSQSMessages is registered as sqs.Manager.DequeueHook; runs after non-peek receives.
func (s *Service) OnSQSMessages(region, queueName string, msgs []sqs.Message) {
	if s == nil || s.Invoker == nil || s.Events == nil || s.Reg == nil || len(msgs) == 0 {
		return
	}
	fn, err := s.Events.FindFunctionForSQS(region, queueName)
	if err != nil || fn == "" {
		return
	}
	ev, err := buildSQSEventForLambda(region, queueName, msgs)
	if err != nil {
		return
	}
	_, _, _ = s.InvokeWithPayload(context.Background(), fn, region, ev)
}

// InvokeWithPayload runs the container with JSON payload bytes (used from HTTP and SQS).
func (s *Service) InvokeWithPayload(ctx context.Context, functionName, region string, payload []byte) ([]byte, int, error) {
	cfg, err := s.Reg.Get(functionName)
	if err != nil {
		return nil, 0, err
	}
	if cfg == nil {
		return nil, 0, fmt.Errorf("lambda: function not found: %s", functionName)
	}
	if !DockerCLIAvailable() {
		return nil, 0, fmt.Errorf("lambda: docker CLI not in PATH")
	}
	env := map[string]string{
		"AWS_LAMBDA_FUNCTION_NAME":        cfg.FunctionName,
		"AWS_LAMBDA_FUNCTION_MEMORY_SIZE": fmt.Sprintf("%d", cfg.MemorySize),
		"AWS_DEFAULT_REGION":              s3buckets.NormalizeRegion(region),
		"AWS_REGION":                      s3buckets.NormalizeRegion(region),
		"LAMBDA_TASK_ROOT":                "/var/task",
	}
	if cfg.Handler != "" {
		env["_HANDLER"] = cfg.Handler
	}
	rid := makeRequestID()
	env["AWS_REQUEST_ID"] = rid
	tmo := cfg.Timeout
	mem := cfg.MemorySize
	res := s.Invoker.Run(ctx, cfg.ImageURI, payload, env, mem, tmo)
	if res.Err != nil && res.ExitCode == -1 {
		return res.Stdout, 502, res.Err
	}
	if res.ExitCode != 0 {
		return res.Stdout, 200, &invokeErr{code: "Unhandled", exit: res.ExitCode, stderr: string(res.Stderr)}
	}
	return res.Stdout, 200, nil
}

type invokeErr struct {
	code, stderr string
	exit         int
}

func (e *invokeErr) Error() string { return e.code }

func makeRequestID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

type codeLocation struct {
	ImageUri *string `json:"ImageUri"`
}

func (s *Service) handleCreateFunction(w http.ResponseWriter, body []byte, region string) {
	var in createFunctionInput
	if err := json.Unmarshal(body, &in); err != nil {
		awsserver.WriteJSON(w, http.StatusBadRequest, awsserver.ErrorResponse{Type: "InvalidParameterValueException", Message: err.Error()})
		return
	}
	cfg, aerr := s.createFunction(in, region)
	if aerr != nil {
		writeAPIErrorJSON(w, aerr)
		return
	}
	awsserver.WriteJSON(w, http.StatusOK, cfg.configuration(region, "$LATEST"))
}

func functionArnFor(region, name string) string {
	return "arn:aws:lambda:" + s3buckets.NormalizeRegion(region) + ":000000000000:function:" + name
}

func derefString(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

func derefInt(p *int, def int) int {
	if p == nil {
		return def
	}
	return *p
}

type nameOnly struct {
	FunctionName *string `json:"FunctionName"`
	Resource     *string `json:"Resource"`
}

func functionNameFromBody(body []byte) string {
	var in nameOnly
	_ = json.Unmarshal(body, &in)
	if in.FunctionName != nil {
		return *in.FunctionName
	}
	return ""
}

func (s *Service) handleGetFunction(w http.ResponseWriter, body []byte, region string) {
	cfg, aerr := s.loadFunction(functionNameFromBody(body))
	if aerr != nil {
		writeAPIErrorJSON(w, aerr)
		return
	}
	awsserver.WriteJSON(w, http.StatusOK, cfg.getFunctionOutput(region))
}

func (s *Service) handleGetFunctionConfiguration(w http.ResponseWriter, body []byte, region string) {
	cfg, aerr := s.loadFunction(functionNameFromBody(body))
	if aerr != nil {
		writeAPIErrorJSON(w, aerr)
		return
	}
	awsserver.WriteJSON(w, http.StatusOK, cfg.configuration(region, "$LATEST"))
}

func (s *Service) handleDeleteFunction(w http.ResponseWriter, body []byte) {
	if aerr := s.deleteFunction(functionNameFromBody(body)); aerr != nil {
		writeAPIErrorJSON(w, aerr)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Service) handleUpdateFunctionCode(w http.ResponseWriter, body []byte, region string) {
	var in updateCodeInput
	_ = json.Unmarshal(body, &in)
	cfg, aerr := s.updateFunctionCode(functionNameFromBody(body), in)
	if aerr != nil {
		writeAPIErrorJSON(w, aerr)
		return
	}
	awsserver.WriteJSON(w, http.StatusOK, cfg.configuration(region, "$LATEST"))
}

func (s *Service) handleUpdateFunctionConfiguration(w http.ResponseWriter, body []byte, region string) {
	var in updateConfigInput
	_ = json.Unmarshal(body, &in)
	cfg, aerr := s.updateFunctionConfiguration(functionNameFromBody(body), in)
	if aerr != nil {
		writeAPIErrorJSON(w, aerr)
		return
	}
	awsserver.WriteJSON(w, http.StatusOK, cfg.configuration(region, "$LATEST"))
}

func (s *Service) handleListVersions(w http.ResponseWriter, body []byte, region string) {
	vers, aerr := s.listVersions(functionNameFromBody(body), region)
	if aerr != nil {
		writeAPIErrorJSON(w, aerr)
		return
	}
	awsserver.WriteJSON(w, http.StatusOK, map[string]any{"Versions": vers})
}

func (s *Service) handlePublishVersion(w http.ResponseWriter, body []byte, region string) {
	cfg, aerr := s.loadFunction(functionNameFromBody(body))
	if aerr != nil {
		writeAPIErrorJSON(w, aerr)
		return
	}
	if aerr := s.publishVersion(cfg); aerr != nil {
		writeAPIErrorJSON(w, aerr)
		return
	}
	got, err := s.Reg.Get(cfg.FunctionName)
	if err != nil || got == nil || len(got.PublishedVersions) == 0 {
		writeAPIErrorJSON(w, errService("publish failed"))
		return
	}
	awsserver.WriteJSON(w, http.StatusOK, got.configuration(region, got.PublishedVersions[len(got.PublishedVersions)-1]))
}

func resourceFromBody(body []byte) string {
	var in nameOnly
	_ = json.Unmarshal(body, &in)
	if in.Resource != nil {
		return *in.Resource
	}
	if in.FunctionName != nil {
		return *in.FunctionName
	}
	return ""
}

func (s *Service) handleListTags(w http.ResponseWriter, body []byte) {
	tags, aerr := s.listTags(resourceFromBody(body))
	if aerr != nil {
		writeAPIErrorJSON(w, aerr)
		return
	}
	awsserver.WriteJSON(w, http.StatusOK, map[string]any{"Tags": tags})
}

func (s *Service) handleTagResource(w http.ResponseWriter, body []byte) {
	var in struct {
		Resource *string           `json:"Resource"`
		Tags     map[string]string `json:"Tags"`
	}
	_ = json.Unmarshal(body, &in)
	arn := ""
	if in.Resource != nil {
		arn = *in.Resource
	}
	if aerr := s.tagResource(arn, in.Tags); aerr != nil {
		writeAPIErrorJSON(w, aerr)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Service) handleUntagResource(w http.ResponseWriter, body []byte) {
	var in struct {
		Resource *string  `json:"Resource"`
		TagKeys  []string `json:"TagKeys"`
	}
	_ = json.Unmarshal(body, &in)
	arn := ""
	if in.Resource != nil {
		arn = *in.Resource
	}
	if aerr := s.untagResource(arn, in.TagKeys); aerr != nil {
		writeAPIErrorJSON(w, aerr)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Service) handleGetConcurrency(w http.ResponseWriter, body []byte) {
	cfg, aerr := s.loadFunction(functionNameFromBody(body))
	if aerr != nil {
		writeAPIErrorJSON(w, aerr)
		return
	}
	out := map[string]any{}
	if cfg.ReservedConcurrentExecutions != nil {
		out["ReservedConcurrentExecutions"] = *cfg.ReservedConcurrentExecutions
	}
	awsserver.WriteJSON(w, http.StatusOK, out)
}

func (s *Service) handlePutConcurrency(w http.ResponseWriter, body []byte) {
	var in struct {
		FunctionName                 *string `json:"FunctionName"`
		ReservedConcurrentExecutions *int    `json:"ReservedConcurrentExecutions"`
	}
	_ = json.Unmarshal(body, &in)
	name := derefString(in.FunctionName)
	if in.ReservedConcurrentExecutions == nil {
		writeAPIErrorJSON(w, errInvalid("ReservedConcurrentExecutions is required"))
		return
	}
	if aerr := s.putConcurrency(name, *in.ReservedConcurrentExecutions); aerr != nil {
		writeAPIErrorJSON(w, aerr)
		return
	}
	awsserver.WriteJSON(w, http.StatusOK, map[string]any{"ReservedConcurrentExecutions": *in.ReservedConcurrentExecutions})
}

func (s *Service) handleDeleteConcurrency(w http.ResponseWriter, body []byte) {
	if aerr := s.deleteConcurrency(functionNameFromBody(body)); aerr != nil {
		writeAPIErrorJSON(w, aerr)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

type listFuncResp struct {
	Functions []functionConfiguration `json:"Functions"`
}

func (s *Service) handleListFunctions(w http.ResponseWriter, r *http.Request, signRegion string) {
	names, err := s.Reg.List()
	if err != nil {
		awsserver.WriteJSON(w, http.StatusInternalServerError, awsserver.ErrorResponse{Type: "ServiceException", Message: err.Error()})
		return
	}
	region := awsserver.RegionFromContext(r.Context())
	if region == "" {
		region = signRegion
	}
	var out []functionConfiguration
	for _, n := range names {
		c, err := s.Reg.Get(n)
		if err != nil || c == nil {
			continue
		}
		out = append(out, c.configuration(region, "$LATEST"))
	}
	awsserver.WriteJSON(w, http.StatusOK, listFuncResp{Functions: out})
}

type invokeRequest struct {
	FunctionName   *string          `json:"FunctionName"`
	Payload        *json.RawMessage `json:"Payload"`
	InvocationType *string          `json:"InvocationType"`
}

type invokeResponse struct {
	StatusCode      int    `json:"StatusCode"`
	FunctionError   string `json:"FunctionError,omitempty"`
	ExecutedVersion string `json:"ExecutedVersion"`
	Payload         string `json:"Payload"`
	LogResult       string `json:"LogResult,omitempty"`
}

func (s *Service) handleInvoke(w http.ResponseWriter, body []byte, region string) {
	var in invokeRequest
	if err := json.Unmarshal(body, &in); err != nil {
		awsserver.WriteJSON(w, http.StatusBadRequest, awsserver.ErrorResponse{Type: "InvalidRequestContentException", Message: err.Error()})
		return
	}
	if in.FunctionName == nil || *in.FunctionName == "" {
		awsserver.WriteJSON(w, http.StatusBadRequest, awsserver.ErrorResponse{Type: "InvalidParameterValueException", Message: "FunctionName is required"})
		return
	}
	payload := []byte("{}")
	if in.Payload != nil && len(*in.Payload) > 0 {
		payload = *in.Payload
	}
	s.writeJSONInvoke(w, *in.FunctionName, region, payload)
}

func (s *Service) writeJSONInvoke(w http.ResponseWriter, functionName, region string, payload []byte) {
	if !DockerCLIAvailable() {
		awsserver.WriteJSON(w, http.StatusInternalServerError, awsserver.ErrorResponse{Type: "ServiceException", Message: "lambda: docker CLI not in PATH"})
		return
	}
	out, status, err := s.InvokeWithPayload(context.Background(), functionName, region, payload)
	if err != nil {
		if strings.Contains(err.Error(), "function not found") {
			awsserver.WriteJSON(w, http.StatusNotFound, awsserver.ErrorResponse{Type: "ResourceNotFoundException", Message: err.Error()})
			return
		}
		if status == 502 {
			awsserver.WriteJSON(w, http.StatusBadGateway, awsserver.ErrorResponse{Type: "ServiceException", Message: err.Error()})
			return
		}
	}
	inv := invokeResponse{ExecutedVersion: "$LATEST", StatusCode: 200, Payload: base64.StdEncoding.EncodeToString(out)}
	if err != nil {
		if e, ok := err.(*invokeErr); ok {
			inv.FunctionError = e.code
		} else {
			inv.FunctionError = "Unhandled"
		}
	}
	awsserver.WriteJSON(w, http.StatusOK, inv)
}

type createESMReq struct {
	EventSourceArn *string           `json:"EventSourceArn"`
	FunctionName   *string           `json:"FunctionName"`
	BatchSize      *int              `json:"BatchSize"`
	Enabled        *bool             `json:"Enabled"`
	Tags           map[string]string `json:"Tags"`
}

func (s *Service) createMapping(in createESMReq, region string) (EventSourceMapping, *apiError) {
	if in.EventSourceArn == nil || in.FunctionName == nil {
		return EventSourceMapping{}, errInvalid("EventSourceArn and FunctionName are required")
	}
	arn := strings.TrimSpace(*in.EventSourceArn)
	if _, _, err := parseSQSResourceFromARN(arn); err != nil {
		return EventSourceMapping{}, errInvalid("EventSourceArn must be an SQS queue ARN: " + err.Error())
	}
	fn, aerr := s.loadFunction(*in.FunctionName)
	if aerr != nil {
		return EventSourceMapping{}, aerr
	}
	u := newUUIDv4()
	st := "Enabled"
	if in.Enabled != nil && !*in.Enabled {
		st = "Disabled"
	}
	bs := 10
	if in.BatchSize != nil && *in.BatchSize > 0 {
		bs = *in.BatchSize
	}
	m := EventSourceMapping{
		UUID:           u,
		EventSourceArn: arn,
		FunctionName:   fn.FunctionName,
		FunctionArn:    functionArnFor(fn.regionOr(region), fn.FunctionName),
		State:          st,
		BatchSize:      bs,
		LastModified:   time.Now().UTC().Format(time.RFC3339),
		Tags:           in.Tags,
	}
	if err := s.Events.AddEventSourceMapping(m); err != nil {
		return EventSourceMapping{}, errConflict(err.Error())
	}
	return m, nil
}

func (s *Service) handleCreateEventSourceMapping(w http.ResponseWriter, body []byte, region string) {
	var in createESMReq
	if err := json.Unmarshal(body, &in); err != nil {
		awsserver.WriteJSON(w, http.StatusBadRequest, awsserver.ErrorResponse{Type: "InvalidParameterValueException", Message: err.Error()})
		return
	}
	m, aerr := s.createMapping(in, region)
	if aerr != nil {
		writeAPIErrorJSON(w, aerr)
		return
	}
	awsserver.WriteJSON(w, http.StatusOK, s.mappingResponse(m, region))
}

func parseSQSResourceFromARN(arn string) (region, queueName string, err error) {
	arn = strings.TrimSpace(arn)
	const p = "arn:aws:sqs:"
	if !strings.HasPrefix(arn, p) {
		return "", "", fmt.Errorf("not an SQS arn")
	}
	rest := strings.TrimPrefix(arn, p)
	parts := strings.SplitN(rest, ":", 3)
	if len(parts) < 3 {
		return "", "", fmt.Errorf("invalid SQS arn")
	}
	return parts[0], parts[2], nil
}

func newUUIDv4() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

func uuidFromReq(r *http.Request, body []byte) string {
	var in struct {
		UUID *string `json:"UUID"`
	}
	_ = json.Unmarshal(body, &in)
	if in.UUID != nil && strings.TrimSpace(*in.UUID) != "" {
		return strings.TrimSpace(*in.UUID)
	}
	if r != nil {
		return strings.TrimSpace(r.URL.Query().Get("UUID"))
	}
	return ""
}

func (s *Service) handleGetEventSourceMapping(w http.ResponseWriter, r *http.Request, body []byte, region string) {
	uuid := uuidFromReq(r, body)
	if uuid == "" {
		writeAPIErrorJSON(w, errInvalid("UUID is required"))
		return
	}
	m, err := s.Events.GetByUUID(uuid)
	if err != nil {
		writeAPIErrorJSON(w, errService(err.Error()))
		return
	}
	if m == nil {
		writeAPIErrorJSON(w, errNotFound("event source mapping not found"))
		return
	}
	awsserver.WriteJSON(w, http.StatusOK, s.mappingResponse(*m, region))
}

func (s *Service) updateMapping(uuid string, body []byte, region string) (EventSourceMapping, *apiError) {
	if uuid == "" {
		return EventSourceMapping{}, errInvalid("UUID is required")
	}
	m, err := s.Events.GetByUUID(uuid)
	if err != nil {
		return EventSourceMapping{}, errService(err.Error())
	}
	if m == nil {
		return EventSourceMapping{}, errNotFound("event source mapping not found")
	}
	var in struct {
		FunctionName *string `json:"FunctionName"`
		BatchSize    *int    `json:"BatchSize"`
		Enabled      *bool   `json:"Enabled"`
	}
	_ = json.Unmarshal(body, &in)
	if in.FunctionName != nil && *in.FunctionName != "" {
		fn, aerr := s.loadFunction(*in.FunctionName)
		if aerr != nil {
			return EventSourceMapping{}, aerr
		}
		m.FunctionName = fn.FunctionName
		m.FunctionArn = functionArnFor(fn.regionOr(region), fn.FunctionName)
	}
	if in.BatchSize != nil && *in.BatchSize > 0 {
		m.BatchSize = *in.BatchSize
	}
	if in.Enabled != nil {
		if *in.Enabled {
			m.State = "Enabled"
		} else {
			m.State = "Disabled"
		}
	}
	m.LastModified = time.Now().UTC().Format(time.RFC3339)
	if err := s.Events.UpdateByUUID(*m); err != nil {
		return EventSourceMapping{}, errService(err.Error())
	}
	return *m, nil
}

func (s *Service) handleUpdateEventSourceMapping(w http.ResponseWriter, r *http.Request, body []byte, region string) {
	m, aerr := s.updateMapping(uuidFromReq(r, body), body, region)
	if aerr != nil {
		writeAPIErrorJSON(w, aerr)
		return
	}
	awsserver.WriteJSON(w, http.StatusOK, s.mappingResponse(m, region))
}

func (s *Service) handleDeleteEventSourceMapping(w http.ResponseWriter, r *http.Request, body []byte, region string) {
	uuid := uuidFromReq(r, body)
	if uuid == "" {
		writeAPIErrorJSON(w, errInvalid("UUID is required"))
		return
	}
	m, err := s.Events.GetByUUID(uuid)
	if err != nil {
		writeAPIErrorJSON(w, errService(err.Error()))
		return
	}
	if m == nil {
		writeAPIErrorJSON(w, errNotFound("event source mapping not found"))
		return
	}
	if err := s.Events.DeleteByUUID(uuid); err != nil {
		writeAPIErrorJSON(w, errNotFound(err.Error()))
		return
	}
	m.State = "Deleting"
	awsserver.WriteJSON(w, http.StatusOK, s.mappingResponse(*m, region))
}

func (s *Service) handleListEventSourceMappings(w http.ResponseWriter, body []byte, region string) {
	list, err := s.Events.ListEventSourceMappings()
	if err != nil {
		awsserver.WriteJSON(w, http.StatusInternalServerError, awsserver.ErrorResponse{Type: "ServiceException", Message: err.Error()})
		return
	}
	var filterFn, filterARN string
	var in struct {
		FunctionName   *string `json:"FunctionName"`
		EventSourceArn *string `json:"EventSourceArn"`
	}
	_ = json.Unmarshal(body, &in)
	if in.FunctionName != nil {
		filterFn = *in.FunctionName
	}
	if in.EventSourceArn != nil {
		filterARN = *in.EventSourceArn
	}
	out := make([]map[string]any, 0, len(list))
	for _, m := range list {
		if filterFn != "" && m.FunctionName != filterFn && m.FunctionArn != filterFn {
			continue
		}
		if filterARN != "" && m.EventSourceArn != filterARN {
			continue
		}
		out = append(out, s.mappingResponse(m, region))
	}
	awsserver.WriteJSON(w, http.StatusOK, map[string]any{"EventSourceMappings": out})
}

func buildSQSEventForLambda(region, queueName string, msgs []sqs.Message) ([]byte, error) {
	arn := "arn:aws:sqs:" + s3buckets.NormalizeRegion(region) + ":000000000000:" + queueName
	type rec struct {
		MessageId      string `json:"messageId"`
		ReceiptHandle  string `json:"receiptHandle"`
		Body           string `json:"body"`
		AwsRegion      string `json:"awsRegion"`
		EventSourceARN string `json:"eventSourceARN"`
		EventSource    string `json:"eventSource"`
	}
	region = s3buckets.NormalizeRegion(region)
	var recs []rec
	for _, m := range msgs {
		recs = append(recs, rec{
			MessageId:      m.MessageID,
			ReceiptHandle:  m.ReceiptHandle,
			Body:           m.Body,
			AwsRegion:      region,
			EventSourceARN: arn,
			EventSource:    "aws:sqs",
		})
	}
	ev := struct {
		Records []rec `json:"Records"`
	}{Records: recs}
	return json.Marshal(ev)
}

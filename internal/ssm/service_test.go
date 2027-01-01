package ssm

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/wewantthefunk/twister-aws/internal/awsserver"
	"github.com/wewantthefunk/twister-aws/internal/paramstore"
)

func testParamCSV(t *testing.T) string {
	t.Helper()
	return filepath.Join(t.TempDir(), "parameters.csv")
}

func TestService_GetParameter(t *testing.T) {
	st := paramstore.NewStore()
	st.Put(&paramstore.ParameterRecord{
		Region: "eu-central-1", Name: "/n", Type: "String", Value: "v", Version: 3, LastModified: time.Unix(20, 0).UTC(),
	})
	sv := New(st, testParamCSV(t))
	body := `{"Name":"/n"}`
	rr := httptest.NewRecorder()
	ctx := awsserver.WithSigningRegion(context.Background(), "eu-central-1")
	sv.Handle(rr, httptest.NewRequest(http.MethodPost, "/", nil).WithContext(ctx), "GetParameter", []byte(body))
	if rr.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rr.Code, rr.Body.String())
	}
	var out struct {
		Parameter struct {
			Name    string
			Value   string
			Version int
		} `json:"Parameter"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out.Parameter.Name != "/n" || out.Parameter.Value != "v" || out.Parameter.Version != 3 {
		t.Fatalf("got %+v", out)
	}
}

func TestService_GetParameter_wrongRegion(t *testing.T) {
	st := paramstore.NewStore()
	st.Put(&paramstore.ParameterRecord{Region: "ap-northeast-1", Name: "/only-tokyo", Type: "String", Value: "x", Version: 1, LastModified: time.Unix(1, 0).UTC()})
	sv := New(st, testParamCSV(t))
	ctx := awsserver.WithSigningRegion(context.Background(), "us-east-1")
	rr := httptest.NewRecorder()
	sv.Handle(rr, httptest.NewRequest(http.MethodPost, "/", nil).WithContext(ctx), "GetParameter", []byte(`{"Name":"/only-tokyo"}`))
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("status %d: %s", rr.Code, rr.Body.String())
	}
}

func TestService_PutParameter_createAndOverwrite(t *testing.T) {
	p := filepath.Join(t.TempDir(), "p.csv")
	st := paramstore.NewStore()
	sv := New(st, p)
	ctx := awsserver.WithSigningRegion(context.Background(), "us-east-1")
	body1 := `{"Name":"/k","Value":"a","Type":"String"}`
	rr1 := httptest.NewRecorder()
	sv.Handle(rr1, httptest.NewRequest(http.MethodPost, "/", nil).WithContext(ctx), "PutParameter", []byte(body1))
	if rr1.Code != http.StatusOK {
		t.Fatalf("create: %d %s", rr1.Code, rr1.Body.String())
	}
	if st.LookupInRegion("/k", "us-east-1") == nil || st.LookupInRegion("/k", "us-east-1").Value != "a" {
		t.Fatal("store after create")
	}
	b, _ := os.ReadFile(p)
	if !strings.Contains(string(b), "/k") {
		t.Fatalf("csv: %s", b)
	}

	body2 := `{"Name":"/k","Value":"b","Type":"String","Overwrite":true}`
	rr2 := httptest.NewRecorder()
	sv.Handle(rr2, httptest.NewRequest(http.MethodPost, "/", nil).WithContext(ctx), "PutParameter", []byte(body2))
	if rr2.Code != http.StatusOK {
		t.Fatalf("update: %d", rr2.Code)
	}
	if st.LookupInRegion("/k", "us-east-1").Value != "b" {
		t.Fatal("v2")
	}
}

func TestService_GetParameter_SecureString_requiresDecryption(t *testing.T) {
	st := paramstore.NewStore()
	st.Put(&paramstore.ParameterRecord{Region: "us-east-1", Name: "/s", Type: "SecureString", Value: "secret", Version: 1, LastModified: time.Unix(1, 0).UTC()})
	sv := New(st, testParamCSV(t))
	ctx := awsserver.WithSigningRegion(context.Background(), "us-east-1")
	rr := httptest.NewRecorder()
	sv.Handle(rr, httptest.NewRequest(http.MethodPost, "/", nil).WithContext(ctx), "GetParameter", []byte(`{"Name":"/s","WithDecryption":false}`))
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("got %d", rr.Code)
	}
}

func TestService_unknownOperation(t *testing.T) {
	sv := New(paramstore.NewStore(), testParamCSV(t))
	rr := httptest.NewRecorder()
	sv.Handle(rr, httptest.NewRequest(http.MethodPost, "/", nil), "GetParameters", nil)
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("status %d", rr.Code)
	}
}

func TestService_terraformParameterLifecycle(t *testing.T) {
	p := filepath.Join(t.TempDir(), "p.csv")
	st := paramstore.NewStore()
	sv := New(st, p)
	ctx := awsserver.WithSigningRegion(context.Background(), "us-east-1")

	create := `{"Name":"/tf/param","Value":"one","Type":"String","Description":"demo","Tags":[{"Key":"owner","Value":"tf"}]}`
	rr := httptest.NewRecorder()
	sv.Handle(rr, httptest.NewRequest(http.MethodPost, "/", nil).WithContext(ctx), "PutParameter", []byte(create))
	if rr.Code != http.StatusOK {
		t.Fatalf("put: %d %s", rr.Code, rr.Body.String())
	}

	rr = httptest.NewRecorder()
	sv.Handle(rr, httptest.NewRequest(http.MethodPost, "/", nil).WithContext(ctx), "GetParameter", []byte(`{"Name":"/tf/param","WithDecryption":true}`))
	if rr.Code != http.StatusOK {
		t.Fatalf("get: %d %s", rr.Code, rr.Body.String())
	}

	rr = httptest.NewRecorder()
	sv.Handle(rr, httptest.NewRequest(http.MethodPost, "/", nil).WithContext(ctx), "DescribeParameters", []byte(`{"ParameterFilters":[{"Key":"Name","Option":"Equals","Values":["/tf/param"]}]}`))
	if rr.Code != http.StatusOK {
		t.Fatalf("describe: %d %s", rr.Code, rr.Body.String())
	}
	var desc struct {
		Parameters []struct {
			Name        string
			Description string
			Tier        string
			DataType    string
		} `json:"Parameters"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &desc); err != nil {
		t.Fatal(err)
	}
	if len(desc.Parameters) != 1 || desc.Parameters[0].Description != "demo" || desc.Parameters[0].Tier != "Standard" {
		t.Fatalf("describe out %+v", desc)
	}

	rr = httptest.NewRecorder()
	sv.Handle(rr, httptest.NewRequest(http.MethodPost, "/", nil).WithContext(ctx), "ListTagsForResource", []byte(`{"ResourceType":"Parameter","ResourceId":"/tf/param"}`))
	if rr.Code != http.StatusOK || !strings.Contains(rr.Body.String(), `"owner"`) {
		t.Fatalf("list tags: %d %s", rr.Code, rr.Body.String())
	}

	rr = httptest.NewRecorder()
	sv.Handle(rr, httptest.NewRequest(http.MethodPost, "/", nil).WithContext(ctx), "AddTagsToResource", []byte(`{"ResourceType":"Parameter","ResourceId":"/tf/param","Tags":[{"Key":"env","Value":"dev"}]}`))
	if rr.Code != http.StatusOK {
		t.Fatalf("add tags: %d %s", rr.Code, rr.Body.String())
	}

	rr = httptest.NewRecorder()
	sv.Handle(rr, httptest.NewRequest(http.MethodPost, "/", nil).WithContext(ctx), "RemoveTagsFromResource", []byte(`{"ResourceType":"Parameter","ResourceId":"/tf/param","TagKeys":["owner"]}`))
	if rr.Code != http.StatusOK {
		t.Fatalf("remove tags: %d %s", rr.Code, rr.Body.String())
	}

	rr = httptest.NewRecorder()
	sv.Handle(rr, httptest.NewRequest(http.MethodPost, "/", nil).WithContext(ctx), "PutParameter", []byte(`{"Name":"/tf/param","Value":"two","Type":"String","Overwrite":true}`))
	if rr.Code != http.StatusOK {
		t.Fatalf("overwrite: %d %s", rr.Code, rr.Body.String())
	}
	rec := st.LookupInRegion("/tf/param", "us-east-1")
	if rec == nil || rec.Value != "two" || rec.Tags["env"] != "dev" || rec.Description != "demo" {
		t.Fatalf("after overwrite %#v", rec)
	}

	rr = httptest.NewRecorder()
	sv.Handle(rr, httptest.NewRequest(http.MethodPost, "/", nil).WithContext(ctx), "DeleteParameter", []byte(`{"Name":"/tf/param"}`))
	if rr.Code != http.StatusOK {
		t.Fatalf("delete: %d %s", rr.Code, rr.Body.String())
	}
	if st.LookupInRegion("/tf/param", "us-east-1") != nil {
		t.Fatal("parameter still present")
	}
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), "/tf/param") {
		t.Fatalf("csv still has parameter: %s", b)
	}

	rr = httptest.NewRecorder()
	sv.Handle(rr, httptest.NewRequest(http.MethodPost, "/", nil).WithContext(ctx), "DeleteParameter", []byte(`{"Name":"/tf/param"}`))
	if rr.Code != http.StatusBadRequest || !strings.Contains(rr.Body.String(), "ParameterNotFound") {
		t.Fatalf("missing delete: %d %s", rr.Code, rr.Body.String())
	}
}

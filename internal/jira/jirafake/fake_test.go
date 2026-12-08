package jirafake

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/momchilborisov05-eng/self-service-ops-portal/internal/httpx"
	"github.com/momchilborisov05-eng/self-service-ops-portal/internal/jira"
)

const (
	email = "bot@northwind.example"
	token = "tok"
)

func newServer(t *testing.T) (*Fake, *httptest.Server) {
	t.Helper()
	f := New(email, token)
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	return f, srv
}

func do(t *testing.T, method, url, body string, auth bool, contentType string) (int, string) {
	t.Helper()
	req, err := http.NewRequest(method, url, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	if auth {
		req.SetBasicAuth(email, token)
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

const createBody = `{"serviceDeskId":"1","requestTypeId":"12","requestFieldValues":{"summary":"S","description":"D"}}`

func TestClientAgainstFake(t *testing.T) {
	f, srv := newServer(t)
	c, err := jira.New(jira.Config{
		BaseURL: srv.URL, Email: email, APIToken: token, ServiceDeskID: "1",
		Retry: httpx.Retry{Attempts: 2, BaseDelay: time.Millisecond, MaxDelay: 2 * time.Millisecond},
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	key, err := c.CreateTicket(ctx, "12", "S", "D")
	if err != nil || key != "NW-1" {
		t.Fatalf("create: %q %v", key, err)
	}
	if err := c.Comment(ctx, key, "hello"); err != nil {
		t.Fatal(err)
	}
	if err := c.Transition(ctx, key, "Start progress"); err != nil {
		t.Fatal(err)
	}
	calls := f.Calls()
	want := []struct{ method, path string }{
		{"POST", "/rest/servicedeskapi/request"},
		{"POST", "/rest/servicedeskapi/request/NW-1/comment"},
		{"GET", "/rest/servicedeskapi/request/NW-1/transition"},
		{"POST", "/rest/servicedeskapi/request/NW-1/transition"},
	}
	if len(calls) != len(want) {
		t.Fatalf("calls %+v, want %d entries", calls, len(want))
	}
	for i, w := range want {
		if calls[i].Method != w.method || calls[i].Path != w.path {
			t.Errorf("call %d = %s %s, want %s %s", i, calls[i].Method, calls[i].Path, w.method, w.path)
		}
	}
	if calls[3].Body != `{"id":"11"}` {
		t.Errorf("transition body %q", calls[3].Body)
	}
}

func TestSecondTicketGetsNextKey(t *testing.T) {
	_, srv := newServer(t)
	for _, want := range []string{`"issueKey":"NW-1"`, `"issueKey":"NW-2"`} {
		status, body := do(t, "POST", srv.URL+"/rest/servicedeskapi/request", createBody, true, "application/json")
		if status != 201 || !strings.Contains(body, want) {
			t.Fatalf("got %d %s, want 201 with %s", status, body, want)
		}
	}
}

func TestCreateResponseShape(t *testing.T) {
	_, srv := newServer(t)
	status, body := do(t, "POST", srv.URL+"/rest/servicedeskapi/request", createBody, true, "application/json")
	if status != 201 {
		t.Fatalf("status %d: %s", status, body)
	}
	var got struct {
		IssueID       string `json:"issueId"`
		IssueKey      string `json:"issueKey"`
		RequestTypeID string `json:"requestTypeId"`
		ServiceDeskID string `json:"serviceDeskId"`
		CurrentStatus struct {
			Status string `json:"status"`
		} `json:"currentStatus"`
		Links struct {
			Web string `json:"web"`
		} `json:"_links"`
	}
	if err := json.Unmarshal([]byte(body), &got); err != nil {
		t.Fatal(err)
	}
	if got.IssueID != "10001" || got.IssueKey != "NW-1" || got.RequestTypeID != "12" || got.ServiceDeskID != "1" ||
		got.CurrentStatus.Status != "Waiting for support" || got.Links.Web != "/servicedesk/customer/portal/1/NW-1" {
		t.Fatalf("unexpected response %+v", got)
	}
}

func TestCreateValidation(t *testing.T) {
	_, srv := newServer(t)
	for name, body := range map[string]string{
		"no serviceDeskId": `{"requestTypeId":"12","requestFieldValues":{"summary":"S"}}`,
		"no requestTypeId": `{"serviceDeskId":"1","requestFieldValues":{"summary":"S"}}`,
		"no summary":       `{"serviceDeskId":"1","requestTypeId":"12","requestFieldValues":{"description":"D"}}`,
		"not json":         `nope`,
	} {
		t.Run(name, func(t *testing.T) {
			status, resp := do(t, "POST", srv.URL+"/rest/servicedeskapi/request", body, true, "application/json")
			if status != 400 || !strings.Contains(resp, "errorMessage") {
				t.Fatalf("got %d %s, want 400 with errorMessage", status, resp)
			}
		})
	}
}

func TestFakeRejectsBadAuth(t *testing.T) {
	_, srv := newServer(t)
	status, body := do(t, "POST", srv.URL+"/rest/servicedeskapi/request", createBody, false, "application/json")
	if status != 401 || !strings.Contains(body, "Client must be authenticated to access this resource.") {
		t.Fatalf("got %d %s", status, body)
	}
	req, _ := http.NewRequest("POST", srv.URL+"/rest/servicedeskapi/request", strings.NewReader(createBody))
	req.SetBasicAuth(email, "wrong")
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 401 {
		t.Fatalf("wrong token got %d, want 401", resp.StatusCode)
	}
}

func TestFakeRejectsNonJSONContentType(t *testing.T) {
	_, srv := newServer(t)
	status, _ := do(t, "POST", srv.URL+"/rest/servicedeskapi/request", createBody, true, "text/plain")
	if status != 415 {
		t.Fatalf("status %d, want 415", status)
	}
}

func TestFakeCommentWithoutPublic400(t *testing.T) {
	_, srv := newServer(t)
	do(t, "POST", srv.URL+"/rest/servicedeskapi/request", createBody, true, "application/json")
	status, body := do(t, "POST", srv.URL+"/rest/servicedeskapi/request/NW-1/comment", `{"body":"x"}`, true, "application/json")
	if status != 400 || !strings.Contains(body, "errorMessage") {
		t.Fatalf("got %d %s", status, body)
	}
	status, _ = do(t, "POST", srv.URL+"/rest/servicedeskapi/request/NW-1/comment", `{"body":"x","public":false}`, true, "application/json")
	if status != 201 {
		t.Fatalf("public:false got %d, want 201", status)
	}
}

func TestFakeUnknownKey404(t *testing.T) {
	_, srv := newServer(t)
	for _, tc := range []struct{ method, path, body string }{
		{"POST", "/rest/servicedeskapi/request/NW-9/comment", `{"body":"x","public":true}`},
		{"GET", "/rest/servicedeskapi/request/NW-9/transition", ""},
		{"POST", "/rest/servicedeskapi/request/NW-9/transition", `{"id":"11"}`},
	} {
		status, _ := do(t, tc.method, srv.URL+tc.path, tc.body, true, "application/json")
		if status != 404 {
			t.Errorf("%s %s got %d, want 404", tc.method, tc.path, status)
		}
	}
}

func TestFakeTransitionList(t *testing.T) {
	_, srv := newServer(t)
	do(t, "POST", srv.URL+"/rest/servicedeskapi/request", createBody, true, "application/json")
	status, body := do(t, "GET", srv.URL+"/rest/servicedeskapi/request/NW-1/transition?limit=50", "", true, "")
	if status != 200 {
		t.Fatalf("status %d", status)
	}
	var got struct {
		Size       int  `json:"size"`
		Limit      int  `json:"limit"`
		IsLastPage bool `json:"isLastPage"`
		Values     []struct{ ID, Name string }
	}
	if err := json.Unmarshal([]byte(body), &got); err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, v := range got.Values {
		names = append(names, v.ID+"="+v.Name)
	}
	if got.Size != 4 || got.Limit != 50 || !got.IsLastPage ||
		strings.Join(names, ",") != "11=Start progress,21=Resolve,31=Decline,41=Cancel" {
		t.Fatalf("unexpected list %+v %v", got, names)
	}
}

func TestFakeTransitionUnknownID400(t *testing.T) {
	_, srv := newServer(t)
	do(t, "POST", srv.URL+"/rest/servicedeskapi/request", createBody, true, "application/json")
	status, body := do(t, "POST", srv.URL+"/rest/servicedeskapi/request/NW-1/transition", `{"id":"99"}`, true, "application/json")
	if status != 400 || !strings.Contains(body, "errorMessage") {
		t.Fatalf("got %d %s", status, body)
	}
	status, body = do(t, "POST", srv.URL+"/rest/servicedeskapi/request/NW-1/transition", `{"id":"21"}`, true, "application/json")
	if status != 204 || body != "" {
		t.Fatalf("got %d %q, want 204 and no body", status, body)
	}
}

func TestFakeFailNext(t *testing.T) {
	f, srv := newServer(t)
	f.FailNext("/rest/servicedeskapi/request", 500, 1)
	status, _ := do(t, "POST", srv.URL+"/rest/servicedeskapi/request", createBody, true, "application/json")
	if status != 500 {
		t.Fatalf("first create got %d, want 500", status)
	}
	status, _ = do(t, "POST", srv.URL+"/rest/servicedeskapi/request", createBody, true, "application/json")
	if status != 201 {
		t.Fatalf("second create got %d, want 201", status)
	}
}

func TestFakeHooksOverHTTP(t *testing.T) {
	f, srv := newServer(t)
	// Hook routes need no auth.
	status, _ := do(t, "POST", srv.URL+"/__fake/fail", `{"pathPrefix":"/rest/servicedeskapi/request","status":503,"times":1}`, false, "application/json")
	if status != 204 {
		t.Fatalf("fail hook got %d, want 204", status)
	}
	status, _ = do(t, "POST", srv.URL+"/rest/servicedeskapi/request", createBody, true, "application/json")
	if status != 503 {
		t.Fatalf("create got %d, want 503", status)
	}

	status, body := do(t, "GET", srv.URL+"/__fake/calls", "", false, "")
	if status != 200 {
		t.Fatalf("calls hook got %d", status)
	}
	var calls []Call
	if err := json.Unmarshal([]byte(body), &calls); err != nil {
		t.Fatal(err)
	}
	if len(calls) != 1 || calls[0].Method != "POST" || calls[0].Path != "/rest/servicedeskapi/request" {
		t.Fatalf("calls %+v (hook calls must not be recorded)", calls)
	}
	if strings.Contains(body, token) || strings.Contains(strings.ToLower(body), "authorization") {
		t.Fatalf("calls leak credentials: %s", body)
	}

	status, _ = do(t, "POST", srv.URL+"/__fake/reset", "", false, "")
	if status != 204 {
		t.Fatalf("reset hook got %d, want 204", status)
	}
	if len(f.Calls()) != 0 {
		t.Fatalf("calls after reset: %+v", f.Calls())
	}
	status, body = do(t, "POST", srv.URL+"/rest/servicedeskapi/request", createBody, true, "application/json")
	if status != 201 || !strings.Contains(body, "NW-1") {
		t.Fatalf("after reset got %d %s, want 201 NW-1", status, body)
	}
}

func TestCallsEmptyIsJSONArray(t *testing.T) {
	_, srv := newServer(t)
	_, body := do(t, "GET", srv.URL+"/__fake/calls", "", false, "")
	if strings.TrimSpace(body) != "[]" {
		t.Fatalf("empty calls = %q, want []", body)
	}
}

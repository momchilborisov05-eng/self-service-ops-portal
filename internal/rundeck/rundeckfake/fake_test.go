package rundeckfake_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/momchilborisov05-eng/self-service-ops-portal/internal/httpx"
	"github.com/momchilborisov05-eng/self-service-ops-portal/internal/rundeck"
	"github.com/momchilborisov05-eng/self-service-ops-portal/internal/rundeck/rundeckfake"
)

var fastRetry = httpx.Retry{Attempts: 3, BaseDelay: time.Millisecond, MaxDelay: 2 * time.Millisecond}

func setup(t *testing.T) (*rundeckfake.Fake, *httptest.Server, *rundeck.Client) {
	t.Helper()
	f := rundeckfake.New("secret", 60)
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	c, err := rundeck.New(rundeck.Config{BaseURL: srv.URL, Token: "secret", Retry: fastRetry})
	if err != nil {
		t.Fatal(err)
	}
	return f, srv, c
}

func TestClientAgainstFake(t *testing.T) {
	f, _, c := setup(t)
	ctx := context.Background()

	id, err := c.RunJob(ctx, "deploy", map[string]string{"service": "x"})
	if err != nil {
		t.Fatal(err)
	}
	if id != "1" {
		t.Errorf("first execution id = %q, want 1", id)
	}
	if st, err := c.ExecutionStatus(ctx, id); err != nil || st != "running" {
		t.Fatalf("first poll = %q, %v; want running", st, err)
	}
	if st, err := c.ExecutionStatus(ctx, id); err != nil || st != "succeeded" {
		t.Fatalf("second poll = %q, %v; want succeeded", st, err)
	}

	f.SetOutcome("restart", "aborted")
	id2, err := c.RunJob(ctx, "restart", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.ExecutionStatus(ctx, id2); err != nil {
		t.Fatal(err)
	}
	if st, err := c.ExecutionStatus(ctx, id2); err != nil || st != "aborted" {
		t.Fatalf("outcome = %q, %v; want aborted", st, err)
	}

	var apiErr *rundeck.APIError
	if _, err := c.ExecutionStatus(ctx, "999"); !errors.As(err, &apiErr) || apiErr.StatusCode != 404 {
		t.Errorf("unknown execution err = %v, want 404", err)
	}
}

func TestSetPollsUntilDone(t *testing.T) {
	f, _, c := setup(t)
	f.SetPollsUntilDone(3)
	ctx := context.Background()
	id, _ := c.RunJob(ctx, "deploy", nil)
	var got []string
	for range 4 {
		st, err := c.ExecutionStatus(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		got = append(got, st)
	}
	if strings.Join(got, ",") != "running,running,running,succeeded" {
		t.Errorf("statuses = %v", got)
	}
}

func TestFakeBadToken403(t *testing.T) {
	_, srv, _ := setup(t)
	bad, err := rundeck.New(rundeck.Config{BaseURL: srv.URL, Token: "wrong", Retry: fastRetry})
	if err != nil {
		t.Fatal(err)
	}
	_, err = bad.RunJob(context.Background(), "deploy", nil)
	var apiErr *rundeck.APIError
	if !errors.As(err, &apiErr) || apiErr.StatusCode != 403 || apiErr.ErrorCode != "api.error.item.unauthorized" {
		t.Fatalf("err = %v, want 403 api.error.item.unauthorized", err)
	}
}

func TestFakeWrongVersion400(t *testing.T) {
	f := rundeckfake.New("secret", 60)
	srv := httptest.NewServer(f)
	defer srv.Close()
	c, _ := rundeck.New(rundeck.Config{BaseURL: srv.URL, Token: "secret", APIVersion: 57, Retry: fastRetry})

	_, err := c.RunJob(context.Background(), "deploy", nil)
	var apiErr *rundeck.APIError
	if !errors.As(err, &apiErr) || apiErr.StatusCode != 400 || apiErr.ErrorCode != "api.error.api-version.unsupported" {
		t.Fatalf("err = %v, want 400 api.error.api-version.unsupported", err)
	}
}

func TestFakeRecordsCallsWithoutToken(t *testing.T) {
	f, _, c := setup(t)
	_, _ = c.RunJob(context.Background(), "deploy", map[string]string{"a": "b"})
	calls := f.Calls()
	if len(calls) != 1 || calls[0].Method != "POST" || calls[0].Path != "/api/60/job/deploy/run" ||
		calls[0].Body != `{"options":{"a":"b"}}` {
		t.Fatalf("calls = %+v", calls)
	}
	raw, _ := json.Marshal(calls)
	if strings.Contains(string(raw), "secret") {
		t.Error("recorded calls contain the token")
	}
}

func TestFakeFailNext(t *testing.T) {
	f, _, c := setup(t)
	f.FailNext("/api/60/execution", 500, 1)
	id, _ := c.RunJob(context.Background(), "deploy", nil)
	// idempotent status read retries past the injected 500
	if st, err := c.ExecutionStatus(context.Background(), id); err != nil || st != "running" {
		t.Fatalf("status = %q, %v", st, err)
	}
	if n := len(f.Calls()); n != 3 {
		t.Errorf("calls = %d, want 3 (run, failed status, status)", n)
	}
}

func hook(t *testing.T, srv *httptest.Server, method, path, body string) (int, string) {
	t.Helper()
	req, _ := http.NewRequest(method, srv.URL+path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

func TestHTTPHooks(t *testing.T) {
	_, srv, c := setup(t)

	// calls: empty array first
	if code, body := hook(t, srv, "GET", "/__fake/calls", ""); code != 200 || strings.TrimSpace(body) != "[]" {
		t.Fatalf("empty calls = %d %q", code, body)
	}

	// outcome hook
	if code, _ := hook(t, srv, "POST", "/__fake/outcome", `{"jobId":"restart","status":"failed"}`); code != 204 {
		t.Fatalf("outcome code = %d", code)
	}
	id, _ := c.RunJob(context.Background(), "restart", nil)
	_, _ = c.ExecutionStatus(context.Background(), id)
	if st, _ := c.ExecutionStatus(context.Background(), id); st != "failed" {
		t.Errorf("status after outcome hook = %q", st)
	}

	// calls recorded, fail hook, reset
	var calls []rundeckfake.Call
	_, body := hook(t, srv, "GET", "/__fake/calls", "")
	if err := json.Unmarshal([]byte(body), &calls); err != nil || len(calls) != 3 {
		t.Fatalf("calls = %v err=%v", calls, err)
	}
	if code, _ := hook(t, srv, "POST", "/__fake/fail", `{"pathPrefix":"/api/60/job","status":503,"times":1}`); code != 204 {
		t.Fatalf("fail code = %d", code)
	}
	if code, _ := hook(t, srv, "POST", "/__fake/fail", `{"pathPrefix":"/api","status":500,"times":0}`); code != 400 {
		t.Errorf("fail with times 0 code = %d, want 400", code)
	}
	if code, _ := hook(t, srv, "POST", "/__fake/outcome", `{"jobId":"","status":"failed"}`); code != 400 {
		t.Errorf("outcome without jobId code = %d, want 400", code)
	}
	if code, _ := hook(t, srv, "POST", "/__fake/reset", ""); code != 204 {
		t.Fatalf("reset code = %d", code)
	}
	if _, body := hook(t, srv, "GET", "/__fake/calls", ""); strings.TrimSpace(body) != "[]" {
		t.Errorf("calls after reset = %q", body)
	}
}

package rundeck_test

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/momchilborisov05-eng/self-service-ops-portal/internal/httpx"
	"github.com/momchilborisov05-eng/self-service-ops-portal/internal/rundeck"
)

var fastRetry = httpx.Retry{Attempts: 3, BaseDelay: time.Millisecond, MaxDelay: 2 * time.Millisecond}

func newClient(t *testing.T, url string, version int) *rundeck.Client {
	t.Helper()
	c, err := rundeck.New(rundeck.Config{BaseURL: url, Token: "tok", APIVersion: version, Retry: fastRetry})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestRunJobSendsDocumentedRequest(t *testing.T) {
	var gotMethod, gotPath, gotToken, gotAccept, gotCT, gotBody string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotMethod, gotPath = r.Method, r.URL.Path
		gotToken = r.Header.Get("X-Rundeck-Auth-Token")
		gotAccept = r.Header.Get("Accept")
		gotCT = r.Header.Get("Content-Type")
		b, _ := io.ReadAll(r.Body)
		gotBody = string(b)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":123,"status":"running"}`))
	}))
	defer srv.Close()

	id, err := newClient(t, srv.URL, 0).RunJob(context.Background(), "job-1", map[string]string{
		"service": "checkout-api", "environment": "production", "request_id": "r1",
	})
	if err != nil {
		t.Fatal(err)
	}
	if id != "123" {
		t.Errorf("id = %q, want 123", id)
	}
	if gotMethod != http.MethodPost || gotPath != "/api/60/job/job-1/run" {
		t.Errorf("request = %s %s", gotMethod, gotPath)
	}
	if gotToken != "tok" || gotAccept != "application/json" || gotCT != "application/json" {
		t.Errorf("headers token=%q accept=%q content-type=%q", gotToken, gotAccept, gotCT)
	}
	want := `{"options":{"environment":"production","request_id":"r1","service":"checkout-api"}}`
	if gotBody != want {
		t.Errorf("body = %s, want %s", gotBody, want)
	}
}

func TestRunJobNoRetryOn500(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()

	_, err := newClient(t, srv.URL, 0).RunJob(context.Background(), "job-1", nil)
	var apiErr *rundeck.APIError
	if !errors.As(err, &apiErr) || apiErr.StatusCode != 500 {
		t.Fatalf("err = %v, want APIError 500", err)
	}
	if n := hits.Load(); n != 1 {
		t.Errorf("hits = %d, want 1", n)
	}
}

func TestRunJobRetriesOn503(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if hits.Add(1) == 1 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		_, _ = w.Write([]byte(`{"id":7}`))
	}))
	defer srv.Close()

	id, err := newClient(t, srv.URL, 0).RunJob(context.Background(), "job-1", nil)
	if err != nil || id != "7" {
		t.Fatalf("id=%q err=%v", id, err)
	}
	if n := hits.Load(); n != 2 {
		t.Errorf("hits = %d, want 2", n)
	}
}

func TestExecutionStatusRetriesOn500(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if hits.Add(1) == 1 {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		_, _ = w.Write([]byte(`{"id":5,"status":"succeeded"}`))
	}))
	defer srv.Close()

	st, err := newClient(t, srv.URL, 0).ExecutionStatus(context.Background(), "5")
	if err != nil || st != "succeeded" {
		t.Fatalf("status=%q err=%v", st, err)
	}
	if n := hits.Load(); n != 2 {
		t.Errorf("hits = %d, want 2", n)
	}
}

func TestExecutionStatusReturnsRawStatus(t *testing.T) {
	for _, status := range []string{"running", "succeeded", "failed", "aborted", "timedout", "scheduled"} {
		t.Run(status, func(t *testing.T) {
			var gotMethod, gotPath, gotToken string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				gotMethod, gotPath = r.Method, r.URL.Path
				gotToken = r.Header.Get("X-Rundeck-Auth-Token")
				_, _ = w.Write([]byte(`{"id":42,"status":"` + status + `"}`))
			}))
			defer srv.Close()

			got, err := newClient(t, srv.URL, 0).ExecutionStatus(context.Background(), "42")
			if err != nil || got != status {
				t.Fatalf("got %q err=%v", got, err)
			}
			if gotMethod != http.MethodGet || gotPath != "/api/60/execution/42" || gotToken != "tok" {
				t.Errorf("request = %s %s token=%q", gotMethod, gotPath, gotToken)
			}
		})
	}
}

func TestExecutionStatusMissingStatusIsError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"id":42}`))
	}))
	defer srv.Close()

	if _, err := newClient(t, srv.URL, 0).ExecutionStatus(context.Background(), "42"); err == nil {
		t.Fatal("expected an error for a response without status")
	}
}

func TestErrorShapeParsed(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"error":true,"errorCode":"api.error.item.doesnotexist","message":"no such job","apiversion":60}`))
	}))
	defer srv.Close()

	_, err := newClient(t, srv.URL, 0).RunJob(context.Background(), "nope", nil)
	var apiErr *rundeck.APIError
	if !errors.As(err, &apiErr) {
		t.Fatalf("err = %v, want *APIError", err)
	}
	want := rundeck.APIError{StatusCode: 404, ErrorCode: "api.error.item.doesnotexist", Message: "no such job"}
	if *apiErr != want {
		t.Errorf("APIError = %+v, want %+v", *apiErr, want)
	}
}

func TestAPIVersionDefaultAndCustom(t *testing.T) {
	for _, tc := range []struct {
		version int
		prefix  string
	}{{0, "/api/60/"}, {57, "/api/57/"}} {
		var gotPath string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			gotPath = r.URL.Path
			_, _ = w.Write([]byte(`{"id":1,"status":"running"}`))
		}))
		if _, err := newClient(t, srv.URL, tc.version).ExecutionStatus(context.Background(), "1"); err != nil {
			t.Fatal(err)
		}
		srv.Close()
		if gotPath != tc.prefix+"execution/1" {
			t.Errorf("version %d: path = %q", tc.version, gotPath)
		}
	}
}

func TestJobIDPathEscaped(t *testing.T) {
	var gotEscaped string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotEscaped = r.URL.EscapedPath()
		_, _ = w.Write([]byte(`{"id":1}`))
	}))
	defer srv.Close()

	if _, err := newClient(t, srv.URL, 0).RunJob(context.Background(), "a/b", nil); err != nil {
		t.Fatal(err)
	}
	if gotEscaped != "/api/60/job/a%2Fb/run" {
		t.Errorf("escaped path = %q", gotEscaped)
	}
}

func TestNewRequiresBaseURLAndToken(t *testing.T) {
	if _, err := rundeck.New(rundeck.Config{Token: "t"}); err == nil {
		t.Error("expected error without BaseURL")
	}
	if _, err := rundeck.New(rundeck.Config{BaseURL: "http://x"}); err == nil {
		t.Error("expected error without Token")
	}
}

func TestErrorDoesNotContainToken(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
	}))
	defer srv.Close()

	_, err := newClient(t, srv.URL, 0).RunJob(context.Background(), "j", nil)
	if err == nil || strings.Contains(err.Error(), "tok") || strings.Contains(err.Error(), "X-Rundeck-Auth-Token") {
		t.Fatalf("unexpected error text: %v", err)
	}
}

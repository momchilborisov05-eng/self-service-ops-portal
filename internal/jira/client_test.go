package jira

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/momchilborisov05-eng/self-service-ops-portal/internal/httpx"
)

const (
	testEmail = "bot@northwind.example"
	testToken = "tok"
)

func newTestClient(t *testing.T, url string) *Client {
	t.Helper()
	c, err := New(Config{
		BaseURL:       url + "/",
		Email:         testEmail,
		APIToken:      testToken,
		ServiceDeskID: "1",
		Retry:         httpx.Retry{Attempts: 3, BaseDelay: time.Millisecond, MaxDelay: 5 * time.Millisecond},
	})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func readBody(t *testing.T, r *http.Request) string {
	t.Helper()
	b, err := io.ReadAll(r.Body)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestCreateTicketSendsDocumentedRequest(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if r.Method != http.MethodPost || r.URL.Path != "/rest/servicedeskapi/request" {
			t.Errorf("got %s %s", r.Method, r.URL.Path)
		}
		wantAuth := "Basic " + base64.StdEncoding.EncodeToString([]byte(testEmail+":"+testToken))
		if got := r.Header.Get("Authorization"); got != wantAuth {
			t.Errorf("Authorization %q, want %q", got, wantAuth)
		}
		if got := r.Header.Get("Content-Type"); got != "application/json" {
			t.Errorf("Content-Type %q", got)
		}
		if got := r.Header.Get("Accept"); got != "application/json" {
			t.Errorf("Accept %q", got)
		}
		want := `{"serviceDeskId":"1","requestTypeId":"12","requestFieldValues":{"summary":"S","description":"D"}}`
		if got := readBody(t, r); got != want {
			t.Errorf("body %s, want %s", got, want)
		}
		w.WriteHeader(201)
		_, _ = w.Write([]byte(`{"issueId":"10001","issueKey":"NW-1"}`))
	}))
	defer srv.Close()

	key, err := newTestClient(t, srv.URL).CreateTicket(context.Background(), "12", "S", "D")
	if err != nil {
		t.Fatal(err)
	}
	if key != "NW-1" || hits.Load() != 1 {
		t.Fatalf("key %q hits %d", key, hits.Load())
	}
}

func TestCreateTicketMapsErrorMessage(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(400)
		_, _ = w.Write([]byte(`{"errorMessage":"Field 'summary' is required"}`))
	}))
	defer srv.Close()

	_, err := newTestClient(t, srv.URL).CreateTicket(context.Background(), "12", "", "D")
	var apiErr *APIError
	if !errors.As(err, &apiErr) {
		t.Fatalf("err %v, want *APIError", err)
	}
	if apiErr.StatusCode != 400 || !strings.Contains(apiErr.Message, "summary") {
		t.Fatalf("got %+v", apiErr)
	}
}

func TestCreateTicketNoRetryOn500(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(500)
		_, _ = w.Write([]byte(`{"errorMessage":"boom"}`))
	}))
	defer srv.Close()

	_, err := newTestClient(t, srv.URL).CreateTicket(context.Background(), "12", "S", "D")
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.StatusCode != 500 {
		t.Fatalf("err %v, want *APIError 500", err)
	}
	if hits.Load() != 1 {
		t.Fatalf("hits %d, want 1", hits.Load())
	}
}

func TestCreateTicketRetriesOn429(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body := readBody(t, r)
		if !strings.Contains(body, `"requestTypeId":"12"`) {
			t.Errorf("retry lost the request body: %q", body)
		}
		if hits.Add(1) == 1 {
			w.WriteHeader(429)
			return
		}
		w.WriteHeader(201)
		_, _ = w.Write([]byte(`{"issueKey":"NW-1"}`))
	}))
	defer srv.Close()

	key, err := newTestClient(t, srv.URL).CreateTicket(context.Background(), "12", "S", "D")
	if err != nil {
		t.Fatal(err)
	}
	if key != "NW-1" || hits.Load() != 2 {
		t.Fatalf("key %q hits %d, want NW-1 and 2", key, hits.Load())
	}
}

func TestCommentSendsPublicTrue(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/rest/servicedeskapi/request/NW-1/comment" {
			t.Errorf("got %s %s", r.Method, r.URL.Path)
		}
		if got := readBody(t, r); got != `{"body":"x","public":true}` {
			t.Errorf("body %s", got)
		}
		w.WriteHeader(201)
		_, _ = w.Write([]byte(`{"id":"1"}`))
	}))
	defer srv.Close()

	if err := newTestClient(t, srv.URL).Comment(context.Background(), "NW-1", "x"); err != nil {
		t.Fatal(err)
	}
}

const transitionsJSON = `{"size":2,"start":0,"limit":50,"isLastPage":true,"values":[{"id":"11","name":"Start progress"},{"id":"21","name":"Resolve"}]}`

func TestTransitionFindsNameCaseInsensitive(t *testing.T) {
	var posts atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/rest/servicedeskapi/request/NW-1/transition" {
			t.Errorf("path %s", r.URL.Path)
		}
		switch r.Method {
		case http.MethodGet:
			if r.URL.Query().Get("limit") != "50" {
				t.Errorf("query %q, want limit=50", r.URL.RawQuery)
			}
			_, _ = w.Write([]byte(transitionsJSON))
		case http.MethodPost:
			posts.Add(1)
			if got := readBody(t, r); got != `{"id":"21"}` {
				t.Errorf("body %s", got)
			}
			w.WriteHeader(204)
		}
	}))
	defer srv.Close()

	if err := newTestClient(t, srv.URL).Transition(context.Background(), "NW-1", "resolve"); err != nil {
		t.Fatal(err)
	}
	if posts.Load() != 1 {
		t.Fatalf("posts %d, want 1", posts.Load())
	}
}

func TestTransitionUnknownName(t *testing.T) {
	var posts atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			posts.Add(1)
			w.WriteHeader(204)
			return
		}
		_, _ = w.Write([]byte(transitionsJSON))
	}))
	defer srv.Close()

	err := newTestClient(t, srv.URL).Transition(context.Background(), "NW-1", "Teleport")
	if !errors.Is(err, ErrTransitionNotFound) {
		t.Fatalf("err %v, want ErrTransitionNotFound", err)
	}
	if !strings.Contains(err.Error(), "Start progress") || !strings.Contains(err.Error(), "Resolve") {
		t.Fatalf("error should list the available names: %v", err)
	}
	if posts.Load() != 0 {
		t.Fatalf("posts %d, want 0", posts.Load())
	}
}

func TestTransitionRetriesTheGetOn500ButNotThePost(t *testing.T) {
	var gets, posts atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			if gets.Add(1) == 1 {
				w.WriteHeader(500)
				return
			}
			_, _ = w.Write([]byte(transitionsJSON))
			return
		}
		posts.Add(1)
		w.WriteHeader(500)
		_, _ = w.Write([]byte(`{"errorMessage":"boom"}`))
	}))
	defer srv.Close()

	err := newTestClient(t, srv.URL).Transition(context.Background(), "NW-1", "Resolve")
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.StatusCode != 500 {
		t.Fatalf("err %v, want *APIError 500", err)
	}
	if gets.Load() != 2 || posts.Load() != 1 {
		t.Fatalf("gets %d posts %d, want 2 and 1", gets.Load(), posts.Load())
	}
}

func TestUnauthorized401(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(401)
		_, _ = w.Write([]byte(`{"errorMessage":"Client must be authenticated to access this resource."}`))
	}))
	defer srv.Close()

	err := newTestClient(t, srv.URL).Comment(context.Background(), "NW-1", "x")
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.StatusCode != 401 {
		t.Fatalf("err %v, want *APIError 401", err)
	}
	if strings.Contains(err.Error(), testToken+"\"") || strings.Contains(err.Error(), "Basic") {
		t.Fatalf("error leaks credentials: %v", err)
	}
}

func TestAPIErrorPermanent(t *testing.T) {
	cases := map[int]bool{400: true, 404: true, 401: false, 403: false, 409: false, 429: false, 500: false, 503: false}
	for code, want := range cases {
		err := fmt.Errorf("wrapped: %w", &APIError{StatusCode: code})
		var p interface{ Permanent() bool }
		if !errors.As(err, &p) {
			t.Fatalf("%d: errors.As found no Permanent method", code)
		}
		if got := p.Permanent(); got != want {
			t.Errorf("status %d: Permanent() = %v, want %v", code, got, want)
		}
	}
}

func TestTransitionNotFoundIsPermanent(t *testing.T) {
	if ErrTransitionNotFound.Error() != "jira: transition not found" {
		t.Fatalf("message = %q", ErrTransitionNotFound.Error())
	}
	err := fmt.Errorf("%w: %q for %s", ErrTransitionNotFound, "Teleport", "NW-1")
	if !errors.Is(err, ErrTransitionNotFound) {
		t.Fatalf("errors.Is lost ErrTransitionNotFound: %v", err)
	}
	var p interface{ Permanent() bool }
	if !errors.As(err, &p) || !p.Permanent() {
		t.Fatalf("ErrTransitionNotFound is not permanent: %v", err)
	}
}

func TestNewRejectsMissingConfig(t *testing.T) {
	full := Config{BaseURL: "https://x.example", Email: "e", APIToken: "t", ServiceDeskID: "1"}
	cases := map[string]func(*Config){
		"BaseURL":       func(c *Config) { c.BaseURL = "" },
		"Email":         func(c *Config) { c.Email = "" },
		"APIToken":      func(c *Config) { c.APIToken = "" },
		"ServiceDeskID": func(c *Config) { c.ServiceDeskID = "" },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			cfg := full
			mutate(&cfg)
			if _, err := New(cfg); err == nil {
				t.Fatalf("New accepted a config without %s", name)
			}
		})
	}
	if _, err := New(full); err != nil {
		t.Fatalf("full config rejected: %v", err)
	}
}

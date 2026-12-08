package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/momchilborisov05-eng/self-service-ops-portal/internal/auth"
	"github.com/momchilborisov05-eng/self-service-ops-portal/internal/catalog"
	"github.com/momchilborisov05-eng/self-service-ops-portal/internal/devidp"
	"github.com/momchilborisov05-eng/self-service-ops-portal/internal/httpx"
	"github.com/momchilborisov05-eng/self-service-ops-portal/internal/jira"
	"github.com/momchilborisov05-eng/self-service-ops-portal/internal/jira/jirafake"
	"github.com/momchilborisov05-eng/self-service-ops-portal/internal/requests"
	"github.com/momchilborisov05-eng/self-service-ops-portal/internal/rundeck"
	"github.com/momchilborisov05-eng/self-service-ops-portal/internal/rundeck/rundeckfake"
	"github.com/momchilborisov05-eng/self-service-ops-portal/internal/store/memstore"
	"github.com/momchilborisov05-eng/self-service-ops-portal/internal/suggest"
	"github.com/momchilborisov05-eng/self-service-ops-portal/internal/testclock"
)

const (
	testAudience  = "ops-portal"
	jiraEmail     = "portal@northwind.example"
	jiraToken     = "jira-test-token"
	rundeckToken  = "rundeck-test-token"
	catalogFile   = "../../catalog/catalog.json"
	openAPIFile   = "../../api/openapi.yaml"
	logMsgRequest = "http request"
)

// testAPI is a running API with real clients talking to the fakes.
type testAPI struct {
	URL               string
	Alice, Bob, Carol string // bearer tokens, valid for 1 hour
	IDP               *devidp.IDP
	Clock             *testclock.Clock
	Jira              *jirafake.Fake
	Rundeck           *rundeckfake.Fake
	Store             *flakyStore
	Logs              *syncBuffer
}

// flakyStore is the memstore with an AppendEvent that can be made to fail, so
// a test can reach Submit's "created but failed" path.
type flakyStore struct {
	*memstore.Store
	failAppend atomic.Bool
}

var errInjected = errors.New("injected store failure")

func (s *flakyStore) AppendEvent(ctx context.Context, e requests.Event) (requests.Event, error) {
	if s.failAppend.Load() {
		return requests.Event{}, errInjected
	}
	return s.Store.AppendEvent(ctx, e)
}

// syncBuffer is a bytes.Buffer safe for concurrent writes and reads.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// lines decodes every JSON log line written so far.
func (b *syncBuffer) lines(t *testing.T) []map[string]any {
	t.Helper()
	var out []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(b.String()), "\n") {
		if line == "" {
			continue
		}
		var m map[string]any
		if err := json.Unmarshal([]byte(line), &m); err != nil {
			t.Fatalf("log line is not JSON: %q", line)
		}
		out = append(out, m)
	}
	return out
}

// newTestAPI starts the issuer, both fakes and the API. tweak may change the
// options before New is called (to swap the Suggester, Ready or Verifier).
func newTestAPI(t *testing.T, tweak ...func(*Options)) *testAPI {
	t.Helper()

	idpSrv := httptest.NewUnstartedServer(nil)
	idp, err := devidp.New("http://"+idpSrv.Listener.Addr().String(), testAudience, devidp.DemoUsers())
	if err != nil {
		t.Fatalf("devidp.New: %v", err)
	}
	idpSrv.Config.Handler = idp
	idpSrv.Start()
	t.Cleanup(idpSrv.Close)

	jf := jirafake.New(jiraEmail, jiraToken)
	jiraSrv := httptest.NewServer(jf)
	t.Cleanup(jiraSrv.Close)

	rf := rundeckfake.New(rundeckToken, rundeck.DefaultAPIVersion)
	rundeckSrv := httptest.NewServer(rf)
	t.Cleanup(rundeckSrv.Close)

	cat, err := catalog.Load(catalogFile)
	if err != nil {
		t.Fatalf("catalog.Load: %v", err)
	}
	jc, err := jira.New(jira.Config{
		BaseURL: jiraSrv.URL, Email: jiraEmail, APIToken: jiraToken, ServiceDeskID: "1",
		Retry: httpx.Retry{Attempts: 1},
	})
	if err != nil {
		t.Fatalf("jira.New: %v", err)
	}
	rc, err := rundeck.New(rundeck.Config{BaseURL: rundeckSrv.URL, Token: rundeckToken, Retry: httpx.Retry{Attempts: 1}})
	if err != nil {
		t.Fatalf("rundeck.New: %v", err)
	}

	clock := testclock.New(time.Date(2026, 12, 8, 9, 0, 0, 0, time.UTC))
	store := &flakyStore{Store: memstore.New(clock.Now)}
	logs := &syncBuffer{}
	log := slog.New(slog.NewJSONHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug}))

	svc, err := requests.NewService(requests.Deps{
		Store: store, Catalog: cat, Tickets: jc, Runner: rc, Log: log, Now: clock.Now,
	})
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}

	// The verifier uses the real clock, because devidp mints with it.
	verifier, err := auth.NewVerifier(context.Background(), auth.Config{Issuer: idpSrv.URL, Audience: testAudience})
	if err != nil {
		t.Fatalf("NewVerifier: %v", err)
	}

	opts := Options{
		Service:   svc,
		Catalog:   cat,
		Verifier:  verifier,
		Suggester: suggest.NewOffline(cat),
		Log:       log,
	}
	for _, f := range tweak {
		f(&opts)
	}
	apiSrv := httptest.NewServer(New(opts))
	t.Cleanup(apiSrv.Close)

	mint := func(user string) string {
		tok, err := idp.MintToken(user, time.Hour, nil)
		if err != nil {
			t.Fatalf("MintToken %s: %v", user, err)
		}
		return tok
	}
	return &testAPI{
		URL:   apiSrv.URL,
		Alice: mint("alice"), Bob: mint("bob"), Carol: mint("carol"),
		IDP: idp, Clock: clock, Jira: jf, Rundeck: rf, Store: store, Logs: logs,
	}
}

// response is a finished HTTP exchange.
type response struct {
	Status int
	Header http.Header
	Body   []byte
}

// json decodes the body into a generic map, failing the test when it is not
// a JSON object.
func (r response) json(t *testing.T) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(r.Body, &m); err != nil {
		t.Fatalf("body is not a JSON object: %v: %s", err, r.Body)
	}
	return m
}

// errorCode returns error.code of an error body.
func (r response) errorCode(t *testing.T) string {
	t.Helper()
	e, ok := r.json(t)["error"].(map[string]any)
	if !ok {
		t.Fatalf("body has no error object: %s", r.Body)
	}
	code, _ := e["code"].(string)
	return code
}

// errorFields returns error.fields of an error body.
func (r response) errorFields(t *testing.T) map[string]any {
	t.Helper()
	e, ok := r.json(t)["error"].(map[string]any)
	if !ok {
		t.Fatalf("body has no error object: %s", r.Body)
	}
	f, _ := e["fields"].(map[string]any)
	return f
}

// do sends one request. body may be nil (no body), a string or []byte (sent as
// is) or anything else (sent as JSON). token "" sends no Authorization header.
// headers are set after the token, so they can replace Authorization.
func (a *testAPI) do(t *testing.T, method, path, token string, body any, headers map[string]string) response {
	t.Helper()
	var rd io.Reader
	switch b := body.(type) {
	case nil:
	case string:
		rd = strings.NewReader(b)
	case []byte:
		rd = bytes.NewReader(b)
	default:
		data, err := json.Marshal(b)
		if err != nil {
			t.Fatalf("marshal body: %v", err)
		}
		rd = bytes.NewReader(data)
	}
	req, err := http.NewRequest(method, a.URL+path, rd)
	if err != nil {
		t.Fatalf("NewRequest: %v", err)
	}
	if rd != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	return a.send(t, req)
}

// send performs a prepared request.
func (a *testAPI) send(t *testing.T, req *http.Request) response {
	t.Helper()
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", req.Method, req.URL.Path, err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}
	return response{Status: resp.StatusCode, Header: resp.Header, Body: data}
}

// create submits a request and fails the test unless it gets a 201.
func (a *testAPI) create(t *testing.T, token, item string, fields map[string]any) map[string]any {
	t.Helper()
	r := a.do(t, "POST", "/api/requests", token, map[string]any{"catalogItemId": item, "fields": fields}, nil)
	if r.Status != http.StatusCreated {
		t.Fatalf("create %s: status %d: %s", item, r.Status, r.Body)
	}
	return r.json(t)
}

func prodRestart() map[string]any {
	return map[string]any{"service": "checkout-api", "environment": "production", "reason": "Pods keep crashing"}
}

func stagingRestart() map[string]any {
	return map[string]any{"service": "checkout-api", "environment": "staging", "reason": "Pods keep crashing"}
}

func accessRequest(justification string, days any) map[string]any {
	return map[string]any{"application": "grafana", "role": "read", "justification": justification, "duration_days": days}
}

func wantStatus(t *testing.T, r response, status int) {
	t.Helper()
	if r.Status != status {
		t.Fatalf("status = %d, want %d; body %s", r.Status, status, r.Body)
	}
}

func wantError(t *testing.T, r response, status int, code string) {
	t.Helper()
	wantStatus(t, r, status)
	if ct := r.Header.Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Errorf("Content-Type = %q, want application/json", ct)
	}
	if got := r.errorCode(t); got != code {
		t.Fatalf("error.code = %q, want %q; body %s", got, code, r.Body)
	}
}

// waitForLog polls the log until cond holds or a second has passed: the access
// log line is written as the handler returns, which can be just after the
// client has read a response.
func waitForLog(t *testing.T, logs *syncBuffer, cond func([]map[string]any) bool) []map[string]any {
	t.Helper()
	deadline := time.Now().Add(time.Second)
	for {
		lines := logs.lines(t)
		if cond(lines) || time.Now().After(deadline) {
			return lines
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// accessLines are the access log lines for one request id.
func accessLines(lines []map[string]any, requestID string) []map[string]any {
	var out []map[string]any
	for _, l := range lines {
		if l["msg"] == logMsgRequest && l["request_id"] == requestID {
			out = append(out, l)
		}
	}
	return out
}

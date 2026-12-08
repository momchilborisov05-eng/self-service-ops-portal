package suggest

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	anthropic "github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/anthropics/anthropic-sdk-go/v2/option"
)

const (
	testAPIKey  = "sk-test-key-0123456789"
	userText    = "USERTEXT-8f3a please restart checkout-api in prod"
	answerMark  = "ANSWERMARK-77c1"
	okAnswerRaw = `{"catalogItemId":"restart-service","fields":[{"name":"service","value":"checkout-api"},{"name":"environment","value":"prod"}],"confidence":0.92,"explanation":"The user wants a restart."}`
)

// isolateEnv clears every variable the SDK reads, so a developer's own
// credentials or base URL can never reach a test.
func isolateEnv(t *testing.T) {
	t.Helper()
	for _, k := range []string{
		"ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN", "ANTHROPIC_PROFILE", "ANTHROPIC_BASE_URL",
		"ANTHROPIC_CUSTOM_HEADERS", "ANTHROPIC_WEBHOOK_SIGNING_KEY",
	} {
		t.Setenv(k, "")
	}
}

// messageJSON is a Messages API response whose only content is one text block.
func messageJSON(text, stopReason string) string {
	b, _ := json.Marshal(map[string]any{
		"id": "msg_1", "type": "message", "role": "assistant", "model": "claude-opus-5-5",
		"content":     []any{map[string]any{"type": "text", "text": text}},
		"stop_reason": stopReason, "stop_sequence": nil,
		"usage": map[string]any{"input_tokens": 10, "output_tokens": 20},
	})
	return string(b)
}

// capture records every request the fake received.
type capture struct {
	mu   sync.Mutex
	reqs []capturedReq
}

type capturedReq struct {
	Path   string
	Header http.Header
	Body   map[string]any
}

func (c *capture) add(r capturedReq) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.reqs = append(c.reqs, r)
}

func (c *capture) all() []capturedReq {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]capturedReq(nil), c.reqs...)
}

func (c *capture) only(t *testing.T) capturedReq {
	t.Helper()
	all := c.all()
	if len(all) != 1 {
		t.Fatalf("fake received %d requests, want 1", len(all))
	}
	return all[0]
}

// fakeAPI starts a fake Anthropic server that answers every request with
// status and body. extra headers are added to each response.
func fakeAPI(t *testing.T, status int, body string, headers ...string) (*httptest.Server, *capture) {
	t.Helper()
	cap := &capture{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var parsed map[string]any
		_ = json.Unmarshal(raw, &parsed)
		cap.add(capturedReq{Path: r.URL.Path, Header: r.Header.Clone(), Body: parsed})
		w.Header().Set("Content-Type", "application/json")
		for i := 0; i+1 < len(headers); i += 2 {
			w.Header().Set(headers[i], headers[i+1])
		}
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(srv.Close)
	return srv, cap
}

// answerAPI is a fake that answers 200 with the given model answer text.
func answerAPI(t *testing.T, answer string) (*httptest.Server, *capture) {
	t.Helper()
	return fakeAPI(t, 200, messageJSON(answer, "end_turn"))
}

// newTestClaude builds a Claude against the fake, with the offline matcher as
// fallback and no retries.
func newTestClaude(t *testing.T, srv *httptest.Server, extra ...option.RequestOption) *Claude {
	t.Helper()
	isolateEnv(t)
	opts := append([]option.RequestOption{option.WithBaseURL(srv.URL), option.WithMaxRetries(0)}, extra...)
	return NewClaude(loadTestCatalog(t), testAPIKey, nil, opts...).WithLogger(quietLogger())
}

func quietLogger() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

func TestClaudeRequestShape(t *testing.T) {
	srv, cap := answerAPI(t, okAnswerRaw)
	c := newTestClaude(t, srv, option.WithAPIKey("test"))
	c.Suggest(context.Background(), "  "+userText+"\n")
	req := cap.only(t)

	if !strings.HasSuffix(req.Path, "/v1/messages") {
		t.Errorf("path = %q", req.Path)
	}
	if beta := req.Header.Get("anthropic-beta"); !strings.Contains(beta, string(anthropic.AnthropicBetaServerSideFallback2026_07_01)) {
		t.Errorf("anthropic-beta = %q", beta)
	}
	b := req.Body
	if b["model"] != "claude-opus-5-5" {
		t.Errorf("model = %v", b["model"])
	}
	if b["max_tokens"] != float64(1024) {
		t.Errorf("max_tokens = %v", b["max_tokens"])
	}
	wantFallbacks := []any{map[string]any{"model": string(anthropic.ModelClaudeOpus4_8)}}
	if !reflect.DeepEqual(b["fallbacks"], wantFallbacks) {
		t.Errorf("fallbacks = %#v", b["fallbacks"])
	}
	for _, k := range []string{"temperature", "top_p", "top_k", "thinking"} {
		if _, ok := b[k]; ok {
			t.Errorf("request carries %q", k)
		}
	}

	oc, _ := b["output_config"].(map[string]any)
	if oc["effort"] != "low" {
		t.Errorf("effort = %v", oc["effort"])
	}
	format, _ := oc["format"].(map[string]any)
	if format["type"] != "json_schema" {
		t.Errorf("format.type = %v", format["type"])
	}
	schema, _ := format["schema"].(map[string]any)
	props, _ := schema["properties"].(map[string]any)
	idProp, _ := props["catalogItemId"].(map[string]any)
	wantEnum := []any{"access-request", "restart-service", "dev-environment", "rotate-secret", "none"}
	if !reflect.DeepEqual(idProp["enum"], wantEnum) {
		t.Errorf("catalogItemId enum = %#v", idProp["enum"])
	}
	checkSchema(t, "schema", schema)

	system, _ := b["system"].([]any)
	if len(system) != 1 {
		t.Fatalf("system = %#v", b["system"])
	}
	block, _ := system[0].(map[string]any)
	if cc, _ := block["cache_control"].(map[string]any); cc["type"] != "ephemeral" {
		t.Errorf("cache_control = %#v", block["cache_control"])
	}
	pub, err := json.Marshal(loadTestCatalog(t).Public())
	if err != nil {
		t.Fatal(err)
	}
	if text, _ := block["text"].(string); !strings.Contains(text, string(pub)) {
		t.Errorf("system text does not hold the public catalog JSON")
	}

	msgs, _ := b["messages"].([]any)
	if len(msgs) != 1 {
		t.Fatalf("messages = %#v", b["messages"])
	}
	m, _ := msgs[0].(map[string]any)
	if m["role"] != "user" || !strings.Contains(contentText(m["content"]), userText) {
		t.Errorf("user message = %#v", m)
	}
	if got := contentText(m["content"]); got != userText {
		t.Errorf("user text = %q, want the trimmed text %q", got, userText)
	}
}

// contentText reads a message content that is a string or one text block.
func contentText(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	blocks, _ := v.([]any)
	if len(blocks) != 1 {
		return ""
	}
	b, _ := blocks[0].(map[string]any)
	s, _ := b["text"].(string)
	return s
}

var forbiddenKeywords = []string{"minimum", "maximum", "minLength", "maxLength", "minItems", "maxItems"}

// checkSchema walks a JSON schema: every object closes additionalProperties and
// requires all its properties, and no size keyword appears anywhere.
func checkSchema(t *testing.T, path string, node any) {
	t.Helper()
	switch n := node.(type) {
	case map[string]any:
		for _, k := range forbiddenKeywords {
			if _, ok := n[k]; ok {
				t.Errorf("%s: forbidden keyword %q", path, k)
			}
		}
		if n["type"] == "object" {
			if n["additionalProperties"] != false {
				t.Errorf("%s: additionalProperties = %v", path, n["additionalProperties"])
			}
			props, _ := n["properties"].(map[string]any)
			var names, required []string
			for k := range props {
				names = append(names, k)
			}
			req, _ := n["required"].([]any)
			for _, r := range req {
				required = append(required, r.(string))
			}
			sort.Strings(names)
			sort.Strings(required)
			if !reflect.DeepEqual(names, required) {
				t.Errorf("%s: required %v, properties %v", path, required, names)
			}
		}
		for k, v := range n {
			checkSchema(t, path+"."+k, v)
		}
	case []any:
		for i, v := range n {
			checkSchema(t, path+"[]", v)
			_ = i
		}
	}
}

func TestClaudeValidAnswerMapped(t *testing.T) {
	srv, _ := answerAPI(t, okAnswerRaw)
	got := newTestClaude(t, srv).Suggest(context.Background(), userText)
	want := Result{
		CatalogItemID: "restart-service",
		Fields:        map[string]any{"service": "checkout-api", "environment": "production"},
		Confidence:    0.92,
		Explanation:   "The user wants a restart.",
		Source:        SourceClaude,
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %#v\nwant %#v", got, want)
	}
}

func answerJSON(item string, fields [][2]string, confidence float64, explanation string) string {
	fs := make([]any, 0, len(fields))
	for _, f := range fields {
		fs = append(fs, map[string]any{"name": f[0], "value": f[1]})
	}
	b, _ := json.Marshal(map[string]any{
		"catalogItemId": item, "fields": fs, "confidence": confidence, "explanation": explanation,
	})
	return string(b)
}

func TestClaudeIntFieldsParsed(t *testing.T) {
	srv, _ := answerAPI(t, answerJSON("dev-environment", [][2]string{
		{"name", "demo-env"}, {"ttl_hours", " 12 "}, {"size", "small"},
	}, 0.8, "ok"))
	got := newTestClaude(t, srv).Suggest(context.Background(), userText)
	wantFields(t, got, map[string]any{"name": "demo-env", "ttl_hours": 12, "size": "S"})
	if _, isInt := got.Fields["ttl_hours"].(int); !isInt {
		t.Errorf("ttl_hours is %T, want int", got.Fields["ttl_hours"])
	}

	srv2, _ := answerAPI(t, answerJSON("dev-environment", [][2]string{{"ttl_hours", "twelve"}, {"size", "M"}}, 0.8, "ok"))
	got = newTestClaude(t, srv2).Suggest(context.Background(), userText)
	wantFields(t, got, map[string]any{"size": "M"})
}

func TestClaudeDropsInvalidFields(t *testing.T) {
	srv, _ := answerAPI(t, answerJSON("access-request", [][2]string{
		{"application", "grafana"}, {"role", "read"}, {"duration_days", "500"}, {"color", "red"},
		{"justification", "   "},
	}, 0.7, "ok"))
	got := newTestClaude(t, srv).Suggest(context.Background(), userText)
	wantFields(t, got, map[string]any{"application": "grafana", "role": "read"})
	if got.Source != SourceClaude {
		t.Errorf("source = %q", got.Source)
	}
}

func TestClaudeDuplicateFieldFirstWins(t *testing.T) {
	srv, _ := answerAPI(t, answerJSON("rotate-secret", [][2]string{
		{"service", "billing-worker"}, {"service", "notifications"}, {"environment", "stage"},
	}, 0.6, "ok"))
	got := newTestClaude(t, srv).Suggest(context.Background(), userText)
	wantFields(t, got, map[string]any{"service": "billing-worker", "environment": "staging"})
}

func TestClaudeDoesNotFillFreeTextField(t *testing.T) {
	srv, _ := answerAPI(t, answerJSON("restart-service", [][2]string{{"service", "search-indexer"}}, 0.6, "ok"))
	got := newTestClaude(t, srv).Suggest(context.Background(), userText)
	wantFields(t, got, map[string]any{"service": "search-indexer"})
}

func TestClaudeClampsConfidence(t *testing.T) {
	for in, want := range map[float64]float64{1.7: 1, -2: 0, 0.25: 0.25} {
		srv, _ := answerAPI(t, answerJSON("rotate-secret", nil, in, "ok"))
		got := newTestClaude(t, srv).Suggest(context.Background(), userText)
		if got.Confidence != want {
			t.Errorf("confidence %v -> %v, want %v", in, got.Confidence, want)
		}
	}
}

func TestClaudeExplanationTrimmedAndCut(t *testing.T) {
	long := "  " + strings.Repeat("é", 400) + "  "
	srv, _ := answerAPI(t, answerJSON("rotate-secret", nil, 0.5, long))
	got := newTestClaude(t, srv).Suggest(context.Background(), userText)
	if n := utf8.RuneCountInString(got.Explanation); n != 300 {
		t.Fatalf("explanation has %d code points, want 300", n)
	}
	if got.Explanation != strings.Repeat("é", 300) {
		t.Errorf("explanation not cut cleanly")
	}

	srv2, _ := answerAPI(t, answerJSON("rotate-secret", nil, 0.5, "  short \n"))
	if got := newTestClaude(t, srv2).Suggest(context.Background(), userText); got.Explanation != "short" {
		t.Errorf("explanation = %q", got.Explanation)
	}
}

func TestClaudeNone(t *testing.T) {
	srv, _ := answerAPI(t, answerJSON("none", [][2]string{{"service", "checkout-api"}}, 0.9, "unrelated"))
	got := newTestClaude(t, srv).Suggest(context.Background(), userText)
	want := Result{
		CatalogItemID: "", Fields: map[string]any{}, Confidence: 0,
		Explanation: noMatchExplanation, Source: SourceClaude,
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %#v, want %#v", got, want)
	}
}

// fallbackCases are the answers that make Claude fall back, with the reason
// the warning must carry.
type fallbackCase struct {
	name   string
	reason string
	server func(t *testing.T) *httptest.Server
	setup  func(c *Claude)
	ctx    func() (context.Context, context.CancelFunc)
}

func fixedServer(status int, body string, headers ...string) func(t *testing.T) *httptest.Server {
	return func(t *testing.T) *httptest.Server {
		srv, _ := fakeAPI(t, status, body, headers...)
		return srv
	}
}

func slowServer(t *testing.T) *httptest.Server {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-release:
		case <-time.After(5 * time.Second):
		}
	}))
	t.Cleanup(func() { close(release); srv.Close() })
	return srv
}

func closedServer(t *testing.T) *httptest.Server {
	srv := httptest.NewServer(http.NotFoundHandler())
	srv.Close()
	return srv
}

func fallbackCases() []fallbackCase {
	apiErrBody := `{"type":"error","error":{"type":"api_error","message":"boom ` + answerMark + `"},"request_id":"req_body"}`
	return []fallbackCase{
		{name: "http 500", reason: "api_error", server: fixedServer(500, apiErrBody, "request-id", "req_abc")},
		{name: "refusal", reason: "refusal", server: fixedServer(200, messageJSON(answerMark, "refusal"))},
		{name: "invalid json", reason: "invalid_json", server: fixedServer(200, messageJSON("not json "+answerMark, "end_turn"))},
		{name: "unknown item", reason: "unknown_item", server: fixedServer(200, messageJSON(answerJSON("delete-everything", nil, 1, answerMark), "end_turn"))},
		{name: "no text block", reason: "no_text", server: fixedServer(200, `{"id":"msg_1","type":"message","role":"assistant","model":"claude-opus-5-5","content":[],"stop_reason":"end_turn","stop_sequence":null,"usage":{"input_tokens":1,"output_tokens":1}}`)},
		{name: "timeout", reason: "timeout", server: slowServer, setup: func(c *Claude) { c.timeout = 80 * time.Millisecond }},
		{name: "canceled", reason: "canceled", server: slowServer, ctx: func() (context.Context, context.CancelFunc) {
			ctx, cancel := context.WithCancel(context.Background())
			time.AfterFunc(80*time.Millisecond, cancel)
			return ctx, cancel
		}},
		{name: "transport error", reason: "transport_error", server: closedServer},
	}
}

func TestClaudeFallsBackAndLogsReason(t *testing.T) {
	for _, tc := range fallbackCases() {
		t.Run(tc.name, func(t *testing.T) {
			srv := tc.server(t)
			var buf bytes.Buffer
			c := newTestClaude(t, srv).WithLogger(slog.New(slog.NewJSONHandler(&buf, nil)))
			if tc.setup != nil {
				tc.setup(c)
			}
			ctx, cancel := context.WithCancel(context.Background())
			if tc.ctx != nil {
				ctx, cancel = tc.ctx()
			}
			defer cancel()

			start := time.Now()
			got := c.Suggest(ctx, userText)
			if d := time.Since(start); d > 3*time.Second {
				t.Errorf("Suggest took %v", d)
			}
			want := NewOffline(loadTestCatalog(t)).Suggest(context.Background(), userText)
			if !reflect.DeepEqual(got, want) || got.Source != SourceOffline {
				t.Fatalf("got %#v, want the offline result %#v", got, want)
			}

			lines := strings.Split(strings.TrimSpace(buf.String()), "\n")
			if len(lines) != 1 {
				t.Fatalf("%d log records, want 1:\n%s", len(lines), buf.String())
			}
			var rec map[string]any
			if err := json.Unmarshal([]byte(lines[0]), &rec); err != nil {
				t.Fatal(err)
			}
			if rec["level"] != "WARN" || rec["reason"] != tc.reason {
				t.Errorf("record = %v, want WARN with reason %q", rec, tc.reason)
			}
			if tc.reason == "api_error" {
				if rec["status"] != float64(500) || rec["error_type"] != "api_error" || rec["request_id"] != "req_abc" {
					t.Errorf("api error attributes = %v", rec)
				}
				if m, _ := rec["message"].(string); !strings.HasPrefix(m, "boom") {
					t.Errorf("message = %v", rec["message"])
				}
			}
			if tc.reason == "transport_error" {
				if _, ok := rec["error"]; !ok {
					t.Errorf("no error attribute: %v", rec)
				}
			}
			logged := buf.String()
			if tc.reason != "api_error" {
				// the API's own message is the one thing a warning may repeat
				if strings.Contains(logged, answerMark) {
					t.Errorf("log holds the model's answer: %s", logged)
				}
			}
			for _, secret := range []string{testAPIKey, "USERTEXT-8f3a"} {
				if strings.Contains(logged, secret) {
					t.Errorf("log leaks %q: %s", secret, logged)
				}
			}
		})
	}
}

func TestClaudeAPIMessageCutTo200(t *testing.T) {
	body := `{"type":"error","error":{"type":"overloaded_error","message":"` + strings.Repeat("ü", 500) + `"}}`
	srv, _ := fakeAPI(t, 529, body)
	var buf bytes.Buffer
	c := newTestClaude(t, srv).WithLogger(slog.New(slog.NewJSONHandler(&buf, nil)))
	c.Suggest(context.Background(), userText)
	var rec map[string]any
	if err := json.Unmarshal(bytes.TrimSpace(buf.Bytes()), &rec); err != nil {
		t.Fatal(err)
	}
	if n := utf8.RuneCountInString(rec["message"].(string)); n != 200 {
		t.Errorf("message has %d code points, want 200", n)
	}
	if rec["status"] != float64(529) || rec["error_type"] != "overloaded_error" {
		t.Errorf("record = %v", rec)
	}
}

func TestClaudeHTTPErrorFallsBackWithFields(t *testing.T) {
	srv, _ := fakeAPI(t, 500, `{"type":"error","error":{"type":"api_error","message":"x"}}`)
	got := newTestClaude(t, srv).Suggest(context.Background(), "please restart checkout-api in staging, the pods look stuck")
	if got.Source != SourceOffline || got.CatalogItemID != "restart-service" || got.Fields == nil {
		t.Fatalf("got %#v", got)
	}
}

func TestClaudeTimeoutReturnsPromptly(t *testing.T) {
	srv := slowServer(t)
	c := newTestClaude(t, srv)
	c.timeout = 100 * time.Millisecond
	start := time.Now()
	got := c.Suggest(context.Background(), userText)
	if d := time.Since(start); d > 2*time.Second {
		t.Errorf("Suggest took %v with a 100ms deadline", d)
	}
	if got.Source != SourceOffline {
		t.Errorf("source = %q", got.Source)
	}
}

func TestClaudeTimeoutCoversRetries(t *testing.T) {
	var mu sync.Mutex
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		calls++
		mu.Unlock()
		w.WriteHeader(503)
		_, _ = io.WriteString(w, `{"type":"error","error":{"type":"overloaded_error","message":"busy"}}`)
	}))
	t.Cleanup(srv.Close)
	isolateEnv(t)
	c := NewClaude(loadTestCatalog(t), testAPIKey, nil, option.WithBaseURL(srv.URL), option.WithMaxRetries(5)).WithLogger(quietLogger())
	c.timeout = 200 * time.Millisecond
	start := time.Now()
	got := c.Suggest(context.Background(), userText)
	if d := time.Since(start); d > 3*time.Second {
		t.Errorf("Suggest took %v: the deadline does not cover the retries", d)
	}
	if got.Source != SourceOffline {
		t.Errorf("source = %q", got.Source)
	}
}

func TestClaudeDefaultTimeoutIs15s(t *testing.T) {
	srv, _ := answerAPI(t, okAnswerRaw)
	if got := newTestClaude(t, srv).timeout; got != 15*time.Second {
		t.Errorf("default timeout = %v", got)
	}
}

func TestClaudeEmptyTextMakesNoCall(t *testing.T) {
	srv, cap := answerAPI(t, okAnswerRaw)
	var buf bytes.Buffer
	c := newTestClaude(t, srv).WithLogger(slog.New(slog.NewJSONHandler(&buf, nil)))
	for _, text := range []string{"", "   ", "\n\t "} {
		got := c.Suggest(context.Background(), text)
		if got.Source != SourceOffline || got.Fields == nil {
			t.Errorf("%q: got %#v", text, got)
		}
	}
	if n := len(cap.all()); n != 0 {
		t.Errorf("%d API calls for blank text", n)
	}
	if buf.Len() != 0 {
		t.Errorf("blank text logged: %s", buf.String())
	}
}

type recordingFallback struct {
	mu   sync.Mutex
	ctxs []context.Context
	res  Result
}

type ctxKey struct{}

func (f *recordingFallback) Suggest(ctx context.Context, _ string) Result {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ctxs = append(f.ctxs, ctx)
	return f.res
}

func TestClaudeUsesGivenFallbackWithCallersContext(t *testing.T) {
	srv, _ := fakeAPI(t, 500, `{"type":"error","error":{"type":"api_error","message":"x"}}`)
	isolateEnv(t)
	fb := &recordingFallback{res: Result{CatalogItemID: "rotate-secret", Source: SourceOffline}} // Fields nil
	c := NewClaude(loadTestCatalog(t), testAPIKey, fb, option.WithBaseURL(srv.URL), option.WithMaxRetries(0)).WithLogger(quietLogger())
	ctx := context.WithValue(context.Background(), ctxKey{}, "caller")
	got := c.Suggest(ctx, userText)
	if got.CatalogItemID != "rotate-secret" {
		t.Fatalf("got %#v", got)
	}
	if got.Fields == nil {
		t.Errorf("Fields is nil")
	}
	if len(fb.ctxs) != 1 || fb.ctxs[0].Value(ctxKey{}) != "caller" {
		t.Errorf("fallback did not get the caller's context")
	}
	if _, has := fb.ctxs[0].Deadline(); has {
		t.Errorf("fallback context carries the API deadline")
	}
}

func TestClaudeCallersOptionsWin(t *testing.T) {
	srv, cap := answerAPI(t, okAnswerRaw)
	c := newTestClaude(t, srv, option.WithAPIKey("caller-key"))
	c.Suggest(context.Background(), userText)
	if got := cap.only(t).Header.Get("Authorization"); got != "Bearer caller-key" {
		t.Errorf("Authorization = %q, want the caller's key", got)
	}

	srv2, cap2 := answerAPI(t, okAnswerRaw)
	newTestClaude(t, srv2).Suggest(context.Background(), userText)
	if got := cap2.only(t).Header.Get("Authorization"); got != "Bearer "+testAPIKey {
		t.Errorf("Authorization = %q, want the constructor key", got)
	}
}

func TestClaudeEnvironmentDoesNotOverrideExplicitSettings(t *testing.T) {
	srv, cap := answerAPI(t, okAnswerRaw)
	isolateEnv(t)
	t.Setenv("ANTHROPIC_API_KEY", "env-key")
	t.Setenv("ANTHROPIC_AUTH_TOKEN", "env-token")
	t.Setenv("ANTHROPIC_BASE_URL", "http://127.0.0.1:1") // nothing listens here
	c := NewClaude(loadTestCatalog(t), testAPIKey, nil, option.WithBaseURL(srv.URL), option.WithMaxRetries(0)).WithLogger(quietLogger())
	got := c.Suggest(context.Background(), userText)
	if got.Source != SourceClaude {
		t.Fatalf("source = %q", got.Source)
	}
	req := cap.only(t)
	if req.Header.Get("Authorization") != "Bearer "+testAPIKey || req.Header.Get("X-Api-Key") != "" {
		t.Errorf("credentials from the environment leaked into the request: %v", req.Header)
	}
}

func TestClaudeSafeForConcurrentUse(t *testing.T) {
	srv, cap := answerAPI(t, okAnswerRaw)
	c := newTestClaude(t, srv)
	const workers, each = 8, 5
	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < each; i++ {
				got := c.Suggest(context.Background(), userText)
				if got.Source != SourceClaude || got.CatalogItemID != "restart-service" {
					t.Errorf("got %#v", got)
					return
				}
			}
		}()
	}
	wg.Wait()
	if n := len(cap.all()); n != workers*each {
		t.Errorf("%d requests, want %d", n, workers*each)
	}
}

func TestClaudeWithLoggerReturnsCopy(t *testing.T) {
	srv, _ := fakeAPI(t, 500, `{"type":"error","error":{"type":"api_error","message":"x"}}`)
	base := newTestClaude(t, srv)
	var buf bytes.Buffer
	withLog := base.WithLogger(slog.New(slog.NewJSONHandler(&buf, nil)))
	if withLog == base {
		t.Fatal("WithLogger returned the same value")
	}
	if base.WithLogger(nil).logger != base.logger {
		t.Errorf("nil logger changed the logger")
	}
	base.Suggest(context.Background(), userText)
	if buf.Len() != 0 {
		t.Errorf("the original wrote to the copy's logger")
	}
	withLog.Suggest(context.Background(), userText)
	if buf.Len() == 0 {
		t.Errorf("the copy did not use its logger")
	}
}

func TestClaudeUsesDefaultLoggerAtCallTime(t *testing.T) {
	srv, _ := fakeAPI(t, 500, `{"type":"error","error":{"type":"api_error","message":"x"}}`)
	isolateEnv(t)
	c := NewClaude(loadTestCatalog(t), testAPIKey, nil, option.WithBaseURL(srv.URL), option.WithMaxRetries(0))

	prev := slog.Default()
	t.Cleanup(func() { slog.SetDefault(prev) })
	var buf bytes.Buffer
	slog.SetDefault(slog.New(slog.NewJSONHandler(&buf, nil))) // set after construction
	c.Suggest(context.Background(), userText)
	if !strings.Contains(buf.String(), `"reason":"api_error"`) {
		t.Errorf("default logger got %q", buf.String())
	}
}

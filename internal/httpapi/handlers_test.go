package httpapi

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/momchilborisov05-eng/self-service-ops-portal/internal/auth"
	"github.com/momchilborisov05-eng/self-service-ops-portal/internal/requests"
	"github.com/momchilborisov05-eng/self-service-ops-portal/internal/suggest"
)

func TestHealthzNoAuth(t *testing.T) {
	a := newTestAPI(t)
	r := a.do(t, "GET", "/healthz", "", nil, nil)
	wantStatus(t, r, http.StatusOK)
	if got := r.json(t)["status"]; got != "ok" {
		t.Errorf("status = %v, want ok", got)
	}
}

func TestReadyzReflectsReadyFunc(t *testing.T) {
	var down atomic.Bool
	a := newTestAPI(t, func(o *Options) {
		o.Ready = func(context.Context) error {
			if down.Load() {
				return errors.New("store down")
			}
			return nil
		}
	})

	r := a.do(t, "GET", "/readyz", "", nil, nil)
	wantStatus(t, r, http.StatusOK)
	if got := r.json(t)["status"]; got != "ok" {
		t.Errorf("ready: status = %v, want ok", got)
	}

	down.Store(true)
	r = a.do(t, "GET", "/readyz", "", nil, nil)
	wantStatus(t, r, http.StatusServiceUnavailable)
	if got := r.json(t)["status"]; got != "unavailable" {
		t.Errorf("not ready: status = %v, want unavailable", got)
	}
	if strings.Contains(string(r.Body), "store down") {
		t.Errorf("readyz body leaks the error: %s", r.Body)
	}
}

func TestReadyzNilReadyMeansReady(t *testing.T) {
	a := newTestAPI(t)
	wantStatus(t, a.do(t, "GET", "/readyz", "", nil, nil), http.StatusOK)
}

func TestAPIRequiresToken(t *testing.T) {
	a := newTestAPI(t)
	r := a.do(t, "GET", "/api/catalog", "", nil, nil)
	wantError(t, r, http.StatusUnauthorized, "unauthorized")
	if got := r.Header.Get("WWW-Authenticate"); got != `Bearer realm="ops-portal"` {
		t.Errorf("WWW-Authenticate = %q", got)
	}
}

func TestExpiredToken401(t *testing.T) {
	a := newTestAPI(t)
	expired, err := a.IDP.MintToken("alice", -time.Minute, nil)
	if err != nil {
		t.Fatal(err)
	}
	r := a.do(t, "GET", "/api/catalog", expired, nil, nil)
	wantError(t, r, http.StatusUnauthorized, "unauthorized")
	got := r.Header.Get("WWW-Authenticate")
	if !strings.HasPrefix(got, "Bearer") || !strings.Contains(got, `error="invalid_token"`) {
		t.Errorf("WWW-Authenticate = %q, want Bearer with error=\"invalid_token\"", got)
	}
}

func TestBearerSchemeParsing(t *testing.T) {
	a := newTestAPI(t)
	plain := `Bearer realm="ops-portal"`
	cases := []struct {
		name, header, challenge string
		status                  int
	}{
		{"basic scheme", "Basic YWxpY2U6c2VjcmV0", plain, 401},
		{"empty bearer", "Bearer ", plain, 401},
		{"scheme only", "Bearer", plain, 401},
		{"garbage token", "Bearer not-a-jwt", `Bearer realm="ops-portal", error="invalid_token"`, 401},
		{"lowercase scheme", "bearer " + a.Alice, "", 200},
		{"uppercase scheme", "BEARER " + a.Alice, "", 200},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := a.do(t, "GET", "/api/catalog", "", nil, map[string]string{"Authorization": c.header})
			wantStatus(t, r, c.status)
			if got := r.Header.Get("WWW-Authenticate"); got != c.challenge {
				t.Errorf("WWW-Authenticate = %q, want %q", got, c.challenge)
			}
		})
	}
}

type brokenVerifier struct{}

func (brokenVerifier) Verify(context.Context, string) (auth.Principal, error) {
	return auth.Principal{}, errors.New("jwks fetch failed")
}

func TestVerifierFailureIs500(t *testing.T) {
	a := newTestAPI(t, func(o *Options) { o.Verifier = brokenVerifier{} })
	r := a.do(t, "GET", "/api/catalog", "some-token", nil, nil)
	wantError(t, r, http.StatusInternalServerError, "internal")
	if strings.Contains(string(r.Body), "jwks") {
		t.Errorf("500 body leaks the error: %s", r.Body)
	}
	if strings.Contains(a.Logs.String(), "some-token") {
		t.Error("log contains the token")
	}
}

func TestCatalogHidesIntegrationIDs(t *testing.T) {
	a := newTestAPI(t)
	r := a.do(t, "GET", "/api/catalog", a.Alice, nil, nil)
	wantStatus(t, r, http.StatusOK)
	items, _ := r.json(t)["items"].([]any)
	if len(items) != 4 {
		t.Fatalf("items = %d, want 4", len(items))
	}
	for _, s := range []string{"jobId", "requestTypeId", "keywords", "aliases"} {
		if strings.Contains(string(r.Body), s) {
			t.Errorf("catalog body contains %q", s)
		}
	}
}

func TestCreateRequest201WithLocation(t *testing.T) {
	a := newTestAPI(t)
	r := a.do(t, "POST", "/api/requests", a.Alice, map[string]any{"catalogItemId": "restart-service", "fields": prodRestart()}, nil)
	wantStatus(t, r, http.StatusCreated)
	body := r.json(t)
	id, _ := body["id"].(string)
	if id == "" {
		t.Fatalf("no id: %s", r.Body)
	}
	if got := r.Header.Get("Location"); got != "/api/requests/"+id {
		t.Errorf("Location = %q, want /api/requests/%s", got, id)
	}
	if r.Header.Get("Idempotent-Replayed") != "" {
		t.Error("Idempotent-Replayed set on a 201")
	}
	if body["status"] != "pending_approval" {
		t.Errorf("status = %v", body["status"])
	}
	jiraObj, _ := body["jira"].(map[string]any)
	if jiraObj["key"] != "NW-1" || jiraObj["pending"] != false {
		t.Errorf("jira = %v, want key NW-1, pending false", jiraObj)
	}
	if body["catalogItemId"] != "restart-service" || body["title"] != "Restart a service: checkout-api / production" {
		t.Errorf("request = %s", r.Body)
	}
	req, _ := body["requester"].(map[string]any)
	if req["sub"] != "u-alice" || req["name"] != "Alice Petrova" {
		t.Errorf("requester = %v", req)
	}
	rd, _ := body["rundeck"].(map[string]any)
	if rd == nil || rd["executionId"] != "" || rd["status"] != "" {
		t.Errorf("rundeck = %v, want empty strings", rd)
	}
	if body["createdAt"] != "2026-12-08T09:00:00Z" || body["updatedAt"] != "2026-12-08T09:00:00Z" {
		t.Errorf("timestamps = %v / %v", body["createdAt"], body["updatedAt"])
	}
	for _, k := range []string{"startedAt", "finishedAt", "version", "Version", "idempotencyKey", "jiraOutbox"} {
		if _, ok := body[k]; ok {
			t.Errorf("request JSON has %q", k)
		}
	}
}

func TestCreateStagingRestartRuns(t *testing.T) {
	a := newTestAPI(t)
	body := a.create(t, a.Alice, "restart-service", stagingRestart())
	if body["status"] != "running" {
		t.Fatalf("status = %v, want running", body["status"])
	}
	rd, _ := body["rundeck"].(map[string]any)
	if id, _ := rd["executionId"].(string); id == "" {
		t.Errorf("rundeck.executionId is empty: %v", rd)
	}
	if body["startedAt"] != "2026-12-08T09:00:00Z" {
		t.Errorf("startedAt = %v", body["startedAt"])
	}
}

func TestIdempotentReplay(t *testing.T) {
	a := newTestAPI(t)
	payload := map[string]any{"catalogItemId": "restart-service", "fields": prodRestart()}
	h := map[string]string{"Idempotency-Key": "abc:1"}

	first := a.do(t, "POST", "/api/requests", a.Alice, payload, h)
	wantStatus(t, first, http.StatusCreated)
	second := a.do(t, "POST", "/api/requests", a.Alice, payload, h)
	wantStatus(t, second, http.StatusOK)
	if second.Header.Get("Idempotent-Replayed") != "true" {
		t.Errorf("Idempotent-Replayed = %q, want true", second.Header.Get("Idempotent-Replayed"))
	}
	if second.Header.Get("Location") != "" {
		t.Errorf("Location sent on a replay: %q", second.Header.Get("Location"))
	}
	if first.json(t)["id"] != second.json(t)["id"] {
		t.Errorf("ids differ: %v vs %v", first.json(t)["id"], second.json(t)["id"])
	}
}

func TestIdempotencyKeyPerUser(t *testing.T) {
	a := newTestAPI(t)
	payload := map[string]any{"catalogItemId": "restart-service", "fields": prodRestart()}
	h := map[string]string{"Idempotency-Key": "k1"}
	ra := a.do(t, "POST", "/api/requests", a.Alice, payload, h)
	rb := a.do(t, "POST", "/api/requests", a.Bob, payload, h)
	wantStatus(t, ra, http.StatusCreated)
	wantStatus(t, rb, http.StatusCreated)
	if ra.json(t)["id"] == rb.json(t)["id"] {
		t.Fatalf("alice and bob got the same request %v", ra.json(t)["id"])
	}
	req, _ := rb.json(t)["requester"].(map[string]any)
	if req["sub"] != "u-bob" {
		t.Errorf("bob's request belongs to %v", req["sub"])
	}
}

func TestBadIdempotencyKey400(t *testing.T) {
	a := newTestAPI(t)
	payload := map[string]any{"catalogItemId": "restart-service", "fields": prodRestart()}
	for _, key := range []string{"has space", "", strings.Repeat("a", 129), "ключ"} {
		r := a.do(t, "POST", "/api/requests", a.Alice, payload, map[string]string{"Idempotency-Key": key})
		wantError(t, r, http.StatusBadRequest, "bad_request")
	}
	wantStatus(t, a.do(t, "POST", "/api/requests", a.Alice, payload, map[string]string{"Idempotency-Key": strings.Repeat("a", 128)}), http.StatusCreated)
}

func TestDuplicateIdempotencyKey400(t *testing.T) {
	a := newTestAPI(t)
	req, err := http.NewRequest("POST", a.URL+"/api/requests", strings.NewReader(`{"catalogItemId":"restart-service","fields":{"service":"checkout-api","environment":"production","reason":"Pods keep crashing"}}`))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+a.Alice)
	req.Header.Add("Idempotency-Key", "k1")
	req.Header.Add("Idempotency-Key", "k2")
	wantError(t, a.send(t, req), http.StatusBadRequest, "bad_request")
}

func TestValidation422WithFields(t *testing.T) {
	a := newTestAPI(t)
	r := a.do(t, "POST", "/api/requests", a.Alice, map[string]any{"catalogItemId": "access-request", "fields": accessRequest("short", 30)}, nil)
	wantError(t, r, http.StatusUnprocessableEntity, "validation_failed")
	if got := r.errorFields(t)["justification"]; got != "too_short" {
		t.Errorf("fields.justification = %v, want too_short", got)
	}
}

func TestNumericStringRejected422(t *testing.T) {
	a := newTestAPI(t)
	for _, days := range []any{"30", 2.5} {
		r := a.do(t, "POST", "/api/requests", a.Alice, map[string]any{"catalogItemId": "access-request", "fields": accessRequest("Need dashboards for on-call", days)}, nil)
		wantError(t, r, http.StatusUnprocessableEntity, "validation_failed")
		if got := r.errorFields(t)["duration_days"]; got != "not_integer" {
			t.Errorf("duration_days %v: fields.duration_days = %v, want not_integer", days, got)
		}
	}
}

func TestUnknownCatalogItem422(t *testing.T) {
	a := newTestAPI(t)
	r := a.do(t, "POST", "/api/requests", a.Alice, map[string]any{"catalogItemId": "nope", "fields": map[string]any{}}, nil)
	wantError(t, r, http.StatusUnprocessableEntity, "validation_failed")
	if got := r.errorFields(t)["catalogItemId"]; got != "unknown" {
		t.Errorf("fields.catalogItemId = %v, want unknown", got)
	}
}

func TestMissingFieldsIsEmptyMap(t *testing.T) {
	a := newTestAPI(t)
	for _, body := range []string{`{"catalogItemId":"restart-service"}`, `{"catalogItemId":"restart-service","fields":null}`} {
		r := a.do(t, "POST", "/api/requests", a.Alice, body, nil)
		wantError(t, r, http.StatusUnprocessableEntity, "validation_failed")
		f := r.errorFields(t)
		if f["service"] != "required" || f["environment"] != "required" || f["reason"] != "required" {
			t.Errorf("%s: fields = %v", body, f)
		}
	}
}

func TestUnknownJSONField400(t *testing.T) {
	a := newTestAPI(t)
	r := a.do(t, "POST", "/api/requests", a.Alice, map[string]any{"catalogItemId": "restart-service", "fields": prodRestart(), "priority": "high"}, nil)
	wantError(t, r, http.StatusBadRequest, "bad_request")
}

func TestMalformedBodies400(t *testing.T) {
	a := newTestAPI(t)
	valid := `{"catalogItemId":"restart-service","fields":{"service":"checkout-api","environment":"production","reason":"Pods keep crashing"}}`
	bodies := map[string]string{
		"trailing object":  valid + `{}`,
		"trailing garbage": valid + ` x`,
		"not json":         `{catalogItemId:`,
		"array":            `[]`,
		"null":             `null`,
		"string":           `"restart-service"`,
		"empty":            ``,
		"wrong type":       `{"catalogItemId":5}`,
	}
	for name, body := range bodies {
		t.Run(name, func(t *testing.T) {
			wantError(t, a.do(t, "POST", "/api/requests", a.Alice, body, nil), http.StatusBadRequest, "bad_request")
		})
	}
	// Trailing whitespace is not trailing data.
	wantStatus(t, a.do(t, "POST", "/api/requests", a.Alice, valid+"\n  ", nil), http.StatusCreated)
}

func TestBodyTooLarge413(t *testing.T) {
	a := newTestAPI(t)
	r := a.do(t, "POST", "/api/requests", a.Alice, map[string]any{"catalogItemId": "access-request", "fields": accessRequest(strings.Repeat("a", 70*1024), 30)}, nil)
	wantError(t, r, http.StatusRequestEntityTooLarge, "payload_too_large")
}

func TestBodyTooLargeNeedsTokenFirst(t *testing.T) {
	a := newTestAPI(t)
	r := a.do(t, "POST", "/api/requests", "", strings.Repeat("a", 70*1024), nil)
	wantError(t, r, http.StatusUnauthorized, "unauthorized")
}

func TestSubmitErrorIsNever201(t *testing.T) {
	a := newTestAPI(t)
	a.Store.failAppend.Store(true) // the request is stored, then its first event fails
	r := a.do(t, "POST", "/api/requests", a.Alice, map[string]any{"catalogItemId": "restart-service", "fields": prodRestart()}, nil)
	wantError(t, r, http.StatusInternalServerError, "internal")
	if r.Header.Get("Location") != "" {
		t.Errorf("Location sent with a failed submit: %q", r.Header.Get("Location"))
	}
	if strings.Contains(string(r.Body), errInjected.Error()) {
		t.Errorf("500 body leaks the error: %s", r.Body)
	}
	all, err := a.Store.ListAll(context.Background())
	if err != nil || len(all) != 1 {
		t.Fatalf("stored requests = %d (%v), want 1: Submit must have reported created", len(all), err)
	}
	lines := waitForLog(t, a.Logs, func(ls []map[string]any) bool {
		for _, l := range ls {
			if l["created"] == true {
				return true
			}
		}
		return false
	})
	found := false
	for _, l := range lines {
		if l["created"] == true && l["request"] == all[0].ID {
			found = true
		}
	}
	if !found {
		t.Errorf("no log line with created=true and request=%s:\n%s", all[0].ID, a.Logs.String())
	}
}

func TestRequesterCannotSeeOthers404(t *testing.T) {
	a := newTestAPI(t)
	id := a.create(t, a.Bob, "restart-service", prodRestart())["id"].(string)
	wantError(t, a.do(t, "GET", "/api/requests/"+id, a.Alice, nil, nil), http.StatusNotFound, "not_found")
	wantError(t, a.do(t, "GET", "/api/requests/does-not-exist", a.Alice, nil, nil), http.StatusNotFound, "not_found")
}

func TestApproverCanViewAny(t *testing.T) {
	a := newTestAPI(t)
	id := a.create(t, a.Alice, "restart-service", prodRestart())["id"].(string)
	r := a.do(t, "GET", "/api/requests/"+id, a.Bob, nil, nil)
	wantStatus(t, r, http.StatusOK)
	body := r.json(t)
	req, _ := body["request"].(map[string]any)
	if req["id"] != id {
		t.Errorf("request.id = %v", req["id"])
	}
	evs, _ := body["events"].([]any)
	if len(evs) != 2 {
		t.Fatalf("events = %d, want 2: %s", len(evs), r.Body)
	}
	first, _ := evs[0].(map[string]any)
	second, _ := evs[1].(map[string]any)
	if first["seq"] != float64(1) || first["action"] != "submitted" || first["from"] != "" || first["to"] != "submitted" {
		t.Errorf("first event = %v", first)
	}
	actor, _ := first["actor"].(map[string]any)
	if actor["sub"] != "u-alice" || actor["name"] != "Alice Petrova" {
		t.Errorf("first actor = %v", actor)
	}
	if second["action"] != "sent_for_approval" || second["from"] != "submitted" || second["to"] != "pending_approval" {
		t.Errorf("second event = %v", second)
	}
	if first["at"] != "2026-12-08T09:00:00Z" {
		t.Errorf("at = %v", first["at"])
	}
	for _, e := range []map[string]any{first, second} {
		if _, ok := e["comment"]; ok {
			t.Errorf("empty comment is not omitted: %v", e)
		}
		if _, ok := e["requestTitle"]; ok {
			t.Errorf("detail events carry requestTitle: %v", e)
		}
	}
}

func TestEventsCarryRequestID(t *testing.T) {
	a := newTestAPI(t)
	id := a.create(t, a.Alice, "restart-service", prodRestart())["id"].(string)
	r := a.do(t, "GET", "/api/requests/"+id, a.Alice, nil, nil)
	wantStatus(t, r, http.StatusOK)
	for _, e := range r.json(t)["events"].([]any) {
		if e.(map[string]any)["requestId"] != id {
			t.Errorf("event requestId = %v, want %s", e.(map[string]any)["requestId"], id)
		}
	}
}

func TestRequesterApprove403(t *testing.T) {
	a := newTestAPI(t)
	id := a.create(t, a.Alice, "restart-service", prodRestart())["id"].(string)
	wantError(t, a.do(t, "POST", "/api/requests/"+id+"/approve", a.Alice, nil, nil), http.StatusForbidden, "forbidden")
}

func TestSelfApproval403(t *testing.T) {
	a := newTestAPI(t)
	id := a.create(t, a.Bob, "restart-service", prodRestart())["id"].(string)
	wantError(t, a.do(t, "POST", "/api/requests/"+id+"/approve", a.Bob, map[string]any{"comment": "ok"}, nil), http.StatusForbidden, "self_approval")
}

func TestApproveRunsAndRecordsComment(t *testing.T) {
	a := newTestAPI(t)
	id := a.create(t, a.Alice, "restart-service", prodRestart())["id"].(string)
	r := a.do(t, "POST", "/api/requests/"+id+"/approve", a.Bob, map[string]any{"comment": "Go ahead"}, nil)
	wantStatus(t, r, http.StatusOK)
	body := r.json(t)
	if body["id"] != id || body["status"] != "running" {
		t.Fatalf("approve returned %s", r.Body)
	}
	evs := a.do(t, "GET", "/api/requests/"+id, a.Alice, nil, nil).json(t)["events"].([]any)
	approved := evs[2].(map[string]any)
	if approved["action"] != "approved" || approved["comment"] != "Go ahead" {
		t.Errorf("approved event = %v", approved)
	}
}

func TestSecondApproveConflict409(t *testing.T) {
	a := newTestAPI(t)
	id := a.create(t, a.Alice, "restart-service", prodRestart())["id"].(string)
	wantStatus(t, a.do(t, "POST", "/api/requests/"+id+"/approve", a.Bob, nil, nil), http.StatusOK)
	wantError(t, a.do(t, "POST", "/api/requests/"+id+"/approve", a.Bob, nil, nil), http.StatusConflict, "conflict")
}

func TestRejectRequiresComment422(t *testing.T) {
	a := newTestAPI(t)
	id := a.create(t, a.Alice, "restart-service", prodRestart())["id"].(string)
	for _, body := range []any{nil, map[string]any{"comment": ""}, map[string]any{"comment": "   "}} {
		r := a.do(t, "POST", "/api/requests/"+id+"/reject", a.Bob, body, nil)
		wantError(t, r, http.StatusUnprocessableEntity, "validation_failed")
		if got := r.errorFields(t)["comment"]; got != "required" {
			t.Errorf("body %v: fields.comment = %v, want required", body, got)
		}
	}
	r := a.do(t, "POST", "/api/requests/"+id+"/reject", a.Bob, map[string]any{"comment": "Not during the freeze"}, nil)
	wantStatus(t, r, http.StatusOK)
	if r.json(t)["status"] != "rejected" {
		t.Errorf("status = %v", r.json(t)["status"])
	}
	if r.json(t)["finishedAt"] != "2026-12-08T09:00:00Z" {
		t.Errorf("finishedAt = %v", r.json(t)["finishedAt"])
	}
}

func TestActionBodyChecks(t *testing.T) {
	a := newTestAPI(t)
	id := a.create(t, a.Alice, "restart-service", prodRestart())["id"].(string)
	for _, body := range []string{`{"comment":"x","reason":"y"}`, `[]`, `null`, `{"comment":1}`, `{} {}`} {
		wantError(t, a.do(t, "POST", "/api/requests/"+id+"/cancel", a.Alice, body, nil), http.StatusBadRequest, "bad_request")
	}
	long := strings.Repeat("я", 501)
	r := a.do(t, "POST", "/api/requests/"+id+"/cancel", a.Alice, map[string]any{"comment": long}, nil)
	wantError(t, r, http.StatusUnprocessableEntity, "validation_failed")
	if got := r.errorFields(t)["comment"]; got != "too_long" {
		t.Errorf("fields.comment = %v, want too_long", got)
	}
}

func TestCancelOwnPending200(t *testing.T) {
	a := newTestAPI(t)
	id := a.create(t, a.Alice, "restart-service", prodRestart())["id"].(string)
	r := a.do(t, "POST", "/api/requests/"+id+"/cancel", a.Alice, nil, nil)
	wantStatus(t, r, http.StatusOK)
	if r.json(t)["status"] != "cancelled" {
		t.Errorf("status = %v, want cancelled", r.json(t)["status"])
	}
}

func TestCancelRunning409(t *testing.T) {
	a := newTestAPI(t)
	id := a.create(t, a.Alice, "restart-service", stagingRestart())["id"].(string)
	wantError(t, a.do(t, "POST", "/api/requests/"+id+"/cancel", a.Alice, map[string]any{"comment": "never mind"}, nil), http.StatusConflict, "conflict")
}

func TestActionOnUnknownRequest404(t *testing.T) {
	a := newTestAPI(t)
	wantError(t, a.do(t, "POST", "/api/requests/nope/approve", a.Bob, nil, nil), http.StatusNotFound, "not_found")
}

func TestListAllAdminOnly(t *testing.T) {
	a := newTestAPI(t)
	id := a.create(t, a.Alice, "restart-service", prodRestart())["id"].(string)
	a.create(t, a.Bob, "restart-service", prodRestart())

	wantError(t, a.do(t, "GET", "/api/requests", a.Alice, nil, nil), http.StatusForbidden, "forbidden")
	wantError(t, a.do(t, "GET", "/api/requests?mine=false", a.Bob, nil, nil), http.StatusForbidden, "forbidden")

	r := a.do(t, "GET", "/api/requests", a.Carol, nil, nil)
	wantStatus(t, r, http.StatusOK)
	if items := r.json(t)["items"].([]any); len(items) != 2 {
		t.Errorf("carol sees %d requests, want 2", len(items))
	}

	r = a.do(t, "GET", "/api/requests?mine=true", a.Alice, nil, nil)
	wantStatus(t, r, http.StatusOK)
	items := r.json(t)["items"].([]any)
	if len(items) != 1 || items[0].(map[string]any)["id"] != id {
		t.Errorf("alice's own list = %s", r.Body)
	}
}

func TestBadMineParam400(t *testing.T) {
	a := newTestAPI(t)
	for _, q := range []string{"mine=yes", "mine=TRUE", "mine=1", "mine=", "mine", "mine=true&mine=true"} {
		wantError(t, a.do(t, "GET", "/api/requests?"+q, a.Carol, nil, nil), http.StatusBadRequest, "bad_request")
	}
}

func TestAuditAdminOnly(t *testing.T) {
	a := newTestAPI(t)
	a.create(t, a.Alice, "restart-service", prodRestart())
	wantError(t, a.do(t, "GET", "/api/audit", a.Alice, nil, nil), http.StatusForbidden, "forbidden")
	wantError(t, a.do(t, "GET", "/api/audit", a.Bob, nil, nil), http.StatusForbidden, "forbidden")
	r := a.do(t, "GET", "/api/audit", a.Carol, nil, nil)
	wantStatus(t, r, http.StatusOK)
	items := r.json(t)["items"].([]any)
	if len(items) != 2 {
		t.Fatalf("audit items = %d, want 2", len(items))
	}
	if items[0].(map[string]any)["action"] != "sent_for_approval" {
		t.Errorf("audit is not newest first: %s", r.Body)
	}
}

func TestAuditItemsCarryRequestTitle(t *testing.T) {
	a := newTestAPI(t)
	id := a.create(t, a.Alice, "restart-service", prodRestart())["id"].(string)
	r := a.do(t, "GET", "/api/audit", a.Carol, nil, nil)
	wantStatus(t, r, http.StatusOK)
	for _, it := range r.json(t)["items"].([]any) {
		e := it.(map[string]any)
		if e["requestId"] != id || e["requestTitle"] != "Restart a service: checkout-api / production" {
			t.Errorf("audit item = %v", e)
		}
	}
}

func TestAuditLimit(t *testing.T) {
	a := newTestAPI(t)
	a.create(t, a.Alice, "restart-service", prodRestart())
	for q, want := range map[string]int{"limit=1": 1, "limit=": 2, "limit=1000": 2, "limit=99999999999999999999999": 2} {
		r := a.do(t, "GET", "/api/audit?"+q, a.Carol, nil, nil)
		wantStatus(t, r, http.StatusOK)
		if got := len(r.json(t)["items"].([]any)); got != want {
			t.Errorf("%s: items = %d, want %d", q, got, want)
		}
	}
}

func TestBadLimit400(t *testing.T) {
	a := newTestAPI(t)
	for _, q := range []string{"limit=abc", "limit=0", "limit=-1", "limit=1.5", "limit=1&limit=2"} {
		wantError(t, a.do(t, "GET", "/api/audit?"+q, a.Carol, nil, nil), http.StatusBadRequest, "bad_request")
	}
}

func TestApprovalsExcludesOwn(t *testing.T) {
	a := newTestAPI(t)
	aliceID := a.create(t, a.Alice, "restart-service", prodRestart())["id"].(string)
	bobID := a.create(t, a.Bob, "restart-service", prodRestart())["id"].(string)

	r := a.do(t, "GET", "/api/approvals", a.Bob, nil, nil)
	wantStatus(t, r, http.StatusOK)
	items := r.json(t)["items"].([]any)
	if len(items) != 1 || items[0].(map[string]any)["id"] != aliceID {
		t.Errorf("bob's approvals = %s, want only %s (not his own %s)", r.Body, aliceID, bobID)
	}
	wantError(t, a.do(t, "GET", "/api/approvals", a.Alice, nil, nil), http.StatusForbidden, "forbidden")
}

func TestEmptyListsAreArrays(t *testing.T) {
	a := newTestAPI(t)
	for _, c := range []struct{ path, token string }{
		{"/api/requests", a.Carol},
		{"/api/requests?mine=true", a.Alice},
		{"/api/approvals", a.Bob},
		{"/api/audit", a.Carol},
	} {
		r := a.do(t, "GET", c.path, c.token, nil, nil)
		wantStatus(t, r, http.StatusOK)
		if got := strings.TrimSpace(string(r.Body)); got != `{"items":[]}` {
			t.Errorf("%s: body = %s, want {\"items\":[]}", c.path, got)
		}
	}
}

func TestRequestFieldsEmptyObject(t *testing.T) {
	if got := toRequestJSON(requests.Request{}).Fields; got == nil {
		t.Error("nil fields are not turned into an empty map")
	}
}

func TestRequestIDEchoed(t *testing.T) {
	a := newTestAPI(t)
	r := a.do(t, "GET", "/healthz", "", nil, map[string]string{"X-Request-Id": "abc-123"})
	if got := r.Header.Get("X-Request-Id"); got != "abc-123" {
		t.Errorf("X-Request-Id = %q, want abc-123", got)
	}
	r = a.do(t, "GET", "/healthz", "", nil, nil)
	if r.Header.Get("X-Request-Id") == "" {
		t.Error("no X-Request-Id generated")
	}
	for _, bad := range []string{"has space", "abc_123", strings.Repeat("a", 65)} {
		r = a.do(t, "GET", "/healthz", "", nil, map[string]string{"X-Request-Id": bad})
		if got := r.Header.Get("X-Request-Id"); got == bad || got == "" {
			t.Errorf("incoming %q: X-Request-Id = %q, want a generated one", bad, got)
		}
	}
}

func TestSecurityHeaders(t *testing.T) {
	a := newTestAPI(t)
	api := a.do(t, "GET", "/api/catalog", a.Alice, nil, nil)
	if api.Header.Get("X-Content-Type-Options") != "nosniff" || api.Header.Get("Cache-Control") != "no-store" {
		t.Errorf("/api/catalog headers = %v", api.Header)
	}
	unauth := a.do(t, "GET", "/api/catalog", "", nil, nil)
	if unauth.Header.Get("X-Content-Type-Options") != "nosniff" || unauth.Header.Get("Cache-Control") != "no-store" {
		t.Errorf("401 headers = %v", unauth.Header)
	}
	health := a.do(t, "GET", "/healthz", "", nil, nil)
	if health.Header.Get("X-Content-Type-Options") != "nosniff" {
		t.Errorf("/healthz lacks nosniff")
	}
	if health.Header.Get("Cache-Control") == "no-store" {
		t.Errorf("/healthz has the /api/ Cache-Control")
	}
	if api.Header.Get("Access-Control-Allow-Origin") != "" {
		t.Errorf("CORS header set")
	}
}

type panicSuggester struct{}

func (panicSuggester) Suggest(context.Context, string) suggest.Result { panic("suggester exploded") }

func TestPanicRecovered500(t *testing.T) {
	a := newTestAPI(t, func(o *Options) { o.Suggester = panicSuggester{} })
	r := a.do(t, "POST", "/api/suggest", a.Alice, map[string]any{"text": "restart checkout-api in prod"}, map[string]string{"X-Request-Id": "panic-1"})
	wantError(t, r, http.StatusInternalServerError, "internal")
	if strings.Contains(string(r.Body), "exploded") {
		t.Errorf("500 body leaks the panic: %s", r.Body)
	}
	if r.Header.Get("X-Request-Id") != "panic-1" || r.Header.Get("X-Content-Type-Options") != "nosniff" || r.Header.Get("Cache-Control") != "no-store" {
		t.Errorf("headers after panic = %v", r.Header)
	}

	// The server keeps serving.
	wantStatus(t, a.do(t, "GET", "/api/catalog", a.Alice, nil, nil), http.StatusOK)

	lines := waitForLog(t, a.Logs, func(ls []map[string]any) bool { return len(accessLines(ls, "panic-1")) > 0 })
	panics := 0
	for _, l := range lines {
		if l["msg"] == "panic" {
			panics++
			if l["request_id"] != "panic-1" || l["level"] != "ERROR" || l["path"] != "/api/suggest" ||
				!strings.Contains(l["panic"].(string), "exploded") || l["stack"] == "" {
				t.Errorf("panic log line = %v", l)
			}
		}
	}
	if panics != 1 {
		t.Errorf("panic logged %d times, want 1", panics)
	}
	access := accessLines(lines, "panic-1")
	if len(access) != 1 || access[0]["status"] != float64(500) {
		t.Errorf("access lines for the panic = %v, want one with status 500", access)
	}
}

func TestAccessLogOneLinePerRequest(t *testing.T) {
	a := newTestAPI(t)
	marker := "secret-body-marker-42"
	a.do(t, "POST", "/api/suggest", a.Alice, map[string]any{"text": "restart " + marker}, map[string]string{"X-Request-Id": "log-1"})
	a.do(t, "GET", "/api/catalog?x=1", a.Bob, nil, map[string]string{"X-Request-Id": "log-2"})
	a.do(t, "GET", "/api/catalog", "", nil, map[string]string{"X-Request-Id": "log-3"})

	lines := waitForLog(t, a.Logs, func(ls []map[string]any) bool {
		return len(accessLines(ls, "log-1")) > 0 && len(accessLines(ls, "log-2")) > 0 && len(accessLines(ls, "log-3")) > 0
	})
	want := map[string]struct {
		method, path string
		status       float64
	}{
		"log-1": {"POST", "/api/suggest", 200},
		"log-2": {"GET", "/api/catalog", 200},
		"log-3": {"GET", "/api/catalog", 401},
	}
	for id, w := range want {
		got := accessLines(lines, id)
		if len(got) != 1 {
			t.Errorf("%s: %d access lines, want 1", id, len(got))
			continue
		}
		l := got[0]
		if l["method"] != w.method || l["path"] != w.path || l["status"] != w.status {
			t.Errorf("%s: access line = %v", id, l)
		}
		if _, ok := l["duration_ms"].(float64); !ok {
			t.Errorf("%s: duration_ms missing: %v", id, l)
		}
	}
	all := a.Logs.String()
	for _, secret := range []string{a.Alice, a.Bob, marker, "Authorization", "Bearer"} {
		if strings.Contains(all, secret) {
			t.Errorf("log contains %.20q", secret)
		}
	}
}

func TestUnknownAPIPath404JSON(t *testing.T) {
	a := newTestAPI(t)
	wantError(t, a.do(t, "GET", "/api/nope", "", nil, nil), http.StatusNotFound, "not_found")
	wantError(t, a.do(t, "GET", "/api/requests/x/y/z", a.Alice, nil, nil), http.StatusNotFound, "not_found")
}

func TestUnknownPathOutsideAPI404JSON(t *testing.T) {
	a := newTestAPI(t)
	for _, p := range []string{"/", "/nope", "/healthz/extra"} {
		wantError(t, a.do(t, "GET", p, "", nil, nil), http.StatusNotFound, "not_found")
	}
}

func TestWrongMethod405JSON(t *testing.T) {
	a := newTestAPI(t)
	cases := []struct{ method, path, allow string }{
		{"DELETE", "/api/catalog", "GET"},
		{"GET", "/api/requests/x/approve", "POST"},
		{"PUT", "/api/requests", "GET, POST"},
		{"POST", "/healthz", "GET"},
	}
	for _, c := range cases {
		r := a.do(t, c.method, c.path, "", nil, nil)
		wantError(t, r, http.StatusMethodNotAllowed, "method_not_allowed")
		if got := r.Header.Get("Allow"); got != c.allow {
			t.Errorf("%s %s: Allow = %q, want %q", c.method, c.path, got, c.allow)
		}
	}
}

func TestSuggestEndpoint(t *testing.T) {
	a := newTestAPI(t)
	r := a.do(t, "POST", "/api/suggest", a.Alice, map[string]any{"text": "restart checkout-api in prod"}, nil)
	wantStatus(t, r, http.StatusOK)
	body := r.json(t)
	if body["catalogItemId"] != "restart-service" || body["source"] != "offline" {
		t.Errorf("suggest = %s", r.Body)
	}
	r = a.do(t, "POST", "/api/suggest", a.Alice, map[string]any{"text": ""}, nil)
	wantError(t, r, http.StatusUnprocessableEntity, "validation_failed")
	if got := r.errorFields(t)["text"]; got != "required" {
		t.Errorf("fields.text = %v, want required", got)
	}
	r = a.do(t, "POST", "/api/suggest", a.Alice, map[string]any{"text": " \n\t "}, nil)
	wantError(t, r, http.StatusUnprocessableEntity, "validation_failed")
	wantError(t, a.do(t, "POST", "/api/suggest", a.Alice, map[string]any{"text": "x", "hint": 1}, nil), http.StatusBadRequest, "bad_request")
}

func TestSuggestCountsCodePoints(t *testing.T) {
	var got atomic.Value
	a := newTestAPI(t, func(o *Options) {
		o.Suggester = suggestFunc(func(_ context.Context, text string) suggest.Result {
			got.Store(text)
			return suggest.Result{Fields: map[string]any{}, Source: suggest.SourceOffline}
		})
	})
	wantStatus(t, a.do(t, "POST", "/api/suggest", a.Alice, map[string]any{"text": "  " + strings.Repeat("😀", 2000) + "  "}, nil), http.StatusOK)
	if s, _ := got.Load().(string); s != strings.Repeat("😀", 2000) {
		t.Errorf("suggester got %d bytes, want the trimmed text", len(s))
	}
	r := a.do(t, "POST", "/api/suggest", a.Alice, map[string]any{"text": strings.Repeat("😀", 2001)}, nil)
	wantError(t, r, http.StatusUnprocessableEntity, "validation_failed")
	if f := r.errorFields(t)["text"]; f != "too_long" {
		t.Errorf("fields.text = %v, want too_long", f)
	}
}

type suggestFunc func(context.Context, string) suggest.Result

func (f suggestFunc) Suggest(ctx context.Context, text string) suggest.Result { return f(ctx, text) }

func TestNewPanicsOnMissingDeps(t *testing.T) {
	var working Options
	newTestAPI(t, func(o *Options) { working = *o })
	cases := map[string]func(*Options){
		"Service":   func(o *Options) { o.Service = nil },
		"Catalog":   func(o *Options) { o.Catalog = nil },
		"Verifier":  func(o *Options) { o.Verifier = nil },
		"Suggester": func(o *Options) { o.Suggester = nil },
	}
	for name, breakIt := range cases {
		t.Run(name, func(t *testing.T) {
			captured := working
			breakIt(&captured)
			defer func() {
				rec := recover()
				if rec == nil {
					t.Fatalf("New did not panic without %s", name)
				}
				if msg, _ := rec.(string); !strings.Contains(msg, name) {
					t.Errorf("panic %v does not name %s", rec, name)
				}
			}()
			New(captured)
		})
	}
}

func TestRoutesMatchServer(t *testing.T) {
	a := newTestAPI(t)
	for _, rt := range Routes() {
		path := strings.ReplaceAll(rt.Path, "{id}", "nope")
		r := a.do(t, rt.Method, path, "", nil, nil)
		switch {
		case rt.Auth && r.Status != http.StatusUnauthorized:
			t.Errorf("%s %s without token: status %d, want 401", rt.Method, rt.Path, r.Status)
		case !rt.Auth && r.Status == http.StatusUnauthorized:
			t.Errorf("%s %s needs no token but got 401", rt.Method, rt.Path)
		}
	}
}

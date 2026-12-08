// Package jirafake is an in-process stand-in for the Jira Service Management
// REST API, used by tests and the local demo server.
package jirafake

import (
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
)

// Call is one recorded API request. Headers are deliberately not recorded, so
// credentials never show up here.
type Call struct {
	Method string `json:"method"`
	Path   string `json:"path"`
	Body   string `json:"body"`
}

type failRule struct {
	prefix string
	status int
	times  int
}

type issue struct {
	requestTypeID string
}

// Fake is an http.Handler that mimics the parts of Jira SM the client uses.
type Fake struct {
	email, token string

	mu     sync.Mutex
	calls  []Call
	fails  []failRule
	issues map[string]issue
	next   int
}

// New returns a Fake that accepts basic auth with the given email and token.
func New(email, token string) *Fake {
	f := &Fake{email: email, token: token}
	f.Reset()
	return f
}

// Calls returns a copy of the recorded API calls, oldest first.
func (f *Fake) Calls() []Call {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]Call{}, f.calls...)
}

// FailNext makes the next `times` calls whose path starts with pathPrefix
// answer with status and a Jira-style error body.
func (f *Fake) FailNext(pathPrefix string, status, times int) {
	if times <= 0 {
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.fails = append(f.fails, failRule{pathPrefix, status, times})
}

// Reset clears recorded calls, injected failures, issues and the key counter.
func (f *Fake) Reset() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = nil
	f.fails = nil
	f.issues = map[string]issue{}
	f.next = 0
}

var transitions = []map[string]string{
	{"id": "11", "name": "Start progress"},
	{"id": "21", "name": "Resolve"},
	{"id": "31", "name": "Decline"},
	{"id": "41", "name": "Cancel"},
}

const apiPrefix = "/rest/servicedeskapi/request"

func (f *Fake) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if strings.HasPrefix(r.URL.Path, "/__fake/") {
		f.serveHook(w, r)
		return
	}

	raw, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	f.record(Call{Method: r.Method, Path: r.URL.Path, Body: string(raw)})

	if status, ok := f.takeFailure(r.URL.Path); ok {
		writeError(w, status, "Injected failure")
		return
	}
	if !f.authorized(r) {
		writeError(w, http.StatusUnauthorized, "Client must be authenticated to access this resource.")
		return
	}
	if r.Method == http.MethodPost && !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		writeError(w, http.StatusUnsupportedMediaType, "Content-Type must be application/json")
		return
	}

	switch {
	case r.URL.Path == apiPrefix && r.Method == http.MethodPost:
		f.create(w, raw)
	case strings.HasPrefix(r.URL.Path, apiPrefix+"/"):
		rest := strings.TrimPrefix(r.URL.Path, apiPrefix+"/")
		key, action, ok := strings.Cut(rest, "/")
		switch {
		case ok && action == "comment" && r.Method == http.MethodPost:
			f.comment(w, key, raw)
		case ok && action == "transition" && r.Method == http.MethodGet:
			f.listTransitions(w, key)
		case ok && action == "transition" && r.Method == http.MethodPost:
			f.transition(w, key, raw)
		default:
			writeError(w, http.StatusNotFound, "Not found")
		}
	default:
		writeError(w, http.StatusNotFound, "Not found")
	}
}

func (f *Fake) serveHook(w http.ResponseWriter, r *http.Request) {
	switch {
	case r.URL.Path == "/__fake/calls" && r.Method == http.MethodGet:
		writeJSON(w, http.StatusOK, f.Calls())
	case r.URL.Path == "/__fake/reset" && r.Method == http.MethodPost:
		f.Reset()
		w.WriteHeader(http.StatusNoContent)
	case r.URL.Path == "/__fake/fail" && r.Method == http.MethodPost:
		var in struct {
			PathPrefix string `json:"pathPrefix"`
			Status     int    `json:"status"`
			Times      int    `json:"times"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(&in); err != nil || in.Status < 100 || in.Status > 599 {
			writeError(w, http.StatusBadRequest, "body must be {\"pathPrefix\":string,\"status\":100-599,\"times\":int}")
			return
		}
		f.FailNext(in.PathPrefix, in.Status, in.Times)
		w.WriteHeader(http.StatusNoContent)
	default:
		writeError(w, http.StatusNotFound, "Unknown fake hook")
	}
}

func (f *Fake) record(c Call) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, c)
}

func (f *Fake) takeFailure(path string) (int, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i := range f.fails {
		rule := &f.fails[i]
		if rule.times > 0 && strings.HasPrefix(path, rule.prefix) {
			rule.times--
			return rule.status, true
		}
	}
	return 0, false
}

func (f *Fake) authorized(r *http.Request) bool {
	email, token, ok := r.BasicAuth()
	if !ok {
		return false
	}
	okEmail := subtle.ConstantTimeCompare([]byte(email), []byte(f.email))
	okToken := subtle.ConstantTimeCompare([]byte(token), []byte(f.token))
	return okEmail&okToken == 1
}

func (f *Fake) create(w http.ResponseWriter, raw []byte) {
	var in struct {
		ServiceDeskID      string `json:"serviceDeskId"`
		RequestTypeID      string `json:"requestTypeId"`
		RequestFieldValues struct {
			Summary string `json:"summary"`
		} `json:"requestFieldValues"`
	}
	if err := json.Unmarshal(raw, &in); err != nil {
		writeError(w, http.StatusBadRequest, "Request body is not valid JSON")
		return
	}
	switch {
	case in.ServiceDeskID == "":
		writeError(w, http.StatusBadRequest, "Field 'serviceDeskId' is required")
		return
	case in.RequestTypeID == "":
		writeError(w, http.StatusBadRequest, "Field 'requestTypeId' is required")
		return
	case in.RequestFieldValues.Summary == "":
		writeError(w, http.StatusBadRequest, "Field 'summary' is required")
		return
	}

	f.mu.Lock()
	f.next++
	key := fmt.Sprintf("NW-%d", f.next)
	f.issues[key] = issue{requestTypeID: in.RequestTypeID}
	f.mu.Unlock()

	writeJSON(w, http.StatusCreated, map[string]any{
		"issueId":       "10001",
		"issueKey":      key,
		"requestTypeId": in.RequestTypeID,
		"serviceDeskId": in.ServiceDeskID,
		"currentStatus": map[string]string{"status": "Waiting for support"},
		"_links":        map[string]string{"web": "/servicedesk/customer/portal/1/" + key},
	})
}

func (f *Fake) known(key string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	_, ok := f.issues[key]
	return ok
}

func (f *Fake) comment(w http.ResponseWriter, key string, raw []byte) {
	if !f.known(key) {
		writeError(w, http.StatusNotFound, "Issue does not exist or you do not have permission to see it.")
		return
	}
	var in struct {
		Body   *string `json:"body"`
		Public *bool   `json:"public"`
	}
	if err := json.Unmarshal(raw, &in); err != nil || in.Body == nil || *in.Body == "" {
		writeError(w, http.StatusBadRequest, "Field 'body' is required")
		return
	}
	if in.Public == nil {
		writeError(w, http.StatusBadRequest, "Field 'public' is required")
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{
		"id":     "1",
		"body":   *in.Body,
		"public": *in.Public,
	})
}

func (f *Fake) listTransitions(w http.ResponseWriter, key string) {
	if !f.known(key) {
		writeError(w, http.StatusNotFound, "Issue does not exist or you do not have permission to see it.")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"_expands":   []string{},
		"size":       len(transitions),
		"start":      0,
		"limit":      50,
		"isLastPage": true,
		"values":     transitions,
	})
}

func (f *Fake) transition(w http.ResponseWriter, key string, raw []byte) {
	if !f.known(key) {
		writeError(w, http.StatusNotFound, "Issue does not exist or you do not have permission to see it.")
		return
	}
	var in struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(raw, &in); err != nil || in.ID == "" {
		writeError(w, http.StatusBadRequest, "Field 'id' is required")
		return
	}
	for _, t := range transitions {
		if t["id"] == in.ID {
			w.WriteHeader(http.StatusNoContent)
			return
		}
	}
	writeError(w, http.StatusBadRequest, "Transition id "+in.ID+" is not valid for this request")
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"errorMessage": msg})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

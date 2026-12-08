// Package rundeckfake is an in-process stand-in for the Rundeck REST API, used
// by tests and the local demo server.
package rundeckfake

import (
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
)

// Call is one recorded API request. Headers are deliberately not recorded, so
// the token never shows up here.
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

type execution struct {
	jobID string
	reads int
}

const defaultOutcome = "succeeded"

// Fake is an http.Handler that mimics the parts of Rundeck the client uses.
type Fake struct {
	token      string
	apiVersion int

	mu            sync.Mutex
	calls         []Call
	fails         []failRule
	outcomes      map[string]string
	pollsUntilEnd int
	executions    map[int]*execution
	next          int
}

// New returns a Fake that accepts the given token and serves /api/{apiVersion}.
func New(token string, apiVersion int) *Fake {
	f := &Fake{token: token, apiVersion: apiVersion}
	f.Reset()
	return f
}

// SetOutcome sets the final status executions of jobID reach once polling is
// done. The default is "succeeded".
func (f *Fake) SetOutcome(jobID, status string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.outcomes[jobID] = status
}

// SetPollsUntilDone sets how many status reads answer "running" before an
// execution reports its outcome. The default is 1.
func (f *Fake) SetPollsUntilDone(n int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.pollsUntilEnd = max(n, 0)
}

// Calls returns a copy of the recorded API calls, oldest first.
func (f *Fake) Calls() []Call {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]Call{}, f.calls...)
}

// FailNext makes the next `times` calls whose path starts with pathPrefix
// answer with status and a Rundeck-style error body.
func (f *Fake) FailNext(pathPrefix string, status, times int) {
	if times <= 0 {
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.fails = append(f.fails, failRule{pathPrefix, status, times})
}

// Reset clears recorded calls, injected failures, outcomes, executions, the id
// counter and the poll count.
func (f *Fake) Reset() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = nil
	f.fails = nil
	f.outcomes = map[string]string{}
	f.pollsUntilEnd = 1
	f.executions = map[int]*execution{}
	f.next = 0
}

func (f *Fake) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if strings.HasPrefix(r.URL.Path, "/__fake/") {
		f.serveHook(w, r)
		return
	}

	raw, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	f.record(Call{Method: r.Method, Path: r.URL.Path, Body: string(raw)})

	if status, ok := f.takeFailure(r.URL.Path); ok {
		f.writeError(w, status, "api.error.injected", "Injected failure")
		return
	}
	if subtle.ConstantTimeCompare([]byte(r.Header.Get("X-Rundeck-Auth-Token")), []byte(f.token)) != 1 {
		f.writeError(w, http.StatusForbidden, "api.error.item.unauthorized", "Unauthorized: invalid or missing API token")
		return
	}

	versionPrefix := fmt.Sprintf("/api/%d/", f.apiVersion)
	// Route on the escaped path: a job id containing "/" arrives as %2F and
	// must not split into extra segments.
	escaped, ok := strings.CutPrefix(r.URL.EscapedPath(), versionPrefix)
	if !ok {
		if strings.HasPrefix(r.URL.Path, "/api/") {
			f.writeError(w, http.StatusBadRequest, "api.error.api-version.unsupported",
				fmt.Sprintf("Unsupported API Version in request path. This server supports version %d.", f.apiVersion))
			return
		}
		f.writeError(w, http.StatusNotFound, "api.error.item.doesnotexist", "Not found")
		return
	}
	parts := strings.Split(escaped, "/")
	switch {
	case len(parts) == 3 && parts[0] == "job" && parts[2] == "run" && r.Method == http.MethodPost:
		f.run(w, r, parts[1], raw)
	case len(parts) == 2 && parts[0] == "execution" && r.Method == http.MethodGet:
		f.status(w, parts[1])
	default:
		f.writeError(w, http.StatusNotFound, "api.error.item.doesnotexist", "Not found")
	}
}

func (f *Fake) run(w http.ResponseWriter, r *http.Request, escapedJobID string, raw []byte) {
	if !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		f.writeError(w, http.StatusUnsupportedMediaType, "api.error.invalid.request", "Content-Type must be application/json")
		return
	}
	jobID, err := url.PathUnescape(escapedJobID)
	if err != nil || jobID == "" {
		f.writeError(w, http.StatusBadRequest, "api.error.invalid.request", "Invalid job id")
		return
	}
	var in struct {
		Options map[string]string `json:"options"`
	}
	if err := json.Unmarshal(raw, &in); err != nil {
		f.writeError(w, http.StatusBadRequest, "api.error.invalid.request", "Request body is not valid JSON")
		return
	}

	f.mu.Lock()
	f.next++
	id := f.next
	f.executions[id] = &execution{jobID: jobID}
	f.mu.Unlock()

	var args []string
	for _, k := range slices.Sorted(maps.Keys(in.Options)) {
		args = append(args, "-"+k+" "+in.Options[k])
	}
	href := fmt.Sprintf("/api/%d/execution/%d", f.apiVersion, id)
	writeJSON(w, http.StatusOK, map[string]any{
		"id":        id,
		"href":      href,
		"permalink": fmt.Sprintf("/project/demo/execution/show/%d", id),
		"status":    "running",
		"job":       map[string]string{"id": jobID},
		"argstring": strings.Join(args, " "),
	})
}

func (f *Fake) status(w http.ResponseWriter, idText string) {
	id, err := strconv.Atoi(idText)
	f.mu.Lock()
	ex, ok := f.executions[id]
	if err != nil || !ok {
		f.mu.Unlock()
		f.writeError(w, http.StatusNotFound, "api.error.item.doesnotexist", "Execution "+idText+" does not exist")
		return
	}
	status := "running"
	if ex.reads >= f.pollsUntilEnd {
		status = defaultOutcome
		if o, ok := f.outcomes[ex.jobID]; ok {
			status = o
		}
	}
	ex.reads++
	jobID := ex.jobID
	f.mu.Unlock()

	writeJSON(w, http.StatusOK, map[string]any{
		"id":     id,
		"href":   fmt.Sprintf("/api/%d/execution/%d", f.apiVersion, id),
		"status": status,
		"job":    map[string]string{"id": jobID},
	})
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
		if err := json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(&in); err != nil ||
			in.Status < 100 || in.Status > 599 || in.Times <= 0 {
			f.writeError(w, http.StatusBadRequest, "api.error.invalid.request",
				"body must be {\"pathPrefix\":string,\"status\":100-599,\"times\":int greater than 0}")
			return
		}
		f.FailNext(in.PathPrefix, in.Status, in.Times)
		w.WriteHeader(http.StatusNoContent)
	case r.URL.Path == "/__fake/outcome" && r.Method == http.MethodPost:
		var in struct {
			JobID  string `json:"jobId"`
			Status string `json:"status"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(&in); err != nil || in.JobID == "" || in.Status == "" {
			f.writeError(w, http.StatusBadRequest, "api.error.invalid.request", "body must be {\"jobId\":string,\"status\":string}")
			return
		}
		f.SetOutcome(in.JobID, in.Status)
		w.WriteHeader(http.StatusNoContent)
	default:
		f.writeError(w, http.StatusNotFound, "api.error.item.doesnotexist", "Unknown fake hook")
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

func (f *Fake) writeError(w http.ResponseWriter, status int, code, msg string) {
	writeJSON(w, status, map[string]any{
		"error":      true,
		"apiversion": f.apiVersion,
		"errorCode":  code,
		"message":    msg,
	})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

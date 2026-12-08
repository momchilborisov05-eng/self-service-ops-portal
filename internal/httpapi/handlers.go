package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/momchilborisov05-eng/self-service-ops-portal/internal/auth"
	"github.com/momchilborisov05-eng/self-service-ops-portal/internal/catalog"
	"github.com/momchilborisov05-eng/self-service-ops-portal/internal/requests"
)

const (
	headerIdempotencyKey = "Idempotency-Key"
	maxSuggestRunes      = 2000
	defaultAuditLimit    = 100
	maxAuditLimit        = 500
)

var idempotencyKeyPattern = regexp.MustCompile(`^[A-Za-z0-9_.:-]{1,128}$`)

// errEmptyBody is returned by decodeObject for a body with no JSON value.
var errEmptyBody = badRequest("The request body is empty.")

// decodeObject reads exactly one JSON object with only known fields into
// dst. Trailing data, any other JSON value and unknown fields are 400s; a
// body over the limit keeps its *http.MaxBytesError for a 413.
func decodeObject(r *http.Request, dst any) error {
	dec := json.NewDecoder(r.Body)
	var raw json.RawMessage
	if err := dec.Decode(&raw); err != nil {
		if errors.Is(err, io.EOF) {
			return errEmptyBody
		}
		return bodyError(err, "The request body is not valid JSON.")
	}
	var extra json.RawMessage
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		return bodyError(err, "The request body has data after the JSON object.")
	}
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || raw[0] != '{' {
		return badRequest("The request body must be a JSON object.")
	}
	strict := json.NewDecoder(bytes.NewReader(raw))
	strict.DisallowUnknownFields()
	if err := strict.Decode(dst); err != nil {
		return badRequest("The request body has an unknown field or a field of the wrong type.")
	}
	return nil
}

func bodyError(err error, reason string) error {
	var tooBig *http.MaxBytesError
	if errors.As(err, &tooBig) {
		return err
	}
	return badRequest(reason)
}

// principal is the signed-in user; the auth middleware put it there.
func principal(r *http.Request) (auth.Principal, error) {
	p, ok := auth.FromContext(r.Context())
	if !ok {
		return auth.Principal{}, errors.New("httpapi: no principal in context")
	}
	return p, nil
}

func (a *api) healthz(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, statusJSON{Status: "ok"})
}

func (a *api) readyz(w http.ResponseWriter, r *http.Request) {
	if a.ready != nil {
		if err := a.ready(r.Context()); err != nil {
			a.log.Warn("not ready", "error", err.Error(), "request_id", requestIDFrom(r.Context()))
			writeJSON(w, http.StatusServiceUnavailable, statusJSON{Status: "unavailable"})
			return
		}
	}
	writeJSON(w, http.StatusOK, statusJSON{Status: "ok"})
}

func (a *api) catalog(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, a.cat.Public())
}

func (a *api) suggest(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Text string `json:"text"`
	}
	if err := decodeObject(r, &body); err != nil {
		a.fail(w, r, err)
		return
	}
	text := strings.TrimSpace(body.Text)
	switch {
	case text == "":
		a.fail(w, r, &requests.ValidationError{Fields: catalog.FieldErrors{"text": catalog.ErrRequired}})
		return
	case utf8.RuneCountInString(text) > maxSuggestRunes:
		a.fail(w, r, &requests.ValidationError{Fields: catalog.FieldErrors{"text": catalog.ErrTooLong}})
		return
	}
	res := a.suggester.Suggest(r.Context(), text)
	if res.Fields == nil {
		res.Fields = map[string]any{}
	}
	writeJSON(w, http.StatusOK, res)
}

// idempotencyKey reads the optional Idempotency-Key header. A header that is
// present must hold exactly one value matching the pattern.
func idempotencyKey(r *http.Request) (string, error) {
	vals, ok := r.Header[headerIdempotencyKey]
	if !ok {
		return "", nil
	}
	if len(vals) != 1 {
		return "", badRequest("Send at most one Idempotency-Key header.")
	}
	if !idempotencyKeyPattern.MatchString(vals[0]) {
		return "", badRequest("The Idempotency-Key must be 1 to 128 characters from A-Z a-z 0-9 _ . : -")
	}
	return vals[0], nil
}

func (a *api) createRequest(w http.ResponseWriter, r *http.Request) {
	p, err := principal(r)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	key, err := idempotencyKey(r)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	var body struct {
		CatalogItemID string         `json:"catalogItemId"`
		Fields        map[string]any `json:"fields"`
	}
	if err := decodeObject(r, &body); err != nil {
		a.fail(w, r, err)
		return
	}
	if body.Fields == nil {
		body.Fields = map[string]any{}
	}
	req, created, err := a.svc.Submit(r.Context(), p, body.CatalogItemID, body.Fields, key)
	if err != nil {
		// Never a 201: the request may be stored, but its processing failed.
		attrs := []any{"created", created}
		if req.ID != "" {
			attrs = append(attrs, "request", req.ID)
		}
		a.fail(w, r, err, attrs...)
		return
	}
	if !created {
		w.Header().Set("Idempotent-Replayed", "true")
		writeJSON(w, http.StatusOK, toRequestJSON(req))
		return
	}
	w.Header().Set("Location", "/api/requests/"+req.ID)
	writeJSON(w, http.StatusCreated, toRequestJSON(req))
}

func (a *api) listRequests(w http.ResponseWriter, r *http.Request) {
	p, err := principal(r)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	mine := false
	if vals, ok := r.URL.Query()["mine"]; ok {
		switch {
		case len(vals) != 1:
			a.fail(w, r, badRequest("Send the mine parameter at most once."))
			return
		case vals[0] == "true":
			mine = true
		case vals[0] == "false":
		default:
			a.fail(w, r, badRequest("The mine parameter must be true or false."))
			return
		}
	}
	var list []requests.Request
	if mine {
		list, err = a.svc.ListMine(r.Context(), p)
	} else {
		list, err = a.svc.ListAll(r.Context(), p)
	}
	if err != nil {
		a.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, itemsJSON[requestJSON]{Items: toRequestsJSON(list)})
}

func (a *api) getRequest(w http.ResponseWriter, r *http.Request) {
	p, err := principal(r)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	req, events, err := a.svc.Get(r.Context(), p, r.PathValue("id"))
	if err != nil {
		a.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, requestDetailJSON{Request: toRequestJSON(req), Events: toEventsJSON(events)})
}

func (a *api) approvals(w http.ResponseWriter, r *http.Request) {
	p, err := principal(r)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	list, err := a.svc.Approvals(r.Context(), p)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, itemsJSON[requestJSON]{Items: toRequestsJSON(list)})
}

type actionFunc func(ctx context.Context, p auth.Principal, id, comment string) (requests.Request, error)

func (a *api) approve(w http.ResponseWriter, r *http.Request) { a.action(w, r, a.svc.Approve) }
func (a *api) reject(w http.ResponseWriter, r *http.Request)  { a.action(w, r, a.svc.Reject) }
func (a *api) cancel(w http.ResponseWriter, r *http.Request)  { a.action(w, r, a.svc.Cancel) }

// action runs approve, reject or cancel. An empty body means no comment.
func (a *api) action(w http.ResponseWriter, r *http.Request, do actionFunc) {
	p, err := principal(r)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	var body struct {
		Comment string `json:"comment"`
	}
	if err := decodeObject(r, &body); err != nil && !errors.Is(err, errEmptyBody) {
		a.fail(w, r, err)
		return
	}
	req, err := do(r.Context(), p, r.PathValue("id"), body.Comment)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, toRequestJSON(req))
}

// auditLimit reads ?limit=: absent or empty is 100, a positive integer too
// large for an int is clamped like any value above 500 (by the service).
func auditLimit(r *http.Request) (int, error) {
	vals, ok := r.URL.Query()["limit"]
	if !ok {
		return defaultAuditLimit, nil
	}
	if len(vals) != 1 {
		return 0, badRequest("Send the limit parameter at most once.")
	}
	s := vals[0]
	if s == "" {
		return defaultAuditLimit, nil
	}
	n, err := strconv.Atoi(s)
	if err != nil {
		var ne *strconv.NumError
		if errors.As(err, &ne) && errors.Is(ne.Err, strconv.ErrRange) && !strings.HasPrefix(s, "-") {
			return maxAuditLimit, nil
		}
		return 0, badRequest("The limit parameter must be a whole number from 1.")
	}
	if n < 1 {
		return 0, badRequest("The limit parameter must be a whole number from 1.")
	}
	return n, nil
}

func (a *api) audit(w http.ResponseWriter, r *http.Request) {
	p, err := principal(r)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	limit, err := auditLimit(r)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	events, err := a.svc.Audit(r.Context(), p, limit)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	all, err := a.svc.ListAll(r.Context(), p)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	titles := make(map[string]string, len(all))
	for _, req := range all {
		titles[req.ID] = req.Title
	}
	items := toEventsJSON(events)
	for i := range items {
		items[i].RequestTitle = titles[items[i].RequestID]
	}
	writeJSON(w, http.StatusOK, itemsJSON[eventJSON]{Items: items})
}

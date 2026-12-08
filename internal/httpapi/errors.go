package httpapi

import (
	"encoding/json"
	"errors"
	"net/http"
	"slices"

	"github.com/momchilborisov05-eng/self-service-ops-portal/internal/catalog"
	"github.com/momchilborisov05-eng/self-service-ops-portal/internal/policy"
	"github.com/momchilborisov05-eng/self-service-ops-portal/internal/requests"
)

// Error codes of the error body.
const (
	codeBadRequest       = "bad_request"
	codeUnauthorized     = "unauthorized"
	codeForbidden        = "forbidden"
	codeSelfApproval     = "self_approval"
	codeNotFound         = "not_found"
	codeMethodNotAllowed = "method_not_allowed"
	codeConflict         = "conflict"
	codePayloadTooLarge  = "payload_too_large"
	codeValidationFailed = "validation_failed"
	codeInternal         = "internal"
)

// messages holds the one fixed message per code. Internal error text never
// reaches the client.
var messages = map[string]string{
	codeBadRequest:       "The request is malformed.",
	codeUnauthorized:     "A valid bearer token is required.",
	codeForbidden:        "You are not allowed to do this.",
	codeSelfApproval:     "You cannot approve your own request.",
	codeNotFound:         "Not found.",
	codeMethodNotAllowed: "This method is not allowed on this path.",
	codeConflict:         "The request is not in a status that allows this action.",
	codePayloadTooLarge:  "The request body is larger than 64 KB.",
	codeValidationFailed: "Some fields are not valid.",
	codeInternal:         "Something went wrong on our side.",
}

// errorCodes lists every error code the API uses, sorted.
func errorCodes() []string {
	out := make([]string, 0, len(messages))
	for c := range messages {
		out = append(out, c)
	}
	slices.Sort(out)
	return out
}

type errorDetail struct {
	Code    string              `json:"code"`
	Message string              `json:"message"`
	Fields  catalog.FieldErrors `json:"fields,omitempty"`
}

type errorBody struct {
	Error errorDetail `json:"error"`
}

// badRequestError is a 400 with a short reason the handler chose itself.
type badRequestError struct{ reason string }

func (e *badRequestError) Error() string { return e.reason }

func badRequest(reason string) error { return &badRequestError{reason: reason} }

// writeJSON writes v as a JSON response with the given status.
func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v) // the client went away; nothing to do
}

// writeError writes the error body for code with its fixed message.
func writeError(w http.ResponseWriter, status int, code string, fields catalog.FieldErrors) {
	writeErrorMessage(w, status, code, messages[code], fields)
}

func writeErrorMessage(w http.ResponseWriter, status int, code, message string, fields catalog.FieldErrors) {
	writeJSON(w, status, errorBody{Error: errorDetail{Code: code, Message: message, Fields: fields}})
}

// fail maps err to its error response. A 500 is logged with the error and
// attrs; a typed error is logged only when attrs are given.
func (a *api) fail(w http.ResponseWriter, r *http.Request, err error, attrs ...any) {
	var (
		verr   *requests.ValidationError
		bad    *badRequestError
		tooBig *http.MaxBytesError
	)
	status, code := http.StatusInternalServerError, codeInternal
	switch {
	case errors.As(err, &verr):
		writeError(w, http.StatusUnprocessableEntity, codeValidationFailed, verr.Fields)
		status, code = http.StatusUnprocessableEntity, codeValidationFailed
	case errors.As(err, &bad):
		writeErrorMessage(w, http.StatusBadRequest, codeBadRequest, bad.reason, nil)
		status, code = http.StatusBadRequest, codeBadRequest
	case errors.As(err, &tooBig):
		status, code = http.StatusRequestEntityTooLarge, codePayloadTooLarge
	case errors.Is(err, requests.ErrNotFound):
		status, code = http.StatusNotFound, codeNotFound
	case errors.Is(err, policy.ErrSelfApproval):
		status, code = http.StatusForbidden, codeSelfApproval
	case errors.Is(err, policy.ErrForbidden):
		status, code = http.StatusForbidden, codeForbidden
	case errors.Is(err, requests.ErrConflict):
		status, code = http.StatusConflict, codeConflict
	}
	if code != codeValidationFailed && code != codeBadRequest {
		writeError(w, status, code, nil)
	}

	base := []any{"error", err.Error(), "status", status, "request_id", requestIDFrom(r.Context()), "method", r.Method, "path", r.URL.Path}
	switch {
	case status == http.StatusInternalServerError:
		a.log.Error("request failed", append(base, attrs...)...)
	case len(attrs) > 0:
		a.log.Warn("request failed", append(base, attrs...)...)
	}
}

// Package jira is a small client for the Jira Service Management REST API.
package jira

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/momchilborisov05-eng/self-service-ops-portal/internal/httpx"
)

// permanentError is a comparable sentinel error that sending the same call
// again cannot fix.
type permanentError string

func (e permanentError) Error() string { return string(e) }

// Permanent reports true: a retry gets the same answer.
func (permanentError) Permanent() bool { return true }

// ErrTransitionNotFound is wrapped by Transition when the request has no
// transition with the given name. It is permanent.
var ErrTransitionNotFound error = permanentError("jira: transition not found")

// APIError is a non-2xx answer from Jira.
type APIError struct {
	StatusCode int
	Message    string
}

func (e *APIError) Error() string {
	if e.Message == "" {
		return fmt.Sprintf("jira: status %d", e.StatusCode)
	}
	return fmt.Sprintf("jira: status %d: %s", e.StatusCode, e.Message)
}

// Permanent reports whether sending the same call again cannot succeed: true
// for 400 (Jira rejected the call itself) and 404 (the request or ticket is
// gone). Everything else, 401 and 403 included, may recover later, for
// example after a token is rotated.
func (e *APIError) Permanent() bool {
	return e.StatusCode == http.StatusBadRequest || e.StatusCode == http.StatusNotFound
}

// Config configures a Client. Retry's Idempotent field is ignored: the client
// sets it per call.
type Config struct {
	BaseURL       string
	Email         string
	APIToken      string
	ServiceDeskID string
	HTTPClient    *http.Client
	Retry         httpx.Retry
}

// Client talks to one service desk.
type Client struct {
	baseURL       string
	authHeader    string
	serviceDeskID string
	http          *http.Client
	retry         httpx.Retry
}

const maxResponseBytes = 1 << 20

// New validates cfg and builds a Client.
func New(cfg Config) (*Client, error) {
	for name, v := range map[string]string{
		"BaseURL": cfg.BaseURL, "Email": cfg.Email, "APIToken": cfg.APIToken, "ServiceDeskID": cfg.ServiceDeskID,
	} {
		if strings.TrimSpace(v) == "" {
			return nil, fmt.Errorf("jira: %s is required", name)
		}
	}
	hc := cfg.HTTPClient
	if hc == nil {
		hc = &http.Client{Timeout: 15 * time.Second}
	}
	retry := cfg.Retry
	if retry.Attempts == 0 {
		retry = httpx.Retry{Attempts: 3, BaseDelay: 200 * time.Millisecond, MaxDelay: 2 * time.Second}
	}
	return &Client{
		baseURL:       strings.TrimRight(cfg.BaseURL, "/"),
		authHeader:    "Basic " + base64.StdEncoding.EncodeToString([]byte(cfg.Email+":"+cfg.APIToken)),
		serviceDeskID: cfg.ServiceDeskID,
		http:          hc,
		retry:         retry,
	}, nil
}

// CreateTicket creates a customer request and returns its issue key.
func (c *Client) CreateTicket(ctx context.Context, requestTypeID, summary, description string) (string, error) {
	type fieldValues struct {
		Summary     string `json:"summary"`
		Description string `json:"description"`
	}
	body := struct {
		ServiceDeskID      string      `json:"serviceDeskId"`
		RequestTypeID      string      `json:"requestTypeId"`
		RequestFieldValues fieldValues `json:"requestFieldValues"`
	}{c.serviceDeskID, requestTypeID, fieldValues{summary, description}}
	var out struct {
		IssueKey string `json:"issueKey"`
	}
	if err := c.call(ctx, http.MethodPost, "/rest/servicedeskapi/request", body, false, &out); err != nil {
		return "", err
	}
	if out.IssueKey == "" {
		return "", errors.New("jira: create response has no issueKey")
	}
	return out.IssueKey, nil
}

// Comment adds a public comment to the request.
func (c *Client) Comment(ctx context.Context, key, text string) error {
	body := struct {
		Body   string `json:"body"`
		Public bool   `json:"public"`
	}{text, true}
	return c.call(ctx, http.MethodPost, requestPath(key, "comment"), body, false, nil)
}

// Transition moves the request through the transition called name (compared
// case-insensitively). An unknown name returns an error wrapping
// ErrTransitionNotFound and sends nothing.
func (c *Client) Transition(ctx context.Context, key, name string) error {
	var list struct {
		Values []struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"values"`
	}
	if err := c.call(ctx, http.MethodGet, requestPath(key, "transition")+"?limit=50", nil, true, &list); err != nil {
		return err
	}
	var available []string
	for _, v := range list.Values {
		if strings.EqualFold(v.Name, name) {
			return c.call(ctx, http.MethodPost, requestPath(key, "transition"), map[string]string{"id": v.ID}, false, nil)
		}
		available = append(available, v.Name)
	}
	return fmt.Errorf("%w: %q for %s, available: [%s]", ErrTransitionNotFound, name, key, strings.Join(available, ", "))
}

func requestPath(key, suffix string) string {
	return "/rest/servicedeskapi/request/" + url.PathEscape(key) + "/" + suffix
}

// call sends one API call with retries and decodes a 2xx JSON answer into out
// (when out is not nil). Non-2xx answers become *APIError.
func (c *Client) call(ctx context.Context, method, path string, body any, idempotent bool, out any) error {
	var payload []byte
	if body != nil {
		var err error
		if payload, err = json.Marshal(body); err != nil {
			return fmt.Errorf("jira: encode request: %w", err)
		}
	}
	retry := c.retry
	retry.Idempotent = idempotent

	resp, err := httpx.Do(ctx, c.http, retry, func(ctx context.Context) (*http.Request, error) {
		var rd io.Reader
		if payload != nil {
			rd = bytes.NewReader(payload)
		}
		req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, rd)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Authorization", c.authHeader)
		req.Header.Set("Accept", "application/json")
		if payload != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		return req, nil
	})
	if err != nil {
		return fmt.Errorf("jira: %s %s: %w", method, path, err)
	}
	defer resp.Body.Close()

	data, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
	if err != nil {
		return fmt.Errorf("jira: read response: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return &APIError{StatusCode: resp.StatusCode, Message: errorMessage(data)}
	}
	if out != nil {
		if err := json.Unmarshal(data, out); err != nil {
			return fmt.Errorf("jira: decode response: %w", err)
		}
	}
	return nil
}

func errorMessage(data []byte) string {
	var e struct {
		ErrorMessage  string   `json:"errorMessage"`
		ErrorMessages []string `json:"errorMessages"`
	}
	if json.Unmarshal(data, &e) == nil {
		if e.ErrorMessage != "" {
			return e.ErrorMessage
		}
		if len(e.ErrorMessages) > 0 {
			return strings.Join(e.ErrorMessages, "; ")
		}
	}
	return ""
}

// Package rundeck is a small client for the Rundeck REST API.
package rundeck

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/momchilborisov05-eng/self-service-ops-portal/internal/httpx"
)

// DefaultAPIVersion is used when Config.APIVersion is 0.
const DefaultAPIVersion = 60

// APIError is a non-2xx answer from Rundeck.
type APIError struct {
	StatusCode int
	ErrorCode  string
	Message    string
}

func (e *APIError) Error() string {
	switch {
	case e.ErrorCode != "" && e.Message != "":
		return fmt.Sprintf("rundeck: status %d: %s: %s", e.StatusCode, e.ErrorCode, e.Message)
	case e.Message != "":
		return fmt.Sprintf("rundeck: status %d: %s", e.StatusCode, e.Message)
	case e.ErrorCode != "":
		return fmt.Sprintf("rundeck: status %d: %s", e.StatusCode, e.ErrorCode)
	}
	return fmt.Sprintf("rundeck: status %d", e.StatusCode)
}

// Config configures a Client. APIVersion 0 means DefaultAPIVersion. Retry's
// Idempotent field is ignored: the client sets it per call.
type Config struct {
	BaseURL    string
	Token      string
	APIVersion int
	HTTPClient *http.Client
	Retry      httpx.Retry
}

// Client talks to one Rundeck server.
type Client struct {
	baseURL    string
	token      string
	apiVersion int
	http       *http.Client
	retry      httpx.Retry
}

const maxResponseBytes = 1 << 20

// New validates cfg and builds a Client.
func New(cfg Config) (*Client, error) {
	for name, v := range map[string]string{"BaseURL": cfg.BaseURL, "Token": cfg.Token} {
		if strings.TrimSpace(v) == "" {
			return nil, fmt.Errorf("rundeck: %s is required", name)
		}
	}
	if cfg.APIVersion < 0 {
		return nil, fmt.Errorf("rundeck: APIVersion must not be negative")
	}
	version := cfg.APIVersion
	if version == 0 {
		version = DefaultAPIVersion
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
		baseURL:    strings.TrimRight(cfg.BaseURL, "/"),
		token:      cfg.Token,
		apiVersion: version,
		http:       hc,
		retry:      retry,
	}, nil
}

// RunJob starts the job with the given options and returns the execution id as
// a decimal string. The call is not idempotent: it is retried only on 429, 503
// and refused connections, never on 500 or timeouts, so a slow Rundeck cannot
// start the same job twice.
func (c *Client) RunJob(ctx context.Context, jobID string, options map[string]string) (string, error) {
	if options == nil {
		options = map[string]string{}
	}
	body := struct {
		Options map[string]string `json:"options"`
	}{options}
	var out struct {
		ID json.Number `json:"id"`
	}
	path := fmt.Sprintf("/api/%d/job/%s/run", c.apiVersion, url.PathEscape(jobID))
	if err := c.call(ctx, http.MethodPost, path, body, false, &out); err != nil {
		return "", err
	}
	if out.ID == "" {
		return "", fmt.Errorf("rundeck: run response has no id")
	}
	return out.ID.String(), nil
}

// ExecutionStatus returns the raw Rundeck status of an execution, for example
// "running", "succeeded", "failed", "aborted", "timedout" or "scheduled".
func (c *Client) ExecutionStatus(ctx context.Context, execID string) (string, error) {
	var out struct {
		Status string `json:"status"`
	}
	path := fmt.Sprintf("/api/%d/execution/%s", c.apiVersion, url.PathEscape(execID))
	if err := c.call(ctx, http.MethodGet, path, nil, true, &out); err != nil {
		return "", err
	}
	if out.Status == "" {
		return "", fmt.Errorf("rundeck: execution response has no status")
	}
	return out.Status, nil
}

// call sends one API call with retries and decodes a 2xx JSON answer into out.
// Non-2xx answers become *APIError. The token is only ever put in the request
// header, never in errors or logs.
func (c *Client) call(ctx context.Context, method, path string, body any, idempotent bool, out any) error {
	var payload []byte
	if body != nil {
		var err error
		if payload, err = json.Marshal(body); err != nil {
			return fmt.Errorf("rundeck: encode request: %w", err)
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
		req.Header.Set("X-Rundeck-Auth-Token", c.token)
		req.Header.Set("Accept", "application/json")
		if payload != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		return req, nil
	})
	if err != nil {
		return fmt.Errorf("rundeck: %s %s: %w", method, path, err)
	}
	defer resp.Body.Close()

	data, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
	if err != nil {
		return fmt.Errorf("rundeck: read response: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		apiErr := &APIError{StatusCode: resp.StatusCode}
		var e struct {
			ErrorCode string `json:"errorCode"`
			Message   string `json:"message"`
		}
		if json.Unmarshal(data, &e) == nil {
			apiErr.ErrorCode, apiErr.Message = e.ErrorCode, e.Message
		}
		return apiErr
	}
	if out != nil {
		if err := json.Unmarshal(data, out); err != nil {
			return fmt.Errorf("rundeck: decode response: %w", err)
		}
	}
	return nil
}

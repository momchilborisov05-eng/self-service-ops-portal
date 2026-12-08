// Package smoke runs a short end-to-end check against a running portal with
// the Jira fake behind it, such as the dev stack.
package smoke

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Defaults for Config.
const (
	DefaultTimeout     = 60 * time.Second
	DefaultHTTPTimeout = 10 * time.Second

	pollEvery    = 200 * time.Millisecond
	maxBodyBytes = 1 << 20
	maxQuoted    = 200
)

// Config says where the portal and the Jira fake are and who calls them.
// RequesterToken must not be in the approver group; ApproverToken must be.
// Timeout bounds each wait (zero or less means DefaultTimeout); a nil
// HTTPClient means a client with DefaultHTTPTimeout.
type Config struct {
	APIBase, JiraFakeBase, RequesterToken, ApproverToken string
	Timeout                                              time.Duration
	HTTPClient                                           *http.Client
}

// Run runs the three scenarios in order and stops at the first failure.
// Errors start with "scenario N: " and never contain a token.
//
//  1. The requester restarts a staging service: it auto-approves, succeeds,
//     and the Jira fake has seen the ticket created and commented on.
//  2. The requester restarts a production service: it waits for approval,
//     the requester's own approval is refused with 403 (self_approval or
//     forbidden), the
//     approver's is accepted, and the request succeeds.
//  3. Listing requests without a token is 401.
func Run(ctx context.Context, cfg Config) error {
	for _, f := range []struct{ name, value string }{
		{"APIBase", cfg.APIBase}, {"JiraFakeBase", cfg.JiraFakeBase},
		{"RequesterToken", cfg.RequesterToken}, {"ApproverToken", cfg.ApproverToken},
	} {
		if strings.TrimSpace(f.value) == "" {
			return fmt.Errorf("smoke: config: %s is empty", f.name)
		}
	}
	if cfg.Timeout <= 0 {
		cfg.Timeout = DefaultTimeout
	}
	if cfg.HTTPClient == nil {
		cfg.HTTPClient = &http.Client{Timeout: DefaultHTTPTimeout}
	}
	r := runner{cfg: cfg, api: strings.TrimRight(cfg.APIBase, "/"), jira: strings.TrimRight(cfg.JiraFakeBase, "/")}
	for i, scenario := range []func(context.Context) error{r.scenario1, r.scenario2, r.scenario3} {
		if err := scenario(ctx); err != nil {
			return fmt.Errorf("scenario %d: %w", i+1, err)
		}
	}
	return nil
}

// DevToken asks the dev issuer at idpBase for an access token for username.
// A nil hc means a client with DefaultHTTPTimeout.
func DevToken(ctx context.Context, hc *http.Client, idpBase, username string) (string, error) {
	if hc == nil {
		hc = &http.Client{Timeout: DefaultHTTPTimeout}
	}
	form := url.Values{"username": {username}}.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(idpBase, "/")+"/token", strings.NewReader(form))
	if err != nil {
		return "", fmt.Errorf("smoke: dev token: %w", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := hc.Do(req)
	if err != nil {
		return "", fmt.Errorf("smoke: dev token for %s: %w", username, err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, maxBodyBytes))
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("smoke: dev token for %s: status %d: %s", username, resp.StatusCode, quote(body))
	}
	var out struct {
		AccessToken string `json:"access_token"`
	}
	if err := json.Unmarshal(body, &out); err != nil || out.AccessToken == "" {
		return "", fmt.Errorf("smoke: dev token for %s: no access_token in the answer", username)
	}
	return out.AccessToken, nil
}

type runner struct {
	cfg       Config
	api, jira string
}

type request struct {
	ID     string `json:"id"`
	Status string `json:"status"`
	Jira   struct {
		Key string `json:"key"`
	} `json:"jira"`
}

func (r runner) scenario1(ctx context.Context) error {
	created, err := r.create(ctx, "search-indexer", "staging", "Smoke test: staging restart")
	if err != nil {
		return err
	}
	done, err := r.waitStatus(ctx, created.ID, "succeeded")
	if err != nil {
		return err
	}
	if done.Jira.Key == "" {
		return fmt.Errorf("request %s succeeded without a Jira key", done.ID)
	}
	return r.waitJiraCalls(ctx, done.Jira.Key)
}

func (r runner) scenario2(ctx context.Context) error {
	created, err := r.create(ctx, "checkout-api", "production", "Smoke test: production restart")
	if err != nil {
		return err
	}
	if created.Status != "pending_approval" {
		return fmt.Errorf("production restart %s is %s, want pending_approval", created.ID, created.Status)
	}
	approvePath := "/api/requests/" + url.PathEscape(created.ID) + "/approve"
	status, body, err := r.do(ctx, http.MethodPost, approvePath, r.cfg.RequesterToken, map[string]string{"comment": "Approving my own request"})
	if err != nil {
		return fmt.Errorf("self approval: %w", err)
	}
	var apiErr struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	_ = json.Unmarshal(body, &apiErr)
	// The requester may not decide her own request. The API answers
	// self_approval when she is an approver and forbidden when she is not
	// (the dev stack's alice is not), so both mean the check held.
	if code := apiErr.Error.Code; status != http.StatusForbidden || (code != "self_approval" && code != "forbidden") {
		return fmt.Errorf("self approval: status %d code %q, want 403 self_approval or forbidden: %s", status, code, quote(body))
	}
	status, body, err = r.do(ctx, http.MethodPost, approvePath, r.cfg.ApproverToken, map[string]string{"comment": "Approved by the smoke test"})
	if err != nil {
		return fmt.Errorf("approval: %w", err)
	}
	if status != http.StatusOK {
		return fmt.Errorf("approval: status %d, want 200: %s", status, quote(body))
	}
	_, err = r.waitStatus(ctx, created.ID, "succeeded")
	return err
}

func (r runner) scenario3(ctx context.Context) error {
	status, body, err := r.do(ctx, http.MethodGet, "/api/requests?mine=true", "", nil)
	if err != nil {
		return err
	}
	if status != http.StatusUnauthorized {
		return fmt.Errorf("listing without a token: status %d, want 401: %s", status, quote(body))
	}
	return nil
}

// create submits a restart-service request as the requester.
func (r runner) create(ctx context.Context, service, environment, reason string) (request, error) {
	payload := map[string]any{
		"catalogItemId": "restart-service",
		"fields":        map[string]any{"service": service, "environment": environment, "reason": reason},
	}
	status, body, err := r.do(ctx, http.MethodPost, "/api/requests", r.cfg.RequesterToken, payload)
	if err != nil {
		return request{}, fmt.Errorf("create %s restart: %w", environment, err)
	}
	if status != http.StatusCreated {
		return request{}, fmt.Errorf("create %s restart: status %d, want 201: %s", environment, status, quote(body))
	}
	var out request
	if err := json.Unmarshal(body, &out); err != nil || out.ID == "" {
		return request{}, fmt.Errorf("create %s restart: no request id in the answer: %s", environment, quote(body))
	}
	return out, nil
}

// waitStatus polls the request until it has status want. A terminal status
// other than want ends the wait at once.
func (r runner) waitStatus(ctx context.Context, id, want string) (request, error) {
	ctx, cancel := context.WithTimeout(ctx, r.cfg.Timeout)
	defer cancel()
	last := ""
	for {
		status, body, err := r.do(ctx, http.MethodGet, "/api/requests/"+url.PathEscape(id), r.cfg.RequesterToken, nil)
		if err != nil && ctx.Err() == nil {
			return request{}, fmt.Errorf("get request %s: %w", id, err)
		}
		if err == nil {
			if status != http.StatusOK {
				return request{}, fmt.Errorf("get request %s: status %d, want 200: %s", id, status, quote(body))
			}
			var detail struct {
				Request request `json:"request"`
			}
			if err := json.Unmarshal(body, &detail); err != nil {
				return request{}, fmt.Errorf("get request %s: %s", id, quote(body))
			}
			last = detail.Request.Status
			switch last {
			case want:
				return detail.Request, nil
			case "failed", "rejected", "cancelled":
				return request{}, fmt.Errorf("request %s ended %s, want %s", id, last, want)
			}
		}
		if err := sleep(ctx, pollEvery); err != nil {
			return request{}, fmt.Errorf("request %s is still %q after %v, want %s", id, last, r.cfg.Timeout, want)
		}
	}
}

// waitJiraCalls waits until the Jira fake has seen the ticket created and a
// comment on key.
func (r runner) waitJiraCalls(ctx context.Context, key string) error {
	ctx, cancel := context.WithTimeout(ctx, r.cfg.Timeout)
	defer cancel()
	const createPath = "/rest/servicedeskapi/request"
	commentPath := createPath + "/" + key + "/comment"
	for {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, r.jira+"/__fake/calls", nil)
		if err != nil {
			return fmt.Errorf("jira fake calls: %w", err)
		}
		resp, err := r.cfg.HTTPClient.Do(req)
		if err != nil && ctx.Err() == nil {
			return fmt.Errorf("jira fake calls: %w", err)
		}
		if err == nil {
			body, _ := io.ReadAll(io.LimitReader(resp.Body, maxBodyBytes))
			resp.Body.Close()
			var calls []struct {
				Method string `json:"method"`
				Path   string `json:"path"`
			}
			if err := json.Unmarshal(body, &calls); err != nil {
				return fmt.Errorf("jira fake calls: %s", quote(body))
			}
			var created, commented bool
			for _, c := range calls {
				created = created || (c.Method == http.MethodPost && c.Path == createPath)
				commented = commented || (c.Method == http.MethodPost && c.Path == commentPath)
			}
			if created && commented {
				return nil
			}
		}
		if err := sleep(ctx, pollEvery); err != nil {
			return fmt.Errorf("the Jira fake has not seen the ticket created and commented on for %s after %v", key, r.cfg.Timeout)
		}
	}
}

// do sends one API call. token "" sends no Authorization header. The error
// never contains the token.
func (r runner) do(ctx context.Context, method, path, token string, payload any) (int, []byte, error) {
	var body io.Reader
	if payload != nil {
		raw, err := json.Marshal(payload)
		if err != nil {
			return 0, nil, err
		}
		body = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, r.api+path, body)
	if err != nil {
		return 0, nil, err
	}
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := r.cfg.HTTPClient.Do(req)
	if err != nil {
		var uerr *url.Error
		if errors.As(err, &uerr) {
			err = uerr.Err
		}
		return 0, nil, fmt.Errorf("%s %s: %w", method, path, err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, maxBodyBytes))
	return resp.StatusCode, raw, nil
}

// sleep waits d or until ctx is done, whichever comes first.
func sleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// quote is at most maxQuoted bytes of body, for error messages.
func quote(body []byte) string {
	s := strings.TrimSpace(string(body))
	if len(s) > maxQuoted {
		s = s[:maxQuoted] + "..."
	}
	return fmt.Sprintf("%q", s)
}

// Package httpx holds small helpers for outbound HTTP calls.
package httpx

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// Retry configures Do.
//
// Non-idempotent calls (Idempotent false) retry only on 429, 503 and refused
// connections, so a slow or half-failed server never sees the same side effect
// twice. Idempotent calls also retry on other 5xx statuses and timeouts.
//
// This rule covers one HTTP call. A caller that repeats the whole operation
// later, like the Jira outbox, gets at-least-once delivery instead: see
// Service.syncJira.
type Retry struct {
	Attempts   int // total attempts including the first; values below 1 mean 1
	BaseDelay  time.Duration
	MaxDelay   time.Duration // cap for the backoff and for Retry-After; 0 means no cap
	Idempotent bool
}

// Do sends the request built by newReq, retrying as Retry describes. newReq is
// called once per attempt so request bodies can be rebuilt. When attempts run
// out on a retryable status, the last response is returned with a nil error and
// the caller reads the status. Do stops at once when ctx is done.
func Do(ctx context.Context, c *http.Client, r Retry, newReq func(ctx context.Context) (*http.Request, error)) (*http.Response, error) {
	attempts := max(r.Attempts, 1)
	for n := 1; ; n++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		req, err := newReq(ctx)
		if err != nil {
			return nil, err
		}
		resp, err := c.Do(req)

		var retry bool
		var retryAfter time.Duration
		switch {
		case err != nil:
			retry = ctx.Err() == nil && retryableError(err, r.Idempotent)
		default:
			retry = retryableStatus(resp.StatusCode, r.Idempotent)
			retryAfter = parseRetryAfter(resp.Header.Get("Retry-After"))
		}
		if !retry || n >= attempts {
			return resp, err
		}
		if resp != nil {
			_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
			resp.Body.Close()
		}

		delay := r.backoff(n)
		if retryAfter > 0 {
			delay = retryAfter
			if r.MaxDelay > 0 && delay > r.MaxDelay {
				delay = r.MaxDelay
			}
		}
		if err := sleep(ctx, delay); err != nil {
			return nil, err
		}
	}
}

// backoff returns BaseDelay * 2^(n-1), capped at MaxDelay.
func (r Retry) backoff(n int) time.Duration {
	d := r.BaseDelay
	for i := 1; i < n; i++ {
		d *= 2
		if r.MaxDelay > 0 && d >= r.MaxDelay {
			return r.MaxDelay
		}
		if d <= 0 || i > 40 {
			break
		}
	}
	if r.MaxDelay > 0 && d > r.MaxDelay {
		return r.MaxDelay
	}
	return d
}

func retryableStatus(code int, idempotent bool) bool {
	switch {
	case code == http.StatusTooManyRequests, code == http.StatusServiceUnavailable:
		return true
	case code >= 500:
		return idempotent
	}
	return false
}

func retryableError(err error, idempotent bool) bool {
	var opErr *net.OpError
	if errors.As(err, &opErr) && opErr.Op == "dial" {
		return true
	}
	if !idempotent {
		return false
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return true
	}
	return errors.Is(err, context.DeadlineExceeded)
}

// parseRetryAfter reads the delay-seconds form of Retry-After. Anything else
// (HTTP dates, junk, negatives) is ignored and the normal backoff applies.
func parseRetryAfter(v string) time.Duration {
	secs, err := strconv.Atoi(strings.TrimSpace(v))
	if err != nil || secs <= 0 {
		return 0
	}
	if secs > 24*60*60 {
		secs = 24 * 60 * 60
	}
	return time.Duration(secs) * time.Second
}

func sleep(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

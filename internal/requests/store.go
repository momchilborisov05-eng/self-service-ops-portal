package requests

import (
	"context"
	"time"
)

// Store persists requests, their audit events and idempotency keys.
//
// Every returned value is a copy: changing it never changes stored state.
type Store interface {
	// Create stores r with Version 1 and CreatedAt/UpdatedAt set to now. A
	// non-empty r.ID is kept as is; an empty one gets a generated ID. A
	// supplied ID that already exists fails with ErrConflict and stores
	// nothing (an idempotent replay is answered before that check). idemKey is scoped to r.RequesterSub and remembered for
	// IdempotencyTTL; a replay returns the first request unchanged with
	// created false. An empty idemKey means no idempotency.
	Create(ctx context.Context, r Request, idemKey string) (Request, bool, error)
	Get(ctx context.Context, id string) (Request, error)
	// Transition moves a request from one status to another. It fails with
	// ErrNotFound, ErrInvalidTransition (the edge does not exist) or
	// ErrConflict (the stored status is not from). On success it sets Status,
	// UpdatedAt=at, FinishedAt=at for a final status and Version+1, then
	// applies mutate (which may be nil).
	Transition(ctx context.Context, id string, from, to Status, at time.Time, mutate func(*Request)) (Request, error)
	// Modify applies mutate and bumps Version. It returns ErrStatusChange and
	// stores nothing if mutate changed Status. mutate may be nil.
	Modify(ctx context.Context, id string, mutate func(*Request)) (Request, error)
	ListByRequester(ctx context.Context, sub string) ([]Request, error)    // newest first
	ListByStatus(ctx context.Context, s Status) ([]Request, error)         // oldest first
	ListAll(ctx context.Context) ([]Request, error)                        // newest first
	ListJiraPending(ctx context.Context, now time.Time) ([]Request, error) // (JiraKey=="" || len(JiraOutbox)>0) && JiraNextAttempt <= now, oldest first
	AppendEvent(ctx context.Context, e Event) (Event, error)               // assigns Seq 1..n per request
	Events(ctx context.Context, requestID string) ([]Event, error)         // by Seq
	RecentEvents(ctx context.Context, limit int) ([]Event, error)          // newest first across requests
}

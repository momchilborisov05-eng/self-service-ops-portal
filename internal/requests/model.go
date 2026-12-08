package requests

import "time"

// JiraOp is one queued write to the Jira mirror.
type JiraOp struct {
	Kind string // "comment" or "transition"
	Body string // comment text, or the portal status for a transition
}

// Request is one self-service request.
type Request struct {
	ID            string
	CatalogItemID string
	Title         string
	Fields        map[string]any
	RequesterSub  string
	RequesterName string
	Status        Status

	JiraKey         string
	JiraOutbox      []JiraOp
	JiraAttempts    int
	JiraNextAttempt time.Time

	RundeckExecID string
	RundeckStatus string

	// Zero means not set.
	CreatedAt  time.Time
	UpdatedAt  time.Time
	StartedAt  time.Time
	FinishedAt time.Time

	Version        int
	IdempotencyKey string
}

// Event is one entry in a request's audit trail.
type Event struct {
	RequestID string
	Seq       int // 1..n per request, assigned by the store
	At        time.Time
	ActorSub  string
	ActorName string
	Action    string
	From, To  Status
	Comment   string
	Detail    string
}

// IdempotencyTTL is how long an Idempotency-Key is remembered.
const IdempotencyTTL = 24 * time.Hour

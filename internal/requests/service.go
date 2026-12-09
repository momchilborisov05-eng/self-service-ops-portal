package requests

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"hash/fnv"
	"log/slog"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/momchilborisov05-eng/self-service-ops-portal/internal/auth"
	"github.com/momchilborisov05-eng/self-service-ops-portal/internal/catalog"
	"github.com/momchilborisov05-eng/self-service-ops-portal/internal/policy"
)

// Ticketing is the Jira mirror the service writes to.
type Ticketing interface {
	CreateTicket(ctx context.Context, requestTypeID, summary, description string) (string, error)
	Comment(ctx context.Context, key, body string) error
	Transition(ctx context.Context, key, name string) error
}

// Runner starts automation jobs and reports on them.
type Runner interface {
	RunJob(ctx context.Context, jobID string, options map[string]string) (string, error)
	ExecutionStatus(ctx context.Context, execID string) (string, error)
}

// Deps is what a Service is built from. Store, Catalog, Tickets and Runner are
// required; the rest have defaults.
type Deps struct {
	Store   Store
	Catalog *catalog.Catalog
	Tickets Ticketing
	Runner  Runner
	Log     *slog.Logger // nil discards logs

	Now   func() time.Time // default time.Now
	NewID func() string    // default crypto/rand.Text

	StartTimeout    time.Duration // default 2m
	RunTimeout      time.Duration // default 1h
	ExternalTimeout time.Duration // default 10s
}

// Service runs the request flow: submit, decide, cancel and read.
type Service struct {
	store   Store
	catalog *catalog.Catalog
	tickets Ticketing
	runner  Runner
	log     *slog.Logger
	now     func() time.Time
	newID   func() string

	startTimeout    time.Duration
	runTimeout      time.Duration
	externalTimeout time.Duration

	// jiraLocks serializes Jira syncs per request id inside this process:
	// a request uses the mutex its id hashes to.
	jiraLocks [jiraLockCount]sync.Mutex
}

// Event actions.
const (
	ActionSubmitted       = "submitted"
	ActionSentForApproval = "sent_for_approval"
	ActionAutoApproved    = "auto_approved"
	ActionApproved        = "approved"
	ActionRejected        = "rejected"
	ActionCancelled       = "cancelled"
	ActionRunStarted      = "run_started"
	ActionSucceeded       = "succeeded"
	ActionFailed          = "failed"
)

// The actor of events the portal causes on its own.
const (
	SystemSub  = "system"
	SystemName = "Portal"
)

// Jira outbox op kinds.
const (
	JiraOpComment    = "comment"
	JiraOpTransition = "transition"
)

const (
	maxCommentRunes = 500
	maxAuditLimit   = 500
	jiraLockCount   = 64
)

type actor struct{ sub, name string }

var system = actor{SystemSub, SystemName}

func actorOf(p auth.Principal) actor { return actor{p.Subject, p.Name} }

// NewService checks d and fills in defaults. It fails when a required
// dependency is missing or a catalog item maps a Jira transition from a
// status that does not exist.
func NewService(d Deps) (*Service, error) {
	switch {
	case d.Store == nil:
		return nil, errors.New("requests: Store is required")
	case d.Catalog == nil:
		return nil, errors.New("requests: Catalog is required")
	case d.Tickets == nil:
		return nil, errors.New("requests: Tickets is required")
	case d.Runner == nil:
		return nil, errors.New("requests: Runner is required")
	}
	for _, it := range d.Catalog.Items {
		for st := range it.Jira.Transitions {
			if !Status(st).Valid() {
				return nil, fmt.Errorf("requests: catalog item %q maps a Jira transition from unknown status %q", it.ID, st)
			}
		}
	}
	s := &Service{
		store: d.Store, catalog: d.Catalog, tickets: d.Tickets, runner: d.Runner,
		log: d.Log, now: d.Now, newID: d.NewID,
		startTimeout: d.StartTimeout, runTimeout: d.RunTimeout, externalTimeout: d.ExternalTimeout,
	}
	if s.log == nil {
		s.log = slog.New(slog.DiscardHandler)
	}
	if s.now == nil {
		s.now = time.Now
	}
	if s.newID == nil {
		s.newID = rand.Text
	}
	if s.startTimeout <= 0 {
		s.startTimeout = 2 * time.Minute
	}
	if s.runTimeout <= 0 {
		s.runTimeout = time.Hour
	}
	if s.externalTimeout <= 0 {
		s.externalTimeout = 10 * time.Second
	}
	return s, nil
}

// Submit validates and stores a new request, then sends it for approval or
// approves it on its own. A replayed idempotency key (scoped to p by the
// store) returns the first request with created false and does nothing else.
func (s *Service) Submit(ctx context.Context, p auth.Principal, itemID string, fields map[string]any, idemKey string) (Request, bool, error) {
	item, ok := s.catalog.Item(itemID)
	if !ok {
		return Request{}, false, &ValidationError{Fields: catalog.FieldErrors{"catalogItemId": catalog.ErrUnknown}}
	}
	fields = item.Normalize(fields)
	if errs := item.Validate(fields); len(errs) > 0 {
		return Request{}, false, &ValidationError{Fields: errs}
	}
	r, created, err := s.store.Create(ctx, Request{
		ID:            s.newID(),
		CatalogItemID: item.ID,
		Title:         item.Summary(fields),
		Fields:        fields,
		RequesterSub:  p.Subject,
		RequesterName: p.Name,
		Status:        StatusSubmitted,
	}, idemKey)
	if err != nil {
		return Request{}, false, err
	}
	if !created {
		return r, false, nil
	}
	if _, err := s.store.AppendEvent(ctx, Event{
		RequestID: r.ID, At: r.CreatedAt, ActorSub: p.Subject, ActorName: p.Name,
		Action: ActionSubmitted, To: StatusSubmitted,
	}); err != nil {
		return r, true, err
	}

	r, err = s.decide(ctx, r)
	if err != nil || r.Status != StatusApproved {
		return r, true, err
	}
	return s.afterApproval(ctx, r), true, nil
}

// decide moves a submitted request to pending_approval or approved. The
// decision reads the normalized, validated fields, and NeedsApproval fails
// safe: anything it cannot read means approval is needed. It does not start
// the run of an approved request.
func (s *Service) decide(ctx context.Context, r Request) (Request, error) {
	item, ok := s.catalog.Item(r.CatalogItemID)
	if !ok {
		return r, fmt.Errorf("requests: catalog item %q not found", r.CatalogItemID)
	}
	if policy.NeedsApproval(item, r.Fields) {
		return s.changeStatus(ctx, r, StatusPendingApproval, system, ActionSentForApproval, "")
	}
	return s.changeStatus(ctx, r, StatusApproved, system, ActionAutoApproved, "")
}

// Approve moves a pending request to approved and starts its run.
func (s *Service) Approve(ctx context.Context, p auth.Principal, id, comment string) (Request, error) {
	comment, err := checkComment(comment, false)
	if err != nil {
		return Request{}, err
	}
	r, err := s.decidable(ctx, p, id)
	if err != nil {
		return Request{}, err
	}
	r, err = s.changeStatus(ctx, r, StatusApproved, actorOf(p), ActionApproved, comment)
	if err != nil {
		return Request{}, err
	}
	return s.afterApproval(ctx, r), nil
}

// Reject moves a pending request to rejected. The comment is required.
func (s *Service) Reject(ctx context.Context, p auth.Principal, id, comment string) (Request, error) {
	comment, err := checkComment(comment, true)
	if err != nil {
		return Request{}, err
	}
	r, err := s.decidable(ctx, p, id)
	if err != nil {
		return Request{}, err
	}
	return s.changeStatus(ctx, r, StatusRejected, actorOf(p), ActionRejected, comment)
}

// decidable loads a request p may decide on now.
func (s *Service) decidable(ctx context.Context, p auth.Principal, id string) (Request, error) {
	r, err := s.visible(ctx, p, id)
	if err != nil {
		return Request{}, err
	}
	if err := policy.CanDecide(p, r.RequesterSub); err != nil {
		return Request{}, err
	}
	if r.Status != StatusPendingApproval {
		return Request{}, ErrConflict
	}
	return r, nil
}

// Cancel moves a request that has not started running to cancelled.
func (s *Service) Cancel(ctx context.Context, p auth.Principal, id, comment string) (Request, error) {
	comment, err := checkComment(comment, false)
	if err != nil {
		return Request{}, err
	}
	r, err := s.visible(ctx, p, id)
	if err != nil {
		return Request{}, err
	}
	if !policy.CanCancel(p, r.RequesterSub) {
		return Request{}, policy.ErrForbidden
	}
	if !CanTransition(r.Status, StatusCancelled) {
		return Request{}, ErrConflict
	}
	return s.changeStatus(ctx, r, StatusCancelled, actorOf(p), ActionCancelled, comment)
}

// Get returns a request and its events. A request p may not view is
// reported as ErrNotFound, so ids do not leak.
func (s *Service) Get(ctx context.Context, p auth.Principal, id string) (Request, []Event, error) {
	r, err := s.visible(ctx, p, id)
	if err != nil {
		return Request{}, nil, err
	}
	evs, err := s.store.Events(ctx, id)
	if err != nil {
		return Request{}, nil, err
	}
	return r, evs, nil
}

func (s *Service) visible(ctx context.Context, p auth.Principal, id string) (Request, error) {
	r, err := s.store.Get(ctx, id)
	if err != nil {
		return Request{}, err
	}
	if !policy.CanView(p, r.RequesterSub) {
		return Request{}, ErrNotFound
	}
	return r, nil
}

// ListMine returns p's own requests, newest first.
func (s *Service) ListMine(ctx context.Context, p auth.Principal) ([]Request, error) {
	return s.store.ListByRequester(ctx, p.Subject)
}

// ListAll returns every request, newest first. Admins only.
func (s *Service) ListAll(ctx context.Context, p auth.Principal) ([]Request, error) {
	if !policy.CanSeeAll(p) {
		return nil, policy.ErrForbidden
	}
	return s.store.ListAll(ctx)
}

// Approvals returns the requests waiting for approval that p may decide:
// pending_approval and not p's own, oldest first. Approvers only.
func (s *Service) Approvals(ctx context.Context, p auth.Principal) ([]Request, error) {
	if !policy.CanSeeApprovals(p) {
		return nil, policy.ErrForbidden
	}
	pending, err := s.store.ListByStatus(ctx, StatusPendingApproval)
	if err != nil {
		return nil, err
	}
	out := []Request{}
	for _, r := range pending {
		if r.RequesterSub != p.Subject {
			out = append(out, r)
		}
	}
	return out, nil
}

// Audit returns the newest events across all requests. limit is clamped to
// 1..500. Admins only.
func (s *Service) Audit(ctx context.Context, p auth.Principal, limit int) ([]Event, error) {
	if !policy.CanReadAudit(p) {
		return nil, policy.ErrForbidden
	}
	limit = max(1, min(limit, maxAuditLimit))
	return s.store.RecentEvents(ctx, limit)
}

// checkComment trims a decision comment and checks its length in runes.
func checkComment(comment string, required bool) (string, error) {
	comment = strings.TrimSpace(comment)
	switch {
	case required && comment == "":
		return "", &ValidationError{Fields: catalog.FieldErrors{"comment": catalog.ErrRequired}}
	case utf8.RuneCountInString(comment) > maxCommentRunes:
		return "", &ValidationError{Fields: catalog.FieldErrors{"comment": catalog.ErrTooLong}}
	}
	return comment, nil
}

// statusChange describes one status change and the event that records it.
type statusChange struct {
	to      Status
	by      actor
	action  string
	comment string
	detail  string
	mutate  func(*Request) // applied in the same write as the status; may be nil
}

// changeStatus moves r to the status to and queues the Jira ops for the
// change in the same write, then records the event and syncs Jira. A Jira
// failure is logged and left in the outbox; it never fails the change.
func (s *Service) changeStatus(ctx context.Context, r Request, to Status, by actor, action, comment string) (Request, error) {
	return s.applyChange(ctx, r, statusChange{to: to, by: by, action: action, comment: comment})
}

// applyChange is changeStatus for a change with a detail or extra fields.
func (s *Service) applyChange(ctx context.Context, r Request, c statusChange) (Request, error) {
	r, err := s.recordChange(ctx, r, c)
	if err != nil {
		return r, err
	}
	s.syncJira(ctx, r.ID) // failures are logged inside; they never fail the change
	if fresh, err := s.store.Get(ctx, r.ID); err == nil {
		r = fresh
	}
	return r, nil
}

// recordChange writes the status change with its Jira ops, then its event. It
// does not sync Jira. When the status changed but the event could not be
// written it returns the changed request and the error.
func (s *Service) recordChange(ctx context.Context, r Request, c statusChange) (Request, error) {
	from := r.Status
	ops := s.statusOps(r.CatalogItemID, from, c.to, c.by.name, c.comment)
	at := s.now()
	r, err := s.store.Transition(ctx, r.ID, from, c.to, at, func(x *Request) {
		x.JiraOutbox = append(x.JiraOutbox, ops...)
		if c.mutate != nil {
			c.mutate(x)
		}
	})
	if err != nil {
		return Request{}, err
	}
	if err := s.appendEvent(ctx, r, at, from, c); err != nil {
		return r, err
	}
	return r, nil
}

// appendEvent records the event of a status change that is already stored on
// r. A failure is logged at Error level: the status moved and nothing else
// records it.
func (s *Service) appendEvent(ctx context.Context, r Request, at time.Time, from Status, c statusChange) error {
	_, err := s.store.AppendEvent(ctx, Event{
		RequestID: r.ID, At: at, ActorSub: c.by.sub, ActorName: c.by.name,
		Action: c.action, From: from, To: c.to, Comment: c.comment, Detail: c.detail,
	})
	if err != nil {
		requestLog(s.log, r).Error("status changed but its event was not recorded",
			"from", from, "to", c.to, "action", c.action, "err", err)
	}
	return err
}

// requestLog is log with the request id and, when the request has one, its
// Jira key.
func requestLog(log *slog.Logger, r Request) *slog.Logger {
	if r.JiraKey == "" {
		return log.With("request_id", r.ID)
	}
	return log.With("request_id", r.ID, "jira", r.JiraKey)
}

// statusOps is the comment for a status change and, when the item maps the
// new status to a Jira transition, the transition.
func (s *Service) statusOps(itemID string, from, to Status, byName, comment string) []JiraOp {
	body := fmt.Sprintf("Status changed from %s to %s by %s.", from, to, byName)
	if comment != "" {
		body += "\n\nComment: " + comment
	}
	ops := []JiraOp{{Kind: JiraOpComment, Body: body}}
	if item, ok := s.catalog.Item(itemID); ok {
		if _, mapped := item.Jira.Transitions[string(to)]; mapped {
			ops = append(ops, JiraOp{Kind: JiraOpTransition, Body: string(to)})
		}
	}
	return ops
}

// afterApproval starts the run of an approved request. A failure is logged:
// the request stays approved and the poller starts it later.
func (s *Service) afterApproval(ctx context.Context, r Request) Request {
	if _, err := s.startRun(ctx, r.ID); err != nil {
		requestLog(s.log, r).Error("start run", "err", err)
	}
	if fresh, err := s.store.Get(ctx, r.ID); err == nil {
		r = fresh
	}
	return r
}

// permanent is what an error reports when sending the same call again cannot
// succeed (the Jira client's 400, 404 and unknown transition do). The domain
// classifies errors by this behaviour instead of importing its adapters.
type permanent interface{ Permanent() bool }

func isPermanent(err error) bool {
	var p permanent
	return errors.As(err, &p) && p.Permanent()
}

// jiraLock is the mutex that serializes Jira syncs of the request id.
func (s *Service) jiraLock(id string) *sync.Mutex {
	h := fnv.New32a()
	h.Write([]byte(id))
	return &s.jiraLocks[h.Sum32()%jiraLockCount]
}

// JiraBackoff is how long the Jira sync of a request waits after its
// attempts-th failure in a row: 30s doubled per earlier failure, at most 30m.
// attempts below 1 count as 1.
func JiraBackoff(attempts int) time.Duration {
	const first, limit = 30 * time.Second, 30 * time.Minute
	d := first
	for i := 1; i < attempts && d < limit; i++ {
		d *= 2
	}
	return min(d, limit)
}

// syncJira creates the Jira ticket if there is none yet, then sends the
// queued ops oldest first, removing each one once Jira accepted it. It
// reports whether the request is fully synced afterwards, and an error only
// for a local failure: a store read or write, or an unknown catalog item. The
// sync stops at the first local failure, so there is at most one; it is
// logged here too.
//
// A failing Jira call is not an error. A comment or transition that fails
// permanently is logged and dropped, and the sync goes on. Any other Jira
// failure, ticket creation included, stops the sync and schedules a retry
// after JiraBackoff; the ops stay queued in order. A full sync clears the
// retry state. Before JiraNextAttempt it does nothing, so a status change does
// not wait on a Jira that is known to be down.
//
// Delivery to Jira is at least once. httpx retries one HTTP call only when it
// is safe, but this outbox repeats the whole operation later, so a timeout
// after Jira accepted a create or a comment can produce a duplicate ticket or
// comment. Looking for an existing ticket before re-creating is phase 2 work.
//
// One sync per request runs at a time in this process; a second one waits
// and then sees what the first one sent. It runs on its own ExternalTimeout,
// detached from the caller's cancellation so a client that hangs up does not
// abort it half way.
func (s *Service) syncJira(ctx context.Context, id string) (bool, error) {
	mu := s.jiraLock(id)
	mu.Lock()
	defer mu.Unlock()

	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), s.externalTimeout)
	defer cancel()
	log := s.log.With("request_id", id)

	r, err := s.store.Get(ctx, id)
	if err != nil {
		log.Error("jira sync: load request", "err", err)
		return false, fmt.Errorf("requests: jira sync: load request: %w", err)
	}
	if r.JiraKey != "" && len(r.JiraOutbox) == 0 {
		return true, nil
	}
	if s.now().Before(r.JiraNextAttempt) {
		return false, nil
	}
	log = requestLog(s.log, r)
	item, ok := s.catalog.Item(r.CatalogItemID)
	if !ok {
		log.Error("jira sync: catalog item not found", "item", r.CatalogItemID)
		return false, fmt.Errorf("requests: jira sync: catalog item %q not found", r.CatalogItemID)
	}
	if r.JiraKey == "" {
		key, err := s.tickets.CreateTicket(ctx, item.Jira.RequestTypeID, r.Title, ticketDescription(item, r))
		if err != nil {
			log.Warn("jira sync: create ticket", "err", err)
			return false, s.jiraRetryLater(ctx, log, id)
		}
		r, err = s.store.Modify(ctx, id, func(x *Request) {
			if x.JiraKey == "" {
				x.JiraKey = key
			}
		})
		if err != nil {
			log.Error("jira sync: save ticket key", "jira", key, "err", err)
			return false, fmt.Errorf("requests: jira sync: save ticket key %s: %w", key, err)
		}
		if r.JiraKey != key {
			log.Warn("jira sync: request already had a ticket, created a duplicate", "jira", r.JiraKey, "duplicate", key)
		}
	}
	log = requestLog(s.log, r)
	for len(r.JiraOutbox) > 0 {
		op := r.JiraOutbox[0]
		if err := s.sendOp(ctx, item, r.JiraKey, op); err != nil {
			if !(op.Kind == JiraOpComment || op.Kind == JiraOpTransition) || !isPermanent(err) {
				log.Warn("jira sync: send op", "kind", op.Kind, "err", err)
				return false, s.jiraRetryLater(ctx, log, id)
			}
			log.Warn("jira sync: op rejected for good, dropped", "kind", op.Kind, "err", err)
		}
		r, err = s.store.Modify(ctx, id, func(x *Request) {
			if len(x.JiraOutbox) > 0 && x.JiraOutbox[0] == op {
				x.JiraOutbox = x.JiraOutbox[1:]
			}
		})
		if err != nil {
			log.Error("jira sync: dequeue op", "err", err)
			return false, fmt.Errorf("requests: jira sync: dequeue %s op: %w", op.Kind, err)
		}
	}
	if r.JiraAttempts != 0 || !r.JiraNextAttempt.IsZero() {
		if _, err := s.store.Modify(ctx, id, func(x *Request) {
			x.JiraAttempts, x.JiraNextAttempt = 0, time.Time{}
		}); err != nil {
			log.Error("jira sync: clear retry state", "err", err)
			return false, fmt.Errorf("requests: jira sync: clear retry state: %w", err)
		}
	}
	return true, nil
}

// jiraRetryLater counts a failed sync and schedules the next attempt. It
// writes even when the sync's own deadline has passed. It returns only the
// error of that write.
func (s *Service) jiraRetryLater(ctx context.Context, log *slog.Logger, id string) error {
	now := s.now()
	r, err := s.store.Modify(context.WithoutCancel(ctx), id, func(x *Request) {
		x.JiraAttempts++
		x.JiraNextAttempt = now.Add(JiraBackoff(x.JiraAttempts))
	})
	if err != nil {
		log.Error("jira sync: schedule retry", "err", err)
		return fmt.Errorf("requests: jira sync: schedule retry: %w", err)
	}
	log.Info("jira sync: retry scheduled", "attempts", r.JiraAttempts, "next", r.JiraNextAttempt)
	return nil
}

// sendOp sends one outbox op. A transition for a status the item does not
// map is logged and treated as sent, so it is dropped from the outbox.
func (s *Service) sendOp(ctx context.Context, item catalog.Item, key string, op JiraOp) error {
	switch op.Kind {
	case JiraOpComment:
		return s.tickets.Comment(ctx, key, op.Body)
	case JiraOpTransition:
		name, ok := item.Jira.Transitions[op.Body]
		if !ok {
			s.log.Warn("jira sync: no transition mapped, dropped", "jira", key, "status", op.Body)
			return nil
		}
		return s.tickets.Transition(ctx, key, name)
	default:
		s.log.Warn("jira sync: unknown op kind, dropped", "jira", key, "kind", op.Kind)
		return nil
	}
}

// ticketDescription is the requester, one "field: value" line per field in
// catalog order, and the portal request id.
func ticketDescription(item catalog.Item, r Request) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Requested by %s\n\n", r.RequesterName)
	values := catalog.ToOptions(r.Fields)
	for _, f := range item.Fields {
		if v, ok := values[f.Name]; ok {
			fmt.Fprintf(&b, "%s: %s\n", f.Name, v)
		}
	}
	fmt.Fprintf(&b, "\nPortal request %s", r.ID)
	return b.String()
}

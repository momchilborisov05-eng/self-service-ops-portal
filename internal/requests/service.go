package requests

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"log/slog"
	"strings"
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

	// The decision reads the normalized, validated fields, and NeedsApproval
	// fails safe: anything it cannot read means approval is needed.
	if policy.NeedsApproval(item, fields) {
		r, err = s.changeStatus(ctx, r, StatusPendingApproval, system, ActionSentForApproval, "")
		return r, true, err
	}
	r, err = s.changeStatus(ctx, r, StatusApproved, system, ActionAutoApproved, "")
	if err != nil {
		return r, true, err
	}
	return s.afterApproval(ctx, r), true, nil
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

// changeStatus moves r to the status to and queues the Jira ops for the
// change in the same write, then records the event and syncs Jira. A Jira
// failure is logged and left in the outbox; it never fails the change.
func (s *Service) changeStatus(ctx context.Context, r Request, to Status, by actor, action, comment string) (Request, error) {
	from := r.Status
	ops := s.statusOps(r.CatalogItemID, from, to, by.name, comment)
	at := s.now()
	r, err := s.store.Transition(ctx, r.ID, from, to, at, func(x *Request) {
		x.JiraOutbox = append(x.JiraOutbox, ops...)
	})
	if err != nil {
		return Request{}, err
	}
	if _, err := s.store.AppendEvent(ctx, Event{
		RequestID: r.ID, At: at, ActorSub: by.sub, ActorName: by.name,
		Action: action, From: from, To: to, Comment: comment,
	}); err != nil {
		return r, err
	}
	s.syncJira(ctx, r.ID)
	if fresh, err := s.store.Get(ctx, r.ID); err == nil {
		r = fresh
	}
	return r, nil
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
	if err := s.startRun(ctx, r.ID); err != nil {
		s.log.Error("start run", "request", r.ID, "err", err)
	}
	if fresh, err := s.store.Get(ctx, r.ID); err == nil {
		r = fresh
	}
	return r
}

// startRun starts the Rundeck job of an approved request. Task 7 fills it in.
func (s *Service) startRun(_ context.Context, _ string) error {
	return nil
}

// syncJira creates the Jira ticket if there is none yet, then sends the
// queued ops in order, removing each one once Jira accepted it. The first
// error stops the sync; what is left stays in the outbox for a retry.
//
// It runs on its own ExternalTimeout, detached from the caller's
// cancellation so a client that hangs up does not abort it half way.
func (s *Service) syncJira(ctx context.Context, id string) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), s.externalTimeout)
	defer cancel()
	log := s.log.With("request", id)

	r, err := s.store.Get(ctx, id)
	if err != nil {
		log.Error("jira sync: load request", "err", err)
		return
	}
	item, ok := s.catalog.Item(r.CatalogItemID)
	if !ok {
		log.Error("jira sync: catalog item not found", "item", r.CatalogItemID)
		return
	}
	if r.JiraKey == "" {
		key, err := s.tickets.CreateTicket(ctx, item.Jira.RequestTypeID, r.Title, ticketDescription(item, r))
		if err != nil {
			log.Warn("jira sync: create ticket", "err", err)
			return
		}
		r, err = s.store.Modify(ctx, id, func(x *Request) {
			if x.JiraKey == "" {
				x.JiraKey = key
			}
		})
		if err != nil {
			log.Error("jira sync: save ticket key", "jira", key, "err", err)
			return
		}
		if r.JiraKey != key {
			log.Warn("jira sync: request already had a ticket, created a duplicate", "jira", r.JiraKey, "duplicate", key)
		}
	}
	for len(r.JiraOutbox) > 0 {
		op := r.JiraOutbox[0]
		if err := s.sendOp(ctx, item, r.JiraKey, op); err != nil {
			log.Warn("jira sync: send op", "jira", r.JiraKey, "kind", op.Kind, "err", err)
			return
		}
		r, err = s.store.Modify(ctx, id, func(x *Request) {
			if len(x.JiraOutbox) > 0 && x.JiraOutbox[0] == op {
				x.JiraOutbox = x.JiraOutbox[1:]
			}
		})
		if err != nil {
			log.Error("jira sync: dequeue op", "err", err)
			return
		}
	}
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

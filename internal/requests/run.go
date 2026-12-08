package requests

import (
	"context"
	"errors"
	"fmt"

	"github.com/momchilborisov05-eng/self-service-ops-portal/internal/catalog"
)

// Rundeck execution statuses the poller acts on. Any other status means the
// run is still going.
const (
	rundeckSucceeded = "succeeded"
	rundeckRunning   = "running"
)

// rundeckFailed are the execution statuses that end a run as failed.
var rundeckFailed = map[string]bool{"failed": true, "aborted": true, "timedout": true, "other": true}

// Event details the portal writes on its own.
const (
	detailStartTimeout = "start_timeout"
	detailRunTimeout   = "run_timeout"
)

// runOutcome is what startRun did.
type runOutcome int

const (
	runNotStarted runOutcome = iota // not approved any more, or someone else started it
	runStarted                      // Rundeck accepted the job
	runFailed                       // Rundeck refused the job; the request is failed
)

// startRun starts the Rundeck job of an approved request.
//
// The conditional approved -> running write decides who starts the job: a
// caller that loses it (ErrConflict) does nothing, so two approvers or two
// pollers can never start the same job twice. Right after that write the
// run_started event is appended, so the audit trail has the status change
// before anything else can happen to the request; only then is Rundeck
// called. A failed event write is logged and does not stop the job: its error
// is returned at the end with the real outcome. When Rundeck accepts the job
// the execution id is saved on the request (no second event); when it refuses
// it the request moves on to failed. A crash between the write and the
// Rundeck call leaves a running request without an execution id; PollOnce
// fails it after StartTimeout.
//
// Once it owns the run it ignores the caller's cancellation, so the outcome
// is always recorded.
func (s *Service) startRun(ctx context.Context, id string) (runOutcome, error) {
	ctx = context.WithoutCancel(ctx)
	r, err := s.store.Get(ctx, id)
	if err != nil {
		return runNotStarted, err
	}
	if r.Status != StatusApproved {
		return runNotStarted, nil
	}
	item, ok := s.catalog.Item(r.CatalogItemID)
	if !ok {
		return runNotStarted, fmt.Errorf("requests: catalog item %q not found", r.CatalogItemID)
	}

	started := statusChange{to: StatusRunning, by: system, action: ActionRunStarted}
	ops := s.statusOps(r.CatalogItemID, StatusApproved, StatusRunning, system.name, "")
	at := s.now()
	r, err = s.store.Transition(ctx, id, StatusApproved, StatusRunning, at, func(x *Request) {
		x.StartedAt = at
		x.JiraOutbox = append(x.JiraOutbox, ops...)
	})
	if errors.Is(err, ErrConflict) {
		return runNotStarted, nil
	}
	if err != nil {
		return runNotStarted, err
	}
	defer s.syncJira(ctx, id) // failures are logged inside; they never fail the run
	log := requestLog(s.log, r)
	eventErr := s.appendEvent(ctx, r, at, StatusApproved, started) // logged inside

	options := catalog.ToOptions(r.Fields)
	options["request_id"] = r.ID
	runCtx, cancel := context.WithTimeout(ctx, s.externalTimeout)
	execID, runErr := s.runner.RunJob(runCtx, item.Rundeck.JobID, options)
	cancel()

	if runErr != nil {
		log.Warn("rundeck start failed", "job", item.Rundeck.JobID, "err", runErr)
		if _, err := s.recordChange(ctx, r, statusChange{
			to: StatusFailed, by: system, action: ActionFailed,
			detail: "rundeck start failed: " + runErr.Error(),
		}); err != nil {
			return runFailed, errors.Join(eventErr, fmt.Errorf("requests: mark failed after rundeck start failed: %w", err))
		}
		return runFailed, eventErr
	}

	if _, err := s.store.Modify(ctx, id, func(x *Request) {
		x.RundeckExecID = execID
		x.RundeckStatus = rundeckRunning
	}); err != nil {
		log.Error("rundeck job started but its execution id was not saved", "execution", execID, "err", err)
		return runStarted, errors.Join(eventErr, fmt.Errorf("requests: save execution id %s: %w", execID, err))
	}
	log.Info("rundeck job started", "execution", execID)
	return runStarted, eventErr
}

// PollStats counts what one PollOnce pass did.
//
//   - Started: runs this pass handed to Rundeck (RunJob accepted).
//   - Finished: runs this pass moved to succeeded.
//   - Failed: requests this pass moved to failed, for any reason: Rundeck
//     refused the job, start_timeout, a failed Rundeck status, run_timeout.
//   - JiraSynced: requests the Jira retry step (step 4) left fully synced:
//     a ticket exists and nothing is queued.
//   - Errors: per-request failures that were logged and skipped: a store
//     write, a Rundeck status call, an unknown catalog item. In step 4 a
//     request whose sync hit such a local failure counts once and is not in
//     JiraSynced. A failing Jira call is not counted; it is retried with a
//     backoff.
type PollStats struct {
	Started, Finished, Failed, JiraSynced, Errors int
}

// PollOnce is one pass of the poller, in this order:
//
//  1. submitted requests older than StartTimeout get their policy decision,
//     as Submit would have made it;
//  2. approved requests are started;
//  3. running requests are checked: one without an execution id fails after
//     StartTimeout (start_timeout); otherwise Rundeck's status decides, and
//     a run longer than RunTimeout fails (run_timeout);
//  4. requests whose Jira retry is due are synced.
//
// A failure on one request is logged, counted in Errors, and the pass goes on
// with the next one. A failing list call ends the pass with the stats so far.
func (s *Service) PollOnce(ctx context.Context) (PollStats, error) {
	var st PollStats

	submitted, err := s.store.ListByStatus(ctx, StatusSubmitted)
	if err != nil {
		return st, fmt.Errorf("requests: poll: list submitted: %w", err)
	}
	for _, r := range submitted {
		if s.now().Sub(r.CreatedAt) <= s.startTimeout {
			continue
		}
		if _, err := s.decide(ctx, r); err != nil && !errors.Is(err, ErrConflict) {
			requestLog(s.log, r).Error("poll: decide stale submitted request", "err", err)
			st.Errors++
		}
	}

	approved, err := s.store.ListByStatus(ctx, StatusApproved)
	if err != nil {
		return st, fmt.Errorf("requests: poll: list approved: %w", err)
	}
	for _, r := range approved {
		outcome, err := s.startRun(ctx, r.ID)
		switch outcome {
		case runStarted:
			st.Started++
		case runFailed:
			st.Failed++
		}
		if err != nil {
			requestLog(s.log, r).Error("poll: start run", "err", err)
			st.Errors++
		}
	}

	running, err := s.store.ListByStatus(ctx, StatusRunning)
	if err != nil {
		return st, fmt.Errorf("requests: poll: list running: %w", err)
	}
	for _, r := range running {
		s.pollRun(ctx, r, &st)
	}

	pending, err := s.store.ListJiraPending(ctx, s.now())
	if err != nil {
		return st, fmt.Errorf("requests: poll: list jira pending: %w", err)
	}
	for _, r := range pending {
		synced, err := s.syncJira(ctx, r.ID) // a local failure is logged inside
		switch {
		case err != nil:
			st.Errors++
		case synced:
			st.JiraSynced++
		}
	}
	return st, nil
}

// pollRun checks one running request and ends its run when it is over.
func (s *Service) pollRun(ctx context.Context, r Request, st *PollStats) {
	overdue := s.now().Sub(r.StartedAt) > s.runTimeout
	if r.RundeckExecID == "" {
		if s.now().Sub(r.StartedAt) > s.startTimeout {
			s.endRun(ctx, r, StatusFailed, detailStartTimeout, "", st)
		}
		return
	}

	statusCtx, cancel := context.WithTimeout(ctx, s.externalTimeout)
	status, err := s.runner.ExecutionStatus(statusCtx, r.RundeckExecID)
	cancel()
	switch {
	case err != nil:
		requestLog(s.log, r).Error("poll: rundeck execution status", "execution", r.RundeckExecID, "err", err)
		st.Errors++
		if overdue {
			s.endRun(ctx, r, StatusFailed, detailRunTimeout, "", st)
		}
	case status == rundeckSucceeded:
		s.endRun(ctx, r, StatusSucceeded, "", status, st)
	case rundeckFailed[status]:
		s.endRun(ctx, r, StatusFailed, "rundeck status: "+status, status, st)
	case overdue:
		s.endRun(ctx, r, StatusFailed, detailRunTimeout, "", st)
	}
}

// endRun moves a running request to succeeded or failed. rundeckStatus, when
// the run ended because of it, is stored in the same write. A request some
// other pass ended first is left alone.
func (s *Service) endRun(ctx context.Context, r Request, to Status, detail, rundeckStatus string, st *PollStats) {
	action := ActionFailed
	if to == StatusSucceeded {
		action = ActionSucceeded
	}
	c := statusChange{to: to, by: system, action: action, detail: detail}
	if rundeckStatus != "" {
		c.mutate = func(x *Request) { x.RundeckStatus = rundeckStatus }
	}
	got, err := s.applyChange(ctx, r, c)
	if errors.Is(err, ErrConflict) {
		return
	}
	if err != nil {
		requestLog(s.log, r).Error("poll: end run", "to", to, "err", err)
		st.Errors++
	}
	if got.Status != to {
		return
	}
	if to == StatusSucceeded {
		st.Finished++
	} else {
		st.Failed++
	}
}

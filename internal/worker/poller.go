// Package worker runs the background poller that moves requests forward.
package worker

import (
	"context"
	"io"
	"log/slog"
	"time"

	"github.com/momchilborisov05-eng/self-service-ops-portal/internal/requests"
)

// DefaultInterval is the pause between passes when New gets none.
const DefaultInterval = 5 * time.Second

// PollOncer runs one poll pass. *requests.Service implements it.
type PollOncer interface {
	PollOnce(ctx context.Context) (requests.PollStats, error)
}

// Poller calls PollOnce in a loop, one pass at a time.
type Poller struct {
	svc      PollOncer
	interval time.Duration
	log      *slog.Logger
}

// New returns a Poller. It panics when svc is nil. An interval of zero or
// less means DefaultInterval; a nil log discards.
func New(svc PollOncer, interval time.Duration, log *slog.Logger) *Poller {
	if svc == nil {
		panic("worker: New: nil PollOncer")
	}
	if interval <= 0 {
		interval = DefaultInterval
	}
	if log == nil {
		log = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	return &Poller{svc: svc, interval: interval, log: log}
}

// Run makes the first pass at once and then one pass per interval, until ctx
// is done. Passes never overlap. Once ctx is done, Run returns after the
// current pass and logs nothing more.
func (p *Poller) Run(ctx context.Context) {
	timer := time.NewTimer(0)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}
		if ctx.Err() != nil {
			return
		}
		p.pass(ctx)
		timer.Reset(p.interval)
	}
}

// pass runs PollOnce once and logs its outcome.
func (p *Poller) pass(ctx context.Context) {
	st, err := p.svc.PollOnce(ctx)
	if ctx.Err() != nil {
		return
	}
	if err != nil {
		p.log.ErrorContext(ctx, "poll pass failed", "err", err.Error())
		return
	}
	if st == (requests.PollStats{}) {
		return
	}
	level := slog.LevelInfo
	if st.Errors > 0 {
		level = slog.LevelWarn
	}
	p.log.Log(ctx, level, "poll pass",
		"started", st.Started, "finished", st.Finished, "failed", st.Failed,
		"jiraSynced", st.JiraSynced, "errors", st.Errors)
}

// Package memstore is the in-memory requests.Store used by tests and local dev.
package memstore

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"sort"
	"sync"
	"time"

	"github.com/momchilborisov05-eng/self-service-ops-portal/internal/requests"
)

// idemKey scopes an Idempotency-Key to its requester. A struct cannot collide
// the way a joined string can ("a:b"+"c" vs "a"+"b:c").
type idemKey struct{ sub, key string }

type idemEntry struct {
	id        string
	createdAt time.Time
}

type storedEvent struct {
	e   requests.Event
	ord int // global append order, breaks At ties
}

// Store keeps everything in maps behind one mutex.
type Store struct {
	now func() time.Time

	mu       sync.Mutex
	requests map[string]requests.Request
	order    map[string]int // creation counter, breaks CreatedAt ties
	nextOrd  int
	idem     map[idemKey]idemEntry
	events   map[string][]storedEvent
	nextEvt  int
}

// New returns an empty store that reads time from now.
func New(now func() time.Time) *Store {
	return &Store{
		now:      now,
		requests: map[string]requests.Request{},
		order:    map[string]int{},
		idem:     map[idemKey]idemEntry{},
		events:   map[string][]storedEvent{},
	}
}

var _ requests.Store = (*Store)(nil)

func newID() string {
	var b [12]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err) // crypto/rand does not fail on supported platforms
	}
	return "req_" + hex.EncodeToString(b[:])
}

func (s *Store) Create(_ context.Context, r requests.Request, key string) (requests.Request, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	ik := idemKey{sub: r.RequesterSub, key: key}
	if key != "" {
		if e, ok := s.idem[ik]; ok && now.Sub(e.createdAt) <= requests.IdempotencyTTL {
			return clone(s.requests[e.id]), false, nil
		}
	}
	r = clone(r)
	if r.ID == "" {
		r.ID = newID()
	} else if _, exists := s.requests[r.ID]; exists {
		return requests.Request{}, false, requests.ErrConflict
	}
	r.Version = 1
	r.CreatedAt, r.UpdatedAt = now, now
	r.IdempotencyKey = key
	if r.Status == "" {
		r.Status = requests.StatusSubmitted
	}
	s.requests[r.ID] = r
	s.nextOrd++
	s.order[r.ID] = s.nextOrd
	if key != "" {
		s.idem[ik] = idemEntry{id: r.ID, createdAt: now}
	}
	return clone(r), true, nil
}

func (s *Store) Get(_ context.Context, id string) (requests.Request, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.requests[id]
	if !ok {
		return requests.Request{}, requests.ErrNotFound
	}
	return clone(r), nil
}

func (s *Store) Transition(_ context.Context, id string, from, to requests.Status, at time.Time, mutate func(*requests.Request)) (requests.Request, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.requests[id]
	if !ok {
		return requests.Request{}, requests.ErrNotFound
	}
	if !requests.CanTransition(from, to) {
		return requests.Request{}, requests.ErrInvalidTransition
	}
	if r.Status != from {
		return requests.Request{}, requests.ErrConflict
	}
	r = clone(r)
	r.Status = to
	r.UpdatedAt = at
	if to.IsFinal() {
		r.FinishedAt = at
	}
	r.Version++
	if mutate != nil {
		mutate(&r)
	}
	s.requests[id] = r
	return clone(r), nil
}

func (s *Store) Modify(_ context.Context, id string, mutate func(*requests.Request)) (requests.Request, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	old, ok := s.requests[id]
	if !ok {
		return requests.Request{}, requests.ErrNotFound
	}
	r := clone(old)
	if mutate != nil {
		mutate(&r)
	}
	if r.Status != old.Status {
		return requests.Request{}, requests.ErrStatusChange
	}
	r.Version = old.Version + 1
	r.UpdatedAt = s.now()
	s.requests[id] = r
	return clone(r), nil
}

// list returns copies of the requests matching keep, oldest first.
func (s *Store) list(keep func(requests.Request) bool) []requests.Request {
	out := []requests.Request{}
	for _, r := range s.requests {
		if keep(r) {
			out = append(out, clone(r))
		}
	}
	sort.Slice(out, func(i, j int) bool { return s.older(out[i], out[j]) })
	return out
}

func (s *Store) older(a, b requests.Request) bool {
	if !a.CreatedAt.Equal(b.CreatedAt) {
		return a.CreatedAt.Before(b.CreatedAt)
	}
	return s.order[a.ID] < s.order[b.ID]
}

func reverse(rs []requests.Request) []requests.Request {
	for i, j := 0, len(rs)-1; i < j; i, j = i+1, j-1 {
		rs[i], rs[j] = rs[j], rs[i]
	}
	return rs
}

func (s *Store) ListByRequester(_ context.Context, sub string) ([]requests.Request, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return reverse(s.list(func(r requests.Request) bool { return r.RequesterSub == sub })), nil
}

func (s *Store) ListByStatus(_ context.Context, st requests.Status) ([]requests.Request, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.list(func(r requests.Request) bool { return r.Status == st }), nil
}

func (s *Store) ListAll(_ context.Context) ([]requests.Request, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return reverse(s.list(func(requests.Request) bool { return true })), nil
}

func (s *Store) ListJiraPending(_ context.Context, now time.Time) ([]requests.Request, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.list(func(r requests.Request) bool {
		return (r.JiraKey == "" || len(r.JiraOutbox) > 0) && !r.JiraNextAttempt.After(now)
	}), nil
}

func (s *Store) AppendEvent(_ context.Context, e requests.Event) (requests.Event, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if e.At.IsZero() {
		e.At = s.now()
	}
	e.Seq = len(s.events[e.RequestID]) + 1
	s.nextEvt++
	s.events[e.RequestID] = append(s.events[e.RequestID], storedEvent{e: e, ord: s.nextEvt})
	return e, nil
}

func (s *Store) Events(_ context.Context, requestID string) ([]requests.Event, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []requests.Event{}
	for _, se := range s.events[requestID] {
		out = append(out, se.e)
	}
	return out, nil
}

func (s *Store) RecentEvents(_ context.Context, limit int) ([]requests.Event, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var all []storedEvent
	for _, list := range s.events {
		all = append(all, list...)
	}
	sort.Slice(all, func(i, j int) bool {
		if !all[i].e.At.Equal(all[j].e.At) {
			return all[i].e.At.After(all[j].e.At)
		}
		return all[i].ord > all[j].ord
	})
	if limit < 0 {
		limit = 0
	}
	if len(all) > limit {
		all = all[:limit]
	}
	out := make([]requests.Event, len(all))
	for i, se := range all {
		out[i] = se.e
	}
	return out, nil
}

// clone deep-copies the parts of a request that reference shared memory.
func clone(r requests.Request) requests.Request {
	if r.Fields != nil {
		r.Fields = cloneMap(r.Fields)
	}
	if r.JiraOutbox != nil {
		r.JiraOutbox = append([]requests.JiraOp(nil), r.JiraOutbox...)
	}
	return r
}

func cloneMap(m map[string]any) map[string]any {
	out := make(map[string]any, len(m))
	for k, v := range m {
		out[k] = cloneValue(v)
	}
	return out
}

func cloneValue(v any) any {
	switch x := v.(type) {
	case map[string]any:
		return cloneMap(x)
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = cloneValue(e)
		}
		return out
	default:
		return v
	}
}

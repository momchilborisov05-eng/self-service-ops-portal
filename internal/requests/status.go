// Package requests owns the request domain: the status state machine and,
// in later tasks, the service and the interfaces it consumes.
package requests

// Status is where a request is in its lifecycle.
type Status string

const (
	StatusSubmitted       Status = "submitted"
	StatusPendingApproval Status = "pending_approval"
	StatusApproved        Status = "approved"
	StatusRunning         Status = "running"
	StatusSucceeded       Status = "succeeded"
	StatusFailed          Status = "failed"
	StatusRejected        Status = "rejected"
	StatusCancelled       Status = "cancelled"
)

// AllStatuses lists every status in lifecycle order.
var AllStatuses = []Status{
	StatusSubmitted, StatusPendingApproval, StatusApproved, StatusRunning,
	StatusSucceeded, StatusFailed, StatusRejected, StatusCancelled,
}

var transitions = map[Status][]Status{
	StatusSubmitted:       {StatusPendingApproval, StatusApproved, StatusCancelled},
	StatusPendingApproval: {StatusApproved, StatusRejected, StatusCancelled},
	StatusApproved:        {StatusRunning, StatusCancelled},
	StatusRunning:         {StatusSucceeded, StatusFailed},
}

// CanTransition reports whether a request may move from one status to another.
func CanTransition(from, to Status) bool {
	for _, next := range transitions[from] {
		if next == to {
			return true
		}
	}
	return false
}

// IsFinal reports whether the status has no outgoing transition.
func (s Status) IsFinal() bool {
	return s.Valid() && len(transitions[s]) == 0
}

// Valid reports whether s is one of the eight known statuses.
func (s Status) Valid() bool {
	for _, v := range AllStatuses {
		if v == s {
			return true
		}
	}
	return false
}

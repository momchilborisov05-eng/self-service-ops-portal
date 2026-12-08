package requests

import "testing"

func TestCanTransitionExactEdges(t *testing.T) {
	type edge struct{ from, to Status }
	want := map[edge]bool{
		{StatusSubmitted, StatusPendingApproval}: true,
		{StatusSubmitted, StatusApproved}:        true,
		{StatusPendingApproval, StatusApproved}:  true,
		{StatusPendingApproval, StatusRejected}:  true,
		{StatusApproved, StatusRunning}:          true,
		{StatusRunning, StatusSucceeded}:         true,
		{StatusRunning, StatusFailed}:            true,
		{StatusSubmitted, StatusCancelled}:       true,
		{StatusPendingApproval, StatusCancelled}: true,
		{StatusApproved, StatusCancelled}:        true,
	}
	if len(AllStatuses) != 8 {
		t.Fatalf("AllStatuses has %d entries, want 8", len(AllStatuses))
	}
	pairs := 0
	for _, from := range AllStatuses {
		for _, to := range AllStatuses {
			pairs++
			if got := CanTransition(from, to); got != want[edge{from, to}] {
				t.Errorf("CanTransition(%s, %s) = %v, want %v", from, to, got, want[edge{from, to}])
			}
		}
	}
	if pairs != 64 {
		t.Fatalf("checked %d pairs, want 64", pairs)
	}
	if CanTransition("x", StatusApproved) || CanTransition(StatusSubmitted, "x") {
		t.Error("CanTransition accepted an unknown status")
	}
}

func TestIsFinal(t *testing.T) {
	final := map[Status]bool{StatusSucceeded: true, StatusFailed: true, StatusRejected: true, StatusCancelled: true}
	for _, s := range AllStatuses {
		if got := s.IsFinal(); got != final[s] {
			t.Errorf("%s.IsFinal() = %v, want %v", s, got, final[s])
		}
		if !s.Valid() {
			t.Errorf("%s.Valid() = false", s)
		}
	}
	if Status("x").Valid() {
		t.Error(`Status("x").Valid() = true`)
	}
	if Status("").Valid() {
		t.Error(`Status("").Valid() = true`)
	}
}

package policy

import (
	"errors"
	"testing"

	"github.com/momchilborisov05-eng/self-service-ops-portal/internal/auth"
	"github.com/momchilborisov05-eng/self-service-ops-portal/internal/catalog"
)

func TestNeedsApproval(t *testing.T) {
	c, err := catalog.Load("../../catalog/catalog.json")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	item := func(id string) catalog.Item {
		it, ok := c.Item(id)
		if !ok {
			t.Fatalf("catalog item %q not found", id)
		}
		return it
	}
	sometimes := catalog.Item{ID: "x", Approval: catalog.Approval{Rule: "sometimes"}}

	cases := []struct {
		name   string
		item   catalog.Item
		fields map[string]any
		want   bool
	}{
		{"access-request always", item("access-request"), map[string]any{"role": "read"}, true},
		{"restart staging", item("restart-service"), map[string]any{"environment": "staging"}, false},
		{"restart production", item("restart-service"), map[string]any{"environment": "production"}, true},
		{"restart environment missing", item("restart-service"), map[string]any{}, true},
		{"restart environment nil fields", item("restart-service"), nil, true},
		{"restart environment is a number", item("restart-service"), map[string]any{"environment": 5}, true},
		{"dev ttl 24", item("dev-environment"), map[string]any{"ttl_hours": 24}, false},
		{"dev ttl 24.0 float64", item("dev-environment"), map[string]any{"ttl_hours": 24.0}, false},
		{"dev ttl 25", item("dev-environment"), map[string]any{"ttl_hours": 25}, true},
		{"dev ttl string", item("dev-environment"), map[string]any{"ttl_hours": "12"}, true},
		{"dev ttl missing", item("dev-environment"), map[string]any{"name": "feature-x"}, true},
		{"dev ttl fractional", item("dev-environment"), map[string]any{"ttl_hours": 2.5}, true},
		{"rotate-secret always", item("rotate-secret"), map[string]any{}, true},
		{"unknown rule", sometimes, map[string]any{}, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := NeedsApproval(tc.item, tc.fields); got != tc.want {
				t.Errorf("NeedsApproval = %v, want %v", got, tc.want)
			}
		})
	}
}

var (
	alice = auth.Principal{Subject: "u-alice", Name: "Alice Petrova"}
	bob   = auth.Principal{Subject: "u-bob", Name: "Bob Ivanov", Groups: []string{auth.GroupApprovers}}
	carol = auth.Principal{Subject: "u-carol", Name: "Carol Dimitrova", Groups: []string{auth.GroupAdmins}}
	both  = auth.Principal{Subject: "u-dave", Groups: []string{auth.GroupApprovers, auth.GroupAdmins}}
)

func TestCanDecide(t *testing.T) {
	cases := []struct {
		name      string
		p         auth.Principal
		requester string
		want      error
	}{
		{"alice on bob's", alice, "u-bob", ErrForbidden},
		{"bob on alice's", bob, "u-alice", nil},
		{"bob on his own", bob, "u-bob", ErrSelfApproval},
		{"carol (admin only) on alice's", carol, "u-alice", ErrForbidden},
		{"approver+admin on own", both, "u-dave", ErrSelfApproval},
		{"approver+admin on alice's", both, "u-alice", nil},
		{"alice on her own", alice, "u-alice", ErrForbidden},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := CanDecide(tc.p, tc.requester); !errors.Is(got, tc.want) || (tc.want == nil && got != nil) {
				t.Errorf("CanDecide = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestCanViewCancel(t *testing.T) {
	cases := []struct {
		name         string
		p            auth.Principal
		requester    string
		view, cancel bool
	}{
		{"owner", alice, "u-alice", true, true},
		{"other requester", alice, "u-bob", false, false},
		{"approver", bob, "u-alice", true, false},
		{"admin", carol, "u-alice", true, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := CanView(tc.p, tc.requester); got != tc.view {
				t.Errorf("CanView = %v, want %v", got, tc.view)
			}
			if got := CanCancel(tc.p, tc.requester); got != tc.cancel {
				t.Errorf("CanCancel = %v, want %v", got, tc.cancel)
			}
		})
	}
}

func TestListAndAuditAccess(t *testing.T) {
	cases := []struct {
		name                  string
		p                     auth.Principal
		approvals, all, audit bool
	}{
		{"requester", alice, false, false, false},
		{"approver", bob, true, false, false},
		{"admin", carol, false, true, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := CanSeeApprovals(tc.p); got != tc.approvals {
				t.Errorf("CanSeeApprovals = %v, want %v", got, tc.approvals)
			}
			if got := CanSeeAll(tc.p); got != tc.all {
				t.Errorf("CanSeeAll = %v, want %v", got, tc.all)
			}
			if got := CanReadAudit(tc.p); got != tc.audit {
				t.Errorf("CanReadAudit = %v, want %v", got, tc.audit)
			}
		})
	}
}

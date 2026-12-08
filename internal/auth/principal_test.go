package auth

import "testing"

func TestPrincipalGroups(t *testing.T) {
	cases := []struct {
		name            string
		groups          []string
		in              string
		inWant          bool
		approver, admin bool
	}{
		{"no groups", nil, GroupApprovers, false, false, false},
		{"approver", []string{"approvers"}, GroupApprovers, true, true, false},
		{"admin", []string{"admins"}, GroupAdmins, true, false, true},
		{"both", []string{"approvers", "admins"}, GroupAdmins, true, true, true},
		{"case sensitive", []string{"Approvers", "ADMINS"}, GroupApprovers, false, false, false},
		{"not a substring match", []string{"approvers-eu"}, GroupApprovers, false, false, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := Principal{Subject: "u-x", Groups: tc.groups}
			if got := p.In(tc.in); got != tc.inWant {
				t.Errorf("In(%q) = %v, want %v", tc.in, got, tc.inWant)
			}
			if got := p.IsApprover(); got != tc.approver {
				t.Errorf("IsApprover() = %v, want %v", got, tc.approver)
			}
			if got := p.IsAdmin(); got != tc.admin {
				t.Errorf("IsAdmin() = %v, want %v", got, tc.admin)
			}
		})
	}
}

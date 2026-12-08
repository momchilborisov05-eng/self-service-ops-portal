// Package auth holds the authenticated principal.
package auth

const (
	GroupApprovers = "approvers"
	GroupAdmins    = "admins"
)

// Principal is the signed-in user, taken from a verified token.
type Principal struct {
	Subject string
	Name    string
	Email   string
	Groups  []string
}

// In reports whether the principal is in the group. The match is exact and
// case-sensitive.
func (p Principal) In(group string) bool {
	for _, g := range p.Groups {
		if g == group {
			return true
		}
	}
	return false
}

func (p Principal) IsApprover() bool { return p.In(GroupApprovers) }

func (p Principal) IsAdmin() bool { return p.In(GroupAdmins) }

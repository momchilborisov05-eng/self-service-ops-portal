// Package policy decides whether a request needs approval and who may see,
// decide or cancel it.
package policy

import (
	"errors"
	"math"

	"github.com/momchilborisov05-eng/self-service-ops-portal/internal/auth"
	"github.com/momchilborisov05-eng/self-service-ops-portal/internal/catalog"
)

var (
	ErrForbidden    = errors.New("forbidden")
	ErrSelfApproval = errors.New("cannot approve own request")
)

// NeedsApproval is fail-safe: a value it cannot read the way the rule expects
// (missing, wrong type, fractional) or a rule it does not know means approval
// is needed. Only a clearly satisfied auto-approve rule returns false.
func NeedsApproval(it catalog.Item, fields map[string]any) bool {
	a := it.Approval
	switch a.Rule {
	case catalog.RuleAutoIfEquals:
		s, ok := fields[a.Field].(string)
		return !ok || s != a.Value
	case catalog.RuleAutoIfAtMost:
		if a.Max == nil {
			return true
		}
		n, ok := wholeNumber(fields[a.Field])
		return !ok || n > *a.Max
	default:
		return true
	}
}

// wholeNumber reads an int, int64 or whole float64 as an int.
func wholeNumber(v any) (int, bool) {
	switch x := v.(type) {
	case int:
		return x, true
	case int64:
		return int(x), true
	case float64:
		if x != math.Trunc(x) || math.Abs(x) > 1<<53 {
			return 0, false
		}
		return int(x), true
	}
	return 0, false
}

// CanView: the requester, any approver, any admin.
func CanView(p auth.Principal, requesterSub string) bool {
	return p.Subject == requesterSub || p.IsApprover() || p.IsAdmin()
}

// CanDecide: only approvers, and never on their own request.
func CanDecide(p auth.Principal, requesterSub string) error {
	if !p.IsApprover() {
		return ErrForbidden
	}
	if p.Subject == requesterSub {
		return ErrSelfApproval
	}
	return nil
}

// CanCancel: the requester or an admin.
func CanCancel(p auth.Principal, requesterSub string) bool {
	return p.Subject == requesterSub || p.IsAdmin()
}

func CanSeeApprovals(p auth.Principal) bool { return p.IsApprover() }

func CanSeeAll(p auth.Principal) bool { return p.IsAdmin() }

func CanReadAudit(p auth.Principal) bool { return p.IsAdmin() }

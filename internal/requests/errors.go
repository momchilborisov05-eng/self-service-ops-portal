package requests

import (
	"errors"
	"sort"
	"strings"

	"github.com/momchilborisov05-eng/self-service-ops-portal/internal/catalog"
)

var (
	ErrNotFound          = errors.New("request not found")
	ErrConflict          = errors.New("request is not in the expected status")
	ErrInvalidTransition = errors.New("invalid status transition")
	ErrStatusChange      = errors.New("modify must not change the status")
)

// ValidationError reports the fields of a submission that failed validation.
type ValidationError struct {
	Fields catalog.FieldErrors
}

func (e *ValidationError) Error() string {
	names := make([]string, 0, len(e.Fields))
	for name := range e.Fields {
		names = append(names, name)
	}
	sort.Strings(names)
	return "invalid fields: " + strings.Join(names, ", ")
}

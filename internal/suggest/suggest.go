// Package suggest turns a free-text request into a suggested catalog item and
// field values: an offline keyword matcher, and the eval runner that measures
// any suggester against a labeled case file.
package suggest

import "context"

// Values of Result.Source.
const (
	SourceOffline = "offline"
	SourceClaude  = "claude"
)

// Result is a suggestion. CatalogItemID is "" when nothing matched. Fields is
// never nil, so it marshals to {} and a client can read it without a check.
type Result struct {
	CatalogItemID string         `json:"catalogItemId"`
	Fields        map[string]any `json:"fields"`
	Confidence    float64        `json:"confidence"`
	Explanation   string         `json:"explanation"`
	Source        string         `json:"source"` // SourceClaude | SourceOffline
}

// Suggester proposes a catalog item and field values for a request text.
// Implementations must be safe for concurrent use.
type Suggester interface {
	Suggest(ctx context.Context, text string) Result
}

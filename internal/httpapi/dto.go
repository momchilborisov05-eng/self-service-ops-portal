package httpapi

import (
	"time"

	"github.com/momchilborisov05-eng/self-service-ops-portal/internal/requests"
)

type personJSON struct {
	Sub  string `json:"sub"`
	Name string `json:"name"`
}

type jiraJSON struct {
	Key     string `json:"key"`
	Pending bool   `json:"pending"`
}

type rundeckJSON struct {
	ExecutionID string `json:"executionId"`
	Status      string `json:"status"`
}

// requestJSON is a request as clients see it. Version, the idempotency key
// and the Jira outbox state stay inside the server.
type requestJSON struct {
	ID            string         `json:"id"`
	CatalogItemID string         `json:"catalogItemId"`
	Title         string         `json:"title"`
	Fields        map[string]any `json:"fields"`
	Requester     personJSON     `json:"requester"`
	Status        string         `json:"status"`
	Jira          jiraJSON       `json:"jira"`
	Rundeck       rundeckJSON    `json:"rundeck"`
	CreatedAt     string         `json:"createdAt"`
	UpdatedAt     string         `json:"updatedAt"`
	StartedAt     string         `json:"startedAt,omitempty"`
	FinishedAt    string         `json:"finishedAt,omitempty"`
}

// eventJSON is one audit-trail entry. RequestTitle is set only on the items
// of GET /api/audit.
type eventJSON struct {
	RequestID    string     `json:"requestId"`
	RequestTitle string     `json:"requestTitle,omitempty"`
	Seq          int        `json:"seq"`
	At           string     `json:"at"`
	Actor        personJSON `json:"actor"`
	Action       string     `json:"action"`
	From         string     `json:"from"`
	To           string     `json:"to"`
	Comment      string     `json:"comment,omitempty"`
	Detail       string     `json:"detail,omitempty"`
}

type itemsJSON[T any] struct {
	Items []T `json:"items"`
}

type requestDetailJSON struct {
	Request requestJSON `json:"request"`
	Events  []eventJSON `json:"events"`
}

type statusJSON struct {
	Status string `json:"status"`
}

// timeJSON formats t as RFC 3339 in UTC, or "" for the zero time.
func timeJSON(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339Nano)
}

func toRequestJSON(r requests.Request) requestJSON {
	fields := r.Fields
	if fields == nil {
		fields = map[string]any{}
	}
	return requestJSON{
		ID:            r.ID,
		CatalogItemID: r.CatalogItemID,
		Title:         r.Title,
		Fields:        fields,
		Requester:     personJSON{Sub: r.RequesterSub, Name: r.RequesterName},
		Status:        string(r.Status),
		Jira:          jiraJSON{Key: r.JiraKey, Pending: r.JiraKey == "" || len(r.JiraOutbox) > 0},
		Rundeck:       rundeckJSON{ExecutionID: r.RundeckExecID, Status: r.RundeckStatus},
		CreatedAt:     timeJSON(r.CreatedAt),
		UpdatedAt:     timeJSON(r.UpdatedAt),
		StartedAt:     timeJSON(r.StartedAt),
		FinishedAt:    timeJSON(r.FinishedAt),
	}
}

func toRequestsJSON(rs []requests.Request) []requestJSON {
	out := make([]requestJSON, 0, len(rs))
	for _, r := range rs {
		out = append(out, toRequestJSON(r))
	}
	return out
}

func toEventJSON(e requests.Event) eventJSON {
	return eventJSON{
		RequestID: e.RequestID,
		Seq:       e.Seq,
		At:        timeJSON(e.At),
		Actor:     personJSON{Sub: e.ActorSub, Name: e.ActorName},
		Action:    e.Action,
		From:      string(e.From),
		To:        string(e.To),
		Comment:   e.Comment,
		Detail:    e.Detail,
	}
}

func toEventsJSON(es []requests.Event) []eventJSON {
	out := make([]eventJSON, 0, len(es))
	for _, e := range es {
		out = append(out, toEventJSON(e))
	}
	return out
}

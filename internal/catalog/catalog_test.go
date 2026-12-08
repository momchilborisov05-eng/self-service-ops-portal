package catalog

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

const repoCatalogPath = "../../catalog/catalog.json"

func loadRepo(t *testing.T) *Catalog {
	t.Helper()
	c, err := Load(repoCatalogPath)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	return c
}

func TestLoadRepoCatalog(t *testing.T) {
	c := loadRepo(t)
	var ids []string
	for _, it := range c.Items {
		ids = append(ids, it.ID)
	}
	want := []string{"access-request", "restart-service", "dev-environment", "rotate-secret"}
	if !reflect.DeepEqual(ids, want) {
		t.Fatalf("ids = %v, want %v", ids, want)
	}
	if _, ok := c.Item("restart-service"); !ok {
		t.Fatal("Item(restart-service) not found")
	}
	if _, ok := c.Item("nope"); ok {
		t.Fatal("Item(nope) found")
	}
}

func TestParseRejectsBadCatalog(t *testing.T) {
	ip := func(v int) *int { return &v }
	cases := []struct {
		name   string
		id     string
		mutate func(c *Catalog)
	}{
		{"duplicate item id", "restart-service", func(c *Catalog) {
			c.Items = append(c.Items, c.Items[1])
		}},
		{"field type date", "access-request", func(c *Catalog) {
			c.Items[0].Fields[0].Type = "date"
		}},
		{"enum without options", "access-request", func(c *Catalog) {
			c.Items[0].Fields[0].Options = nil
		}},
		{"alias target not in options", "restart-service", func(c *Catalog) {
			c.Items[1].Fields[1].Aliases["prod"] = "nowhere"
		}},
		{"auto_if_equals on missing field", "restart-service", func(c *Catalog) {
			c.Items[1].Approval.Field = "missing"
		}},
		{"auto_if_at_most on enum field", "dev-environment", func(c *Catalog) {
			c.Items[2].Approval.Field = "size"
		}},
		{"freeTextField names int field", "access-request", func(c *Catalog) {
			c.Items[0].FreeTextField = "duration_days"
		}},
		{"bad pattern", "dev-environment", func(c *Catalog) {
			c.Items[2].Fields[0].Pattern = "(["
		}},
		{"empty rundeck jobId", "rotate-secret", func(c *Catalog) {
			c.Items[3].Rundeck.JobID = ""
		}},
		{"empty jira requestTypeId", "rotate-secret", func(c *Catalog) {
			c.Items[3].Jira.RequestTypeID = ""
		}},
		{"auto_if_at_most without max", "dev-environment", func(c *Catalog) {
			c.Items[2].Approval.Max = nil
		}},
		{"min above max", "access-request", func(c *Catalog) {
			c.Items[0].Fields[3].Min = ip(100)
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := loadRepo(t)
			tc.mutate(c)
			data, err := json.Marshal(c)
			if err != nil {
				t.Fatal(err)
			}
			_, err = Parse(data)
			if err == nil {
				t.Fatal("Parse accepted a bad catalog")
			}
			if !strings.Contains(err.Error(), tc.id) {
				t.Fatalf("error %q does not mention item id %q", err, tc.id)
			}
		})
	}
}

func TestParseRejectsMalformedJSON(t *testing.T) {
	if _, err := Parse([]byte(`{"items": [`)); err == nil {
		t.Fatal("Parse accepted malformed JSON")
	}
	if _, err := Parse([]byte(`{"items": [], "extra": 1}`)); err == nil {
		t.Fatal("Parse accepted an unknown top-level key")
	}
}

func TestPublicHidesIntegrationDetails(t *testing.T) {
	c := loadRepo(t)
	data, err := json.Marshal(c.Public())
	if err != nil {
		t.Fatal(err)
	}
	s := string(data)
	if !strings.Contains(s, "duration_days") {
		t.Error("public catalog is missing duration_days")
	}
	for _, bad := range []string{"rundeck", "jobId", "jira", "requestTypeId", "keywords", "aliases"} {
		if strings.Contains(s, bad) {
			t.Errorf("public catalog contains %q", bad)
		}
	}
	// The source catalog must not have been modified by Public.
	it, _ := c.Item("restart-service")
	if f, _ := it.Field("environment"); len(f.Aliases) == 0 {
		t.Error("Public stripped aliases from the loaded catalog")
	}
}

func TestSummary(t *testing.T) {
	c := loadRepo(t)
	cases := []struct {
		item   string
		fields map[string]any
		want   string
	}{
		{"restart-service", map[string]any{"service": "checkout-api", "environment": "production", "reason": "x"}, "Restart a service: checkout-api / production"},
		{"dev-environment", map[string]any{"name": "feature-x", "ttl_hours": 4, "size": "M"}, "Temporary dev environment: feature-x / M"},
		{"access-request", map[string]any{"application": "billing-db", "role": "read", "justification": "needed for audit", "duration_days": 30}, "Access request: billing-db / read"},
		{"access-request", map[string]any{}, "Access request"},
	}
	for _, tc := range cases {
		it, _ := c.Item(tc.item)
		if got := it.Summary(tc.fields); got != tc.want {
			t.Errorf("Summary(%s) = %q, want %q", tc.item, got, tc.want)
		}
	}
}

func TestToOptions(t *testing.T) {
	got := ToOptions(map[string]any{"duration_days": 30, "role": "read", "ttl": 12.0})
	want := map[string]string{"duration_days": "30", "role": "read", "ttl": "12"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("ToOptions = %v, want %v", got, want)
	}
}

package suggest

import (
	"context"
	"encoding/json"
	"math"
	"reflect"
	"strings"
	"sync"
	"testing"
	"unicode/utf8"

	"github.com/momchilborisov05-eng/self-service-ops-portal/internal/catalog"
)

const tolerance = 1e-9

func loadTestCatalog(t *testing.T) *catalog.Catalog {
	t.Helper()
	c, err := catalog.Load("../../catalog/catalog.json")
	if err != nil {
		t.Fatalf("load catalog: %v", err)
	}
	return c
}

func suggest(t *testing.T, text string) Result {
	t.Helper()
	return NewOffline(loadTestCatalog(t)).Suggest(context.Background(), text)
}

func wantFields(t *testing.T, got Result, want map[string]any) {
	t.Helper()
	if !reflect.DeepEqual(got.Fields, want) {
		t.Fatalf("fields = %#v, want %#v", got.Fields, want)
	}
}

func wantConfidence(t *testing.T, got Result, want float64) {
	t.Helper()
	if math.Abs(got.Confidence-want) > tolerance {
		t.Fatalf("confidence = %v, want %v", got.Confidence, want)
	}
}

func TestOfflineRestartProd(t *testing.T) {
	text := "Please restart checkout-api in prod, it is not responding"
	got := suggest(t, text)
	if got.CatalogItemID != "restart-service" {
		t.Fatalf("item = %q", got.CatalogItemID)
	}
	wantFields(t, got, map[string]any{
		"service": "checkout-api", "environment": "production", "reason": text,
	})
	wantConfidence(t, got, 0.7)
	if got.Source != "offline" || SourceOffline != "offline" || SourceClaude != "claude" {
		t.Fatalf("source = %q", got.Source)
	}
	if got.Explanation != "Matched keywords: restart, not responding." {
		t.Fatalf("explanation = %q", got.Explanation)
	}
}

func TestOfflineDevEnv(t *testing.T) {
	got := suggest(t, "spin up a sandbox named feature-login for 12 hours, small")
	if got.CatalogItemID != "dev-environment" {
		t.Fatalf("item = %q", got.CatalogItemID)
	}
	wantFields(t, got, map[string]any{"name": "feature-login", "ttl_hours": 12, "size": "S"})
	wantConfidence(t, got, 0.7)
	if got.Explanation != "Matched keywords: sandbox, spin up." {
		t.Fatalf("explanation = %q", got.Explanation)
	}
}

func TestOfflineAccessDays(t *testing.T) {
	text := "I need read access to billing-db for 30 days for the audit"
	got := suggest(t, text)
	if got.CatalogItemID != "access-request" {
		t.Fatalf("item = %q", got.CatalogItemID)
	}
	wantFields(t, got, map[string]any{
		"application": "billing-db", "role": "read", "duration_days": 30, "justification": text,
	})
}

func TestOfflineDropsInvalid(t *testing.T) {
	got := suggest(t, "dev environment for 500 hours")
	if got.CatalogItemID != "dev-environment" {
		t.Fatalf("item = %q", got.CatalogItemID)
	}
	if _, ok := got.Fields["ttl_hours"]; ok {
		t.Fatalf("ttl_hours kept: %#v", got.Fields)
	}
}

func TestOfflineNoMatch(t *testing.T) {
	got := suggest(t, "What's for lunch?")
	if got.CatalogItemID != "" {
		t.Fatalf("item = %q", got.CatalogItemID)
	}
	wantConfidence(t, got, 0)
	if got.Explanation != "No catalog item matched. Pick one from the catalog." {
		t.Fatalf("explanation = %q", got.Explanation)
	}
	if got.Source != SourceOffline {
		t.Fatalf("source = %q", got.Source)
	}
	wantFields(t, got, map[string]any{})
}

func TestOfflineEmptyText(t *testing.T) {
	for _, text := range []string{"", "   ", "\n\t "} {
		got := suggest(t, text)
		if got.CatalogItemID != "" || got.Confidence != 0 || got.Fields == nil || len(got.Fields) != 0 {
			t.Fatalf("text %q: %#v", text, got)
		}
	}
}

func TestOfflineFieldsNeverNilAndMarshalToObject(t *testing.T) {
	// "sandbox" matches an item that has no free-text field and states no
	// other value; the other two texts match nothing.
	for _, text := range []string{"sandbox", "no idea", ""} {
		got := suggest(t, text)
		if got.Fields == nil {
			t.Fatalf("text %q: Fields is nil", text)
		}
		raw, err := json.Marshal(got)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(raw), `"fields":{}`) {
			t.Fatalf("text %q: json = %s", text, raw)
		}
	}
}

func TestOfflineConfidenceCapped(t *testing.T) {
	got := suggest(t, "restart reboot hanging, not responding, the service is down")
	if got.CatalogItemID != "restart-service" {
		t.Fatalf("item = %q", got.CatalogItemID)
	}
	wantConfidence(t, got, 0.9)
}

func TestOfflineTieGoesToCatalogOrder(t *testing.T) {
	// One keyword for access-request and one for restart-service.
	got := suggest(t, "restart, and I also need access")
	if got.CatalogItemID != "access-request" {
		t.Fatalf("item = %q", got.CatalogItemID)
	}
	wantConfidence(t, got, 0.5)
}

func TestOfflineHigherScoreBeatsCatalogOrder(t *testing.T) {
	got := suggest(t, "restart it, it is hanging. I do have access")
	if got.CatalogItemID != "restart-service" {
		t.Fatalf("item = %q", got.CatalogItemID)
	}
}

func TestOfflineExplanationFollowsCatalogKeywordOrder(t *testing.T) {
	// The text mentions the keywords in the opposite order to the catalog.
	got := suggest(t, "it is hanging and not responding, please restart")
	if got.Explanation != "Matched keywords: restart, not responding, hanging." {
		t.Fatalf("explanation = %q", got.Explanation)
	}
}

func TestOfflineWordBoundaries(t *testing.T) {
	t.Run("contraction is not a size", func(t *testing.T) {
		got := suggest(t, "I'm spinning up a sandbox, it's for the login work")
		if got.CatalogItemID != "dev-environment" {
			t.Fatalf("item = %q", got.CatalogItemID)
		}
		if _, ok := got.Fields["size"]; ok {
			t.Fatalf("size read from a contraction: %#v", got.Fields)
		}
	})
	t.Run("curly apostrophe is not a size", func(t *testing.T) {
		got := suggest(t, "I’m making a sandbox, it’s for the login work")
		if _, ok := got.Fields["size"]; ok {
			t.Fatalf("size read from a contraction: %#v", got.Fields)
		}
	})
	t.Run("non-prod is not production", func(t *testing.T) {
		got := suggest(t, "restart checkout-api in non-prod")
		if got.CatalogItemID != "restart-service" {
			t.Fatalf("item = %q", got.CatalogItemID)
		}
		if got.Fields["service"] != "checkout-api" {
			t.Fatalf("service = %v", got.Fields["service"])
		}
		if _, ok := got.Fields["environment"]; ok {
			t.Fatalf("environment read from non-prod: %#v", got.Fields)
		}
	})
	t.Run("possessive keeps the service", func(t *testing.T) {
		got := suggest(t, "checkout-api's pods are hanging")
		if got.CatalogItemID != "restart-service" {
			t.Fatalf("item = %q", got.CatalogItemID)
		}
		if got.Fields["service"] != "checkout-api" {
			t.Fatalf("service = %v", got.Fields["service"])
		}
	})
	t.Run("keyword inside a longer word", func(t *testing.T) {
		if got := suggest(t, "I restarted nothing and accessed nothing"); got.CatalogItemID != "" {
			t.Fatalf("item = %q", got.CatalogItemID)
		}
	})
	t.Run("alias inside a hyphenated name", func(t *testing.T) {
		got := suggest(t, "restart search-indexer in staging")
		if got.Fields["service"] != "search-indexer" {
			t.Fatalf("service = %v", got.Fields["service"])
		}
	})
	t.Run("start and end of text are boundaries", func(t *testing.T) {
		got := suggest(t, "prod")
		if got.CatalogItemID != "" {
			t.Fatalf("item = %q", got.CatalogItemID)
		}
		got = suggest(t, "restart live")
		if got.Fields["environment"] != "production" {
			t.Fatalf("environment = %v", got.Fields["environment"])
		}
	})
	t.Run("name inside rename is not a trigger", func(t *testing.T) {
		got := suggest(t, "sandbox to rename-me for 5 hours")
		if _, ok := got.Fields["name"]; ok {
			t.Fatalf("name read from rename: %#v", got.Fields)
		}
	})
}

func TestOfflineEnumLongestWins(t *testing.T) {
	// "admin" (5 chars) beats "read" (4 chars), whatever the order in the text.
	for _, text := range []string{
		"give me read and admin access for 5 days",
		"give me admin and read access for 5 days",
	} {
		if got := suggest(t, text).Fields["role"]; got != "admin" {
			t.Fatalf("%q: role = %v", text, got)
		}
	}
	// The alias "read only" (9 chars) beats the option "write" (5 chars).
	if got := suggest(t, "access, read only, not write, 5 days").Fields["role"]; got != "read" {
		t.Fatalf("role = %v", got)
	}
	// "dashboards" (alias, 10) beats "vpn" (3) although vpn comes first.
	if got := suggest(t, "access to vpn and the dashboards for 5 days").Fields["application"]; got != "grafana" {
		t.Fatalf("application = %v", got)
	}
}

func TestOfflineEnumTieEarliestWins(t *testing.T) {
	// "read" and "edit" are both 4 characters and map to different roles.
	if got := suggest(t, "access: read or edit, 5 days").Fields["role"]; got != "read" {
		t.Fatalf("role = %v", got)
	}
	if got := suggest(t, "access: edit or read, 5 days").Fields["role"]; got != "write" {
		t.Fatalf("role = %v", got)
	}
}

func TestOfflineDeterministic(t *testing.T) {
	// Aliases is a Go map: the result must not depend on its iteration order.
	o := NewOffline(loadTestCatalog(t))
	text := "Please restart notifications and checkout-api and search-indexer in stg and prod and live"
	first := o.Suggest(context.Background(), text)
	for i := 0; i < 200; i++ {
		if got := o.Suggest(context.Background(), text); !reflect.DeepEqual(got, first) {
			t.Fatalf("run %d differs: %#v vs %#v", i, got, first)
		}
	}
	if first.Fields["service"] != "search-indexer" {
		t.Fatalf("service = %v, want the longest option search-indexer", first.Fields["service"])
	}
}

func TestOfflineIntFields(t *testing.T) {
	cases := []struct {
		name, text string
		want       any
		present    bool
	}{
		{"days", "access for 30 days", 30, true},
		{"singular", "access for 1 day", 1, true},
		{"short d", "access for 14d", 14, true},
		{"no space", "access for 30days", 30, true},
		{"first match wins", "access for 7 days, maybe 30 days", 7, true},
		{"decimal is not read", "access for 2.5 days", nil, false},
		{"comma decimal is not read", "access for 2,5 days", nil, false},
		{"letter before digits", "access for v9 days", nil, false},
		{"huge number is left out", "access for 99999999999999999999999 days", nil, false},
		{"out of range is dropped", "access for 400 days", nil, false},
		{"unit inside a word", "access for 3 daylight", nil, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := suggest(t, tc.text)
			if got.CatalogItemID != "access-request" {
				t.Fatalf("item = %q", got.CatalogItemID)
			}
			v, ok := got.Fields["duration_days"]
			if ok != tc.present || (ok && v != tc.want) {
				t.Fatalf("duration_days = %#v (present %v), want %#v (present %v)", v, ok, tc.want, tc.present)
			}
		})
	}
	t.Run("hours forms", func(t *testing.T) {
		for text, want := range map[string]int{
			"sandbox for 6 hours": 6, "sandbox for 6 hrs": 6, "sandbox for 6hr": 6,
			"sandbox for 6 hour": 6, "sandbox for 6h": 6,
		} {
			if got := suggest(t, text).Fields["ttl_hours"]; got != want {
				t.Errorf("%q: ttl_hours = %v, want %d", text, got, want)
			}
		}
	})
}

func TestOfflinePatternTextField(t *testing.T) {
	t.Run("quotes and punctuation are removed", func(t *testing.T) {
		got := suggest(t, `sandbox called "Feature-Login", 4 hours`)
		if got.Fields["name"] != "feature-login" {
			t.Fatalf("name = %v", got.Fields["name"])
		}
	})
	t.Run("first token that matches the pattern wins", func(t *testing.T) {
		got := suggest(t, "sandbox named it, called my-box and named other-box")
		if got.Fields["name"] != "my-box" {
			t.Fatalf("name = %v", got.Fields["name"])
		}
	})
	t.Run("no token matches", func(t *testing.T) {
		got := suggest(t, "sandbox named x, called 9lives")
		if _, ok := got.Fields["name"]; ok {
			t.Fatalf("name kept: %#v", got.Fields)
		}
	})
	t.Run("colon after the trigger", func(t *testing.T) {
		got := suggest(t, "sandbox, name: tmp-xyz")
		if got.Fields["name"] != "tmp-xyz" {
			t.Fatalf("name = %v", got.Fields["name"])
		}
	})
	t.Run("trigger at the very end", func(t *testing.T) {
		got := suggest(t, "sandbox with the name")
		if _, ok := got.Fields["name"]; ok {
			t.Fatalf("name kept: %#v", got.Fields)
		}
	})
}

func TestOfflineFreeTextKeepsCaseAndCutsToRunes(t *testing.T) {
	long := "  Please RESTART checkout-api \U0001F525 не работи " +
		strings.Repeat("ж", 400) + "  "
	got := suggest(t, long)
	if got.CatalogItemID != "restart-service" {
		t.Fatalf("item = %q", got.CatalogItemID)
	}
	reason, ok := got.Fields["reason"].(string)
	if !ok {
		t.Fatalf("reason missing: %#v", got.Fields)
	}
	if n := utf8.RuneCountInString(reason); n != 300 {
		t.Fatalf("reason has %d code points, want 300", n)
	}
	if !utf8.ValidString(reason) {
		t.Fatal("reason is not valid UTF-8")
	}
	want := string([]rune(strings.TrimSpace(long))[:300])
	if reason != want {
		t.Fatalf("reason is not the original-case prefix of the text")
	}
	if !strings.HasPrefix(reason, "Please RESTART") {
		t.Fatalf("case was changed: %q", reason[:20])
	}
}

func TestOfflineInvalidUTF8Input(t *testing.T) {
	got := suggest(t, "please restart the thing \xff\xfe now")
	reason, _ := got.Fields["reason"].(string)
	if !utf8.ValidString(reason) {
		t.Fatalf("reason is not valid UTF-8: %q", reason)
	}
}

func TestOfflineConcurrentUse(t *testing.T) {
	o := NewOffline(loadTestCatalog(t))
	texts := []string{
		"restart checkout-api in prod, it is not responding",
		"spin up a sandbox named feature-login for 12 hours, small",
		"I need read access to billing-db for 30 days for the audit",
		"rotate the notifications secret in stg",
		"What's for lunch?",
	}
	want := make([]Result, len(texts))
	for i, s := range texts {
		want[i] = o.Suggest(context.Background(), s)
	}
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 50; i++ {
				for j, s := range texts {
					if got := o.Suggest(context.Background(), s); !reflect.DeepEqual(got, want[j]) {
						t.Errorf("text %q: %#v, want %#v", s, got, want[j])
						return
					}
				}
			}
		}()
	}
	wg.Wait()
}

func TestOfflineImplementsSuggester(t *testing.T) {
	var _ Suggester = NewOffline(loadTestCatalog(t))
}

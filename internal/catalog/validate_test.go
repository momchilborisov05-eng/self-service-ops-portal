package catalog

import (
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"testing"
)

type fieldCase struct {
	Name    string         `json:"name"`
	Item    string         `json:"item"`
	Fields  map[string]any `json:"fields"`
	Partial bool           `json:"partial"`
	Repeat  *struct {
		Field string `json:"field"`
		Char  string `json:"char"`
		Count int    `json:"count"`
	} `json:"repeat"`
	Errors map[string]ErrorCode `json:"errors"`
}

func TestSharedFieldCases(t *testing.T) {
	c := loadRepo(t)
	raw, err := os.ReadFile("../../testdata/field_cases.json")
	if err != nil {
		t.Fatal(err)
	}
	var file struct {
		Cases []fieldCase `json:"cases"`
	}
	if err := json.Unmarshal(raw, &file); err != nil {
		t.Fatal(err)
	}
	if len(file.Cases) < 22 {
		t.Fatalf("only %d shared cases, want at least 22", len(file.Cases))
	}
	for _, tc := range file.Cases {
		t.Run(tc.Name, func(t *testing.T) {
			it, ok := c.Item(tc.Item)
			if !ok {
				t.Fatalf("unknown item %q", tc.Item)
			}
			fields := tc.Fields
			if fields == nil {
				fields = map[string]any{}
			}
			if tc.Repeat != nil {
				fields[tc.Repeat.Field] = strings.Repeat(tc.Repeat.Char, tc.Repeat.Count)
			}
			var got FieldErrors
			if tc.Partial {
				got = it.ValidatePartial(fields)
			} else {
				got = it.Validate(fields)
			}
			want := FieldErrors(tc.Errors)
			if len(got) == 0 && len(want) == 0 {
				return
			}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("errors = %v, want %v", got, want)
			}
		})
	}
}

func TestNormalize(t *testing.T) {
	c := loadRepo(t)

	restart, _ := c.Item("restart-service")
	in := map[string]any{"environment": "Prod", "service": "CHECKOUT", "reason": "  stuck  ", "extra": "  keep  "}
	snapshot := map[string]any{"environment": "Prod", "service": "CHECKOUT", "reason": "  stuck  ", "extra": "  keep  "}
	got := restart.Normalize(in)
	want := map[string]any{"environment": "production", "service": "checkout-api", "reason": "stuck", "extra": "  keep  "}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Normalize = %v, want %v", got, want)
	}
	if !reflect.DeepEqual(in, snapshot) {
		t.Fatalf("Normalize mutated its input: %v", in)
	}

	dev, _ := c.Item("dev-environment")
	got = dev.Normalize(map[string]any{"size": "small", "ttl_hours": 12.0})
	want = map[string]any{"size": "S", "ttl_hours": 12}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Normalize = %#v, want %#v", got, want)
	}
	if errs := dev.Validate(map[string]any{"name": "feature-x", "size": "S", "ttl_hours": 12}); len(errs) != 0 {
		t.Fatalf("Validate rejected Normalize output ints: %v", errs)
	}

	// Values that cannot be mapped stay as they are.
	got = restart.Normalize(map[string]any{"environment": "moon", "reason": 5})
	want = map[string]any{"environment": "moon", "reason": 5}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Normalize = %#v, want %#v", got, want)
	}
}

func TestValidateDoesNotMutate(t *testing.T) {
	c := loadRepo(t)
	it, _ := c.Item("access-request")
	in := map[string]any{"application": "jira", "role": " read ", "justification": "  ok  ", "duration_days": "30", "extra": 1}
	snapshot := map[string]any{"application": "jira", "role": " read ", "justification": "  ok  ", "duration_days": "30", "extra": 1}
	it.Validate(in)
	it.ValidatePartial(in)
	if !reflect.DeepEqual(in, snapshot) {
		t.Fatalf("Validate mutated its input: %v", in)
	}
}

func TestIntBounds(t *testing.T) {
	c := loadRepo(t)
	it, _ := c.Item("access-request")
	base := func(v any) map[string]any {
		return map[string]any{"application": "crm", "role": "read", "justification": "needed for audit", "duration_days": v}
	}
	for _, tc := range []struct {
		v    any
		want ErrorCode
	}{
		{float64(1 << 54), "not_integer"},
		{float64(-(1 << 54)), "not_integer"},
		{int64(30), ""},
		{nil, "required"},
	} {
		got := it.Validate(base(tc.v))["duration_days"]
		if got != tc.want {
			t.Errorf("duration_days=%v: got %q, want %q", tc.v, got, tc.want)
		}
	}
}

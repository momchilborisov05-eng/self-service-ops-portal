// Package catalog loads and checks the request catalog and validates the
// field values a requester submits for a catalog item.
package catalog

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"strconv"
	"strings"
)

type FieldType string

const (
	TypeEnum FieldType = "enum"
	TypeText FieldType = "text"
	TypeInt  FieldType = "int"
)

// Approval rules.
const (
	RuleAlways       = "always"
	RuleAutoIfEquals = "auto_if_equals"
	RuleAutoIfAtMost = "auto_if_at_most"
)

type Field struct {
	Name      string            `json:"name"`
	Label     string            `json:"label"`
	Type      FieldType         `json:"type"`
	Required  bool              `json:"required"`
	Options   []string          `json:"options,omitempty"`
	Aliases   map[string]string `json:"aliases,omitempty"`
	Min       *int              `json:"min,omitempty"`
	Max       *int              `json:"max,omitempty"`
	MinLength *int              `json:"minLength,omitempty"`
	MaxLength *int              `json:"maxLength,omitempty"`
	Pattern   string            `json:"pattern,omitempty"`
	Unit      string            `json:"unit,omitempty"`
	Help      string            `json:"help,omitempty"`
}

type Approval struct {
	Rule  string `json:"rule"` // always | auto_if_equals | auto_if_at_most
	Field string `json:"field,omitempty"`
	Value string `json:"value,omitempty"`
	Max   *int   `json:"max,omitempty"`
}

type Jira struct {
	RequestTypeID string `json:"requestTypeId"`
	// Transitions maps a portal status to the Jira transition name.
	Transitions map[string]string `json:"transitions,omitempty"`
}

type Rundeck struct {
	JobID string `json:"jobId"`
}

type Item struct {
	ID            string   `json:"id"`
	Title         string   `json:"title"`
	Description   string   `json:"description"`
	Keywords      []string `json:"keywords,omitempty"`
	FreeTextField string   `json:"freeTextField,omitempty"`
	Fields        []Field  `json:"fields"`
	Approval      Approval `json:"approval"`
	Jira          Jira     `json:"jira"`
	Rundeck       Rundeck  `json:"rundeck"`
}

type Catalog struct {
	Items []Item `json:"items"`
}

type PublicItem struct {
	ID          string   `json:"id"`
	Title       string   `json:"title"`
	Description string   `json:"description"`
	Fields      []Field  `json:"fields"`
	Approval    Approval `json:"approval"`
}

type PublicCatalog struct {
	Items []PublicItem `json:"items"`
}

// Parse decodes and checks a catalog. Every error names the offending item.
func Parse(data []byte) (*Catalog, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	var c Catalog
	if err := dec.Decode(&c); err != nil {
		return nil, fmt.Errorf("catalog: decode: %w", err)
	}
	seen := map[string]bool{}
	for _, it := range c.Items {
		if it.ID == "" {
			return nil, fmt.Errorf("catalog: item %q: empty id", it.Title)
		}
		if seen[it.ID] {
			return nil, fmt.Errorf("catalog: item %q: duplicate id", it.ID)
		}
		seen[it.ID] = true
		if err := it.check(); err != nil {
			return nil, fmt.Errorf("catalog: item %q: %w", it.ID, err)
		}
	}
	return &c, nil
}

func Load(path string) (*Catalog, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("catalog: %w", err)
	}
	return Parse(data)
}

func (it Item) check() error {
	if it.Title == "" {
		return fmt.Errorf("empty title")
	}
	if it.Jira.RequestTypeID == "" {
		return fmt.Errorf("empty jira requestTypeId")
	}
	if it.Rundeck.JobID == "" {
		return fmt.Errorf("empty rundeck jobId")
	}
	names := map[string]bool{}
	for _, f := range it.Fields {
		if f.Name == "" {
			return fmt.Errorf("field with empty name")
		}
		if names[f.Name] {
			return fmt.Errorf("duplicate field %q", f.Name)
		}
		names[f.Name] = true
		if err := f.check(); err != nil {
			return fmt.Errorf("field %q: %w", f.Name, err)
		}
	}
	if it.FreeTextField != "" {
		f, ok := it.Field(it.FreeTextField)
		if !ok {
			return fmt.Errorf("freeTextField %q is not a field", it.FreeTextField)
		}
		if f.Type != TypeText {
			return fmt.Errorf("freeTextField %q is not a text field", it.FreeTextField)
		}
	}
	return it.checkApproval()
}

func (f Field) check() error {
	switch f.Type {
	case TypeEnum:
		if len(f.Options) == 0 {
			return fmt.Errorf("enum without options")
		}
		for alias, target := range f.Aliases {
			if !contains(f.Options, target) {
				return fmt.Errorf("alias %q targets %q, which is not in options", alias, target)
			}
		}
	case TypeText:
		if f.Pattern != "" {
			if _, err := regexp.Compile(f.Pattern); err != nil {
				return fmt.Errorf("bad pattern: %w", err)
			}
		}
		if f.MinLength != nil && f.MaxLength != nil && *f.MinLength > *f.MaxLength {
			return fmt.Errorf("minLength above maxLength")
		}
	case TypeInt:
		if f.Min != nil && f.Max != nil && *f.Min > *f.Max {
			return fmt.Errorf("min above max")
		}
	default:
		return fmt.Errorf("unknown type %q", f.Type)
	}
	return nil
}

func (it Item) checkApproval() error {
	a := it.Approval
	switch a.Rule {
	case RuleAlways:
		return nil
	case RuleAutoIfEquals:
		f, ok := it.Field(a.Field)
		if !ok {
			return fmt.Errorf("approval field %q is not a field", a.Field)
		}
		if a.Value == "" {
			return fmt.Errorf("approval rule %s needs a value", a.Rule)
		}
		if f.Type == TypeEnum && !contains(f.Options, a.Value) {
			return fmt.Errorf("approval value %q is not in the options of %q", a.Value, a.Field)
		}
	case RuleAutoIfAtMost:
		f, ok := it.Field(a.Field)
		if !ok {
			return fmt.Errorf("approval field %q is not a field", a.Field)
		}
		if f.Type != TypeInt {
			return fmt.Errorf("approval rule %s needs an int field, %q is %s", a.Rule, a.Field, f.Type)
		}
		if a.Max == nil {
			return fmt.Errorf("approval rule %s needs max", a.Rule)
		}
	default:
		return fmt.Errorf("unknown approval rule %q", a.Rule)
	}
	return nil
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

func (c *Catalog) Item(id string) (Item, bool) {
	for _, it := range c.Items {
		if it.ID == id {
			return it, true
		}
	}
	return Item{}, false
}

func (it Item) Field(name string) (Field, bool) {
	for _, f := range it.Fields {
		if f.Name == name {
			return f, true
		}
	}
	return Field{}, false
}

// Public is the catalog as the front end sees it: no Jira or Rundeck
// mapping, no keywords and no aliases. The loaded catalog is not modified.
func (c *Catalog) Public() PublicCatalog {
	out := PublicCatalog{Items: make([]PublicItem, 0, len(c.Items))}
	for _, it := range c.Items {
		fields := make([]Field, len(it.Fields))
		for i, f := range it.Fields {
			f.Aliases = nil
			fields[i] = f
		}
		out.Items = append(out.Items, PublicItem{
			ID: it.ID, Title: it.Title, Description: it.Description,
			Fields: fields, Approval: it.Approval,
		})
	}
	return out
}

// Summary is "<title>: <v1> / <v2>" built from the values of enum fields and
// pattern text fields, in field order; just the title when there are none.
func (it Item) Summary(fields map[string]any) string {
	var parts []string
	for _, f := range it.Fields {
		if f.Type != TypeEnum && !(f.Type == TypeText && f.Pattern != "") {
			continue
		}
		if s, ok := fields[f.Name].(string); ok && s != "" {
			parts = append(parts, s)
		}
	}
	if len(parts) == 0 {
		return it.Title
	}
	return it.Title + ": " + strings.Join(parts, " / ")
}

// ToOptions turns field values into the string map Rundeck expects.
func ToOptions(fields map[string]any) map[string]string {
	out := make(map[string]string, len(fields))
	for k, v := range fields {
		switch x := v.(type) {
		case string:
			out[k] = x
		case int:
			out[k] = strconv.Itoa(x)
		case int64:
			out[k] = strconv.FormatInt(x, 10)
		case float64:
			if n, ok := wholeInt(x); ok {
				out[k] = strconv.Itoa(n)
			} else {
				out[k] = strconv.FormatFloat(x, 'f', -1, 64)
			}
		case bool:
			out[k] = strconv.FormatBool(x)
		default:
			out[k] = fmt.Sprint(v)
		}
	}
	return out
}

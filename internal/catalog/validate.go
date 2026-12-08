package catalog

import (
	"math"
	"regexp"
	"strings"
	"sync"
	"unicode/utf8"
)

type ErrorCode string

const (
	ErrRequired    ErrorCode = "required"
	ErrUnknown     ErrorCode = "unknown"
	ErrNotInOpts   ErrorCode = "not_in_options"
	ErrNotInteger  ErrorCode = "not_integer"
	ErrTooSmall    ErrorCode = "too_small"
	ErrTooLarge    ErrorCode = "too_large"
	ErrTooShort    ErrorCode = "too_short"
	ErrTooLong     ErrorCode = "too_long"
	ErrPattern     ErrorCode = "pattern"
	ErrNotText     ErrorCode = "not_text"
	maxSafeInteger           = 1 << 53
)

// FieldErrors maps a field name to the first error found for it.
type FieldErrors map[string]ErrorCode

var patterns sync.Map // string -> *regexp.Regexp

func compiled(p string) *regexp.Regexp {
	if re, ok := patterns.Load(p); ok {
		return re.(*regexp.Regexp)
	}
	re := regexp.MustCompile(p) // Parse already compiled it
	patterns.Store(p, re)
	return re
}

// wholeInt reports v as an int when it has no fractional part and |v| <= 2^53.
func wholeInt(v float64) (int, bool) {
	if math.IsNaN(v) || math.IsInf(v, 0) || math.Trunc(v) != v || math.Abs(v) > maxSafeInteger {
		return 0, false
	}
	return int(v), true
}

// asInt accepts a whole float64 (what encoding/json produces) and Go integers
// (what Normalize produces). Strings and bools are not integers.
func asInt(v any) (int, bool) {
	switch x := v.(type) {
	case float64:
		return wholeInt(x)
	case int:
		return x, true
	case int64:
		return int(x), true
	case int32:
		return int(x), true
	}
	return 0, false
}

// Validate checks fields against the item. The result is empty when valid.
func (it Item) Validate(fields map[string]any) FieldErrors {
	return it.validate(fields, false)
}

// ValidatePartial is Validate without the "required" check, for forms that
// are still being filled in.
func (it Item) ValidatePartial(fields map[string]any) FieldErrors {
	return it.validate(fields, true)
}

func (it Item) validate(fields map[string]any, partial bool) FieldErrors {
	errs := FieldErrors{}
	for _, f := range it.Fields {
		v, present := fields[f.Name]
		if isEmpty(v, present, f.Type) {
			if f.Required && !partial {
				errs[f.Name] = ErrRequired
			}
			continue
		}
		if code := f.check1(v); code != "" {
			errs[f.Name] = code
		}
	}
	for k := range fields {
		if _, ok := it.Field(k); !ok {
			errs[k] = ErrUnknown
		}
	}
	return errs
}

// isEmpty: key missing, nil, or (for text and enum fields) a string that is
// blank after trimming. A blank string in an int field is not_integer instead.
func isEmpty(v any, present bool, t FieldType) bool {
	if !present || v == nil {
		return true
	}
	s, ok := v.(string)
	return ok && t != TypeInt && strings.TrimSpace(s) == ""
}

// check1 returns the first failing check for a non-empty value: type, then
// range or length, then pattern.
func (f Field) check1(v any) ErrorCode {
	switch f.Type {
	case TypeEnum:
		s, ok := v.(string)
		if !ok || !contains(f.Options, s) {
			return ErrNotInOpts
		}
	case TypeText:
		s, ok := v.(string)
		if !ok {
			return ErrNotText
		}
		s = strings.TrimSpace(s)
		n := utf8.RuneCountInString(s)
		if f.MinLength != nil && n < *f.MinLength {
			return ErrTooShort
		}
		if f.MaxLength != nil && n > *f.MaxLength {
			return ErrTooLong
		}
		if f.Pattern != "" && !compiled(f.Pattern).MatchString(s) {
			return ErrPattern
		}
	case TypeInt:
		n, ok := asInt(v)
		if !ok {
			return ErrNotInteger
		}
		if f.Min != nil && n < *f.Min {
			return ErrTooSmall
		}
		if f.Max != nil && n > *f.Max {
			return ErrTooLarge
		}
	}
	return ""
}

// Normalize returns a new map with text trimmed, enum values mapped through
// the options (case-insensitive) and aliases, and whole float64 turned into
// int. Values it cannot map and unknown keys are copied unchanged.
func (it Item) Normalize(fields map[string]any) map[string]any {
	out := make(map[string]any, len(fields))
	for k, v := range fields {
		out[k] = v
		f, ok := it.Field(k)
		if !ok {
			continue
		}
		switch f.Type {
		case TypeText:
			if s, ok := v.(string); ok {
				out[k] = strings.TrimSpace(s)
			}
		case TypeEnum:
			if s, ok := v.(string); ok {
				if mapped, ok := f.mapEnum(strings.TrimSpace(s)); ok {
					out[k] = mapped
				}
			}
		case TypeInt:
			if x, ok := v.(float64); ok {
				if n, ok := wholeInt(x); ok {
					out[k] = n
				}
			}
		}
	}
	return out
}

func (f Field) mapEnum(s string) (string, bool) {
	if contains(f.Options, s) {
		return s, true
	}
	for _, o := range f.Options {
		if strings.EqualFold(o, s) {
			return o, true
		}
	}
	for alias, target := range f.Aliases {
		if strings.EqualFold(alias, s) {
			return target, true
		}
	}
	return "", false
}

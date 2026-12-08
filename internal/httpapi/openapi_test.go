package httpapi

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

// The OpenAPI file is checked as text: the module has no YAML parser, and the
// file keeps paths at a 2-space and methods at a 4-space indent.

func readOpenAPI(t *testing.T) []string {
	t.Helper()
	data, err := os.ReadFile(openAPIFile)
	if err != nil {
		t.Fatalf("read %s: %v", openAPIFile, err)
	}
	return strings.Split(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n")
}

var pathLine = regexp.MustCompile(`^  /\S*:\s*$`)

func TestOpenAPIDocumentsEveryRoute(t *testing.T) {
	lines := readOpenAPI(t)
	for _, rt := range Routes() {
		path, _, _ := strings.Cut(rt.Path, "?")
		start := -1
		for i, l := range lines {
			if strings.TrimRight(l, " ") == "  "+path+":" {
				start = i
				break
			}
		}
		if start < 0 {
			t.Errorf("%s %s: no line %q", rt.Method, rt.Path, "  "+path+":")
			continue
		}
		want := "    " + strings.ToLower(rt.Method) + ":"
		found := false
		for _, l := range lines[start+1:] {
			if pathLine.MatchString(l) {
				break
			}
			if strings.TrimRight(l, " ") == want {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("%s %s: no %q under the path", rt.Method, rt.Path, want)
		}
	}
}

var (
	refLine       = regexp.MustCompile(`\$ref:\s*'#/components/([A-Za-z]+)/([A-Za-z0-9_]+)'`)
	sectionLine   = regexp.MustCompile(`^  ([A-Za-z]+):\s*$`)
	componentLine = regexp.MustCompile(`^    ([A-Za-z0-9_]+):\s*$`)
)

func TestOpenAPIRefsResolve(t *testing.T) {
	lines := readOpenAPI(t)
	defined := map[string]bool{}
	inComponents, section := false, ""
	for _, l := range lines {
		switch {
		case l == "components:":
			inComponents = true
			continue
		case inComponents && l != "" && !strings.HasPrefix(l, " "):
			inComponents = false
		}
		if !inComponents {
			continue
		}
		if m := sectionLine.FindStringSubmatch(l); m != nil {
			section = m[1]
		} else if m := componentLine.FindStringSubmatch(l); m != nil && section != "" {
			defined[section+"/"+m[1]] = true
		}
	}
	if len(defined) == 0 {
		t.Fatal("no components found")
	}
	refs := 0
	for i, l := range lines {
		for _, m := range refLine.FindAllStringSubmatch(l, -1) {
			refs++
			if !defined[m[1]+"/"+m[2]] {
				t.Errorf("line %d: $ref to undefined #/components/%s/%s", i+1, m[1], m[2])
			}
		}
		if strings.Contains(l, "$ref") && !refLine.MatchString(l) {
			t.Errorf("line %d: $ref not in the form '#/components/<section>/<name>': %s", i+1, l)
		}
	}
	if refs == 0 {
		t.Error("no $ref found")
	}
}

func TestOpenAPIHasNoTabs(t *testing.T) {
	for i, l := range readOpenAPI(t) {
		if strings.Contains(l, "\t") {
			t.Errorf("line %d has a tab", i+1)
		}
	}
}

func TestOpenAPIDocumentsEveryErrorCode(t *testing.T) {
	text := strings.Join(readOpenAPI(t), "\n")
	for _, code := range errorCodes() {
		if !strings.Contains(text, code) {
			t.Errorf("error code %q is not documented", code)
		}
	}
	for _, s := range []string{"Idempotency-Key", "Idempotent-Replayed", "X-Request-Id", "maximum: 500", "bearerFormat: JWT", "openapi: 3.1"} {
		if !strings.Contains(text, s) {
			t.Errorf("openapi.yaml does not mention %q", s)
		}
	}
}

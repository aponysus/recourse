package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func file(t *testing.T, data string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "policies.json")
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestFileToURL(t *testing.T) {
	before := file(t, `[
		{"key":{"namespace":"svc","name":"Write"}},
		{"key":{"namespace":"svc","name":"Read"},
		 "retry":{"max_attempts":2,"budget":{"name":"shared"}},
		 "hedge":{"enabled":true,"budget":{"name":"hedges"}}}
	]`)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `[
			{"key":{"namespace":"svc","name":"Read"},
			 "retry":{"max_attempts":5},
			 "hedge":{"enabled":true,"budget":{"name":" "}}},
			{"key":{"name":"Read"}}
		]`)
	}))
	defer server.Close()

	var out, stderr bytes.Buffer
	if code := run([]string{before, server.URL}, &out, &stderr); code != 1 {
		t.Fatalf("exit %d: %s", code, &stderr)
	}
	const want = `added "Read"
modified "svc.Read"
  retry.max_attempts: 2 -> 5
  retry.budget.name: "shared" -> ""
  hedge.budget.name: "hedges" -> " "
  WARNING: retry attempts increased
  WARNING: retry budget removed
  WARNING: hedge budget removed
removed "svc.Write"
`
	if out.String() != want {
		t.Errorf("unexpected diff:\n%s\nwant:\n%s", &out, want)
	}
}

func TestJSON(t *testing.T) {
	before := file(t, `[{"key":{"name":"Read"},"id":"v1","retry":{"max_attempts":5,"budget":{"name":"a"}}}]`)
	after := file(t, `[{"key":{"name":"Read"},"retry":{"budget":{"name":"b"}},"circuit":{"enabled":true}}]`)
	var out, stderr bytes.Buffer
	if code := run([]string{"-json", before, after}, &out, &stderr); code != 1 {
		t.Fatalf("exit %d: %s", code, &stderr)
	}
	var changes []change
	if err := json.Unmarshal(out.Bytes(), &changes); err != nil {
		t.Fatal(err)
	}
	if len(changes) != 1 || changes[0].Kind != "modified" || changes[0].Key.Name != "Read" || len(changes[0].Warnings) != 0 {
		t.Fatalf("unexpected changes: %s", &out)
	}
	fields := changes[0].Fields
	if len(fields) != 4 || fields[0].Path != "id" || fields[1].Path != "retry.max_attempts" ||
		fields[1].Before != 5.0 || fields[1].After != 3.0 || fields[2].Path != "retry.budget.name" ||
		fields[3].Path != "circuit.enabled" {
		t.Errorf("unexpected fields: %s", &out)
	}
}

func TestEquivalentSnapshots(t *testing.T) {
	before := file(t, `[{"key":{"name":"A"}},{"key":{"name":"B"},"retry":{"max_attempts":99}}]`)
	after := file(t, `[{"key":{"name":"B"},"retry":{"max_attempts":10}},{"key":{"name":"A"},"retry":{"max_attempts":3}}]`)
	var out, stderr bytes.Buffer
	if code := run([]string{"-json", before, after}, &out, &stderr); code != 0 || out.String() != "[]\n" {
		t.Fatalf("exit %d, stdout %q, stderr %q", code, &out, &stderr)
	}
}

func TestInvalidSource(t *testing.T) {
	valid := file(t, `[]`)
	for _, tc := range []struct{ data, message string }{
		{`null`, "expected a policy array"},
		{`[] []`, "exactly one"},
		{`[{}]`, "key.name"},
		{`[{"key":{"name":"A"}},{"key":{"name":"A"}}]`, "duplicate"},
		{`[{"key":{"name":"A"},"retry":{"jitter":"bad"}}]`, "retry.jitter"},
		{`[{"key":{"name":"A"},"retry":{"attempts":2}}]`, "unknown field"},
	} {
		var out, stderr bytes.Buffer
		code := run([]string{valid, file(t, tc.data)}, &out, &stderr)
		if code != 2 || out.Len() != 0 || !strings.Contains(stderr.String(), tc.message) {
			t.Errorf("input %s: exit %d, stdout %q, stderr %q", tc.data, code, &out, &stderr)
		}
	}
}

func TestHTTPError(t *testing.T) {
	server := httptest.NewServer(http.NotFoundHandler())
	defer server.Close()
	var out, stderr bytes.Buffer
	code := run([]string{server.URL, file(t, `[]`)}, &out, &stderr)
	if code != 2 || out.Len() != 0 || !strings.Contains(stderr.String(), "before: HTTP 404") {
		t.Fatalf("exit %d, stdout %q, stderr %q", code, &out, &stderr)
	}
}

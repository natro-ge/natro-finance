package connect

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"sort"
	"strings"
	"testing"
)

// The contract: every field of every answer of /connect/v1, written down in
// testdata/v1_fields.txt. What's in the file must still be in the answers, so a
// change anywhere in the app that drops or renames one fails here, before it's
// deployed, and not in Natro after. Fields only ever get added to a version: a
// real removal is /connect/v2, with v1 kept until what reads it has moved.
//
// A new field fails too until it's written down:
//
//	go test ./internal/connect -run TestContract -update

var update = flag.Bool("update", false, "write new fields into testdata/v1_fields.txt (it never removes one)")

const fieldsFile = "testdata/v1_fields.txt"

// fields lists the paths in a JSON answer: "until_pay.bills[].name".
func fields(prefix string, v any, into map[string]bool) {
	switch x := v.(type) {
	case map[string]any:
		for k, child := range x {
			path := k
			if prefix != "" {
				path = prefix + "." + k
			}
			into[path] = true
			fields(path, child, into)
		}
	case []any:
		for _, child := range x {
			fields(prefix+"[]", child, into)
		}
	}
}

func TestContract(t *testing.T) {
	w := newWorld(t)
	w.watch(now) // so /events has some
	questions := map[string]string{
		"events":        "/events?since=0",
		"about":         "/about",
		"position":      "/position",
		"habits":        "/habits",
		"afford":        "/afford?price=10000&by=2027-03",
		"spending":      "/spending?from=2026-08-01&to=2026-10-31",
		"transactions":  "/transactions?period=all",
		"purchase":      fmt.Sprintf("/transactions/%d", w.wolt200),
		"review":        "/review?period=2026-10",
		"budgets":       "/section/budgets",
		"subscriptions": "/section/subscriptions",
		"goals":         "/section/goals",
		"owed":          "/section/owed",
		"networth":      "/section/networth",
		"categories":    "/section/categories",
		"tags":          "/section/tags",
	}
	have := map[string]bool{}
	for name, target := range questions {
		var answer any
		if err := json.Unmarshal(w.raw(target, testToken).Body.Bytes(), &answer); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		found := map[string]bool{}
		fields("", answer, found)
		for path := range found {
			// A bank's name in this map is data, not a field.
			if !strings.Contains(path, "last_statement.") {
				have[name+": "+path] = true
			}
		}
	}

	// The writes' answers too (actions.go).
	w.writer(now)
	_, cash := w.post("cash", testWriteToken, `{"amount": "20", "what": "taxi"}`)
	_, note := w.post("note", testWriteToken, fmt.Sprintf(`{"transaction_id": %d, "note": "x"}`, w.wolt200))
	_, undone := w.post("undo", testWriteToken, fmt.Sprintf(`{"undo": %v}`, note["undo"]))
	for name, answer := range map[string]any{"actions/cash": cash, "actions/note": note, "actions/undo": undone} {
		found := map[string]bool{}
		fields("", answer, found)
		for path := range found {
			have[name+": "+path] = true
		}
	}

	written := map[string]bool{}
	if text, err := os.ReadFile(fieldsFile); err == nil {
		for _, line := range strings.Split(strings.ReplaceAll(string(text), "\r\n", "\n"), "\n") {
			if line = strings.TrimSpace(line); line != "" {
				written[line] = true
			}
		}
	} else if !os.IsNotExist(err) {
		t.Fatal(err)
	}

	var gone, added []string
	for path := range written {
		if !have[path] {
			gone = append(gone, path)
		}
	}
	for path := range have {
		if !written[path] {
			added = append(added, path)
		}
	}
	sort.Strings(gone)
	sort.Strings(added)
	if len(gone) > 0 {
		t.Errorf("fields of /connect/v1 are gone. Natro reads these: keep them, or make /connect/v2 and keep v1 until it moves.\n  %s", strings.Join(gone, "\n  "))
	}
	if len(added) == 0 {
		return
	}
	if !*update {
		t.Errorf("new fields in /connect/v1, not written down yet (go test ./internal/connect -run TestContract -update):\n  %s", strings.Join(added, "\n  "))
		return
	}
	for _, path := range added {
		written[path] = true
	}
	all := make([]string, 0, len(written))
	for path := range written {
		all = append(all, path)
	}
	sort.Strings(all)
	if err := os.MkdirAll("testdata", 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(fieldsFile, []byte(strings.Join(all, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

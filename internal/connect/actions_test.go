package connect

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"tuxa.ge/finance/internal/store"
)

const testWriteToken = "test-write-token-long-enough"

// writer is the world with the write door open, asking at when.
func (w *world) writer(when time.Time) {
	s := New(w.db, testToken)
	s.WriteToken = testWriteToken
	s.Now = func() time.Time { return when }
	w.h = s.Handler()
}

func (w *world) post(action, token, body string) (int, map[string]any) {
	w.t.Helper()
	r := httptest.NewRequest("POST", Prefix+"/actions/"+action, strings.NewReader(body))
	r.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	w.h.ServeHTTP(rec, r)
	var out map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return rec.Code, out
}

func TestOnlyTheWriteTokenWrites(t *testing.T) {
	w := newWorld(t)
	if code, _ := w.post("cash", testToken, `{"amount": "20"}`); code != 404 {
		t.Errorf("writes off: %d", code)
	}
	w.writer(now)
	if code, _ := w.post("cash", testToken, `{"amount": "20"}`); code != 401 {
		t.Errorf("the read token wrote: %d", code)
	}
	if rec := w.raw("/position", testWriteToken); rec.Code != 401 {
		t.Errorf("the write token read: %d", rec.Code)
	}
}

func TestCashByVoiceAndUndo(t *testing.T) {
	w := newWorld(t)
	w.writer(now)
	code, v := w.post("cash", testWriteToken, `{"amount": "20.00", "what": "taxi", "category": "Taxi"}`)
	if code != 200 {
		t.Fatalf("%d %v", code, v)
	}
	wantField(t, v, "-20.00", "transaction", "amount")
	wantField(t, v, "Taxi", "transaction", "category")
	if !strings.Contains(at(t, v, "said").(string), "taxi") {
		t.Errorf("said: %v", v)
	}
	id := int64(at(t, v, "transaction", "id").(float64))
	var by string
	if err := w.db.QueryRow(`SELECT by_who FROM connect_actions WHERE tx_id = ?`, id).Scan(&by); err != nil || by != "Natro" {
		t.Errorf("by: %q %v", by, err)
	}
	undo := int64(at(t, v, "undo").(float64))
	if code, v := w.post("undo", testWriteToken, fmt.Sprintf(`{"undo": %d}`, undo)); code != 200 {
		t.Fatalf("undo: %d %v", code, v)
	}
	if _, err := store.GetTransaction(w.ctx, w.db, id); err == nil {
		t.Error("the cash expense is still there")
	}
	if code, _ := w.post("undo", testWriteToken, fmt.Sprintf(`{"undo": %d}`, undo)); code != 400 {
		t.Errorf("undone twice: %d", code)
	}
	if code, v := w.post("cash", testWriteToken, `{"amount": "20", "category": "Nope"}`); code != 400 || len(at(t, v, "choices").([]any)) == 0 {
		t.Errorf("a wrong category: %d %v", code, v)
	}
}

func TestCategoryAndNoteAndTheirUndo(t *testing.T) {
	w := newWorld(t)
	w.writer(now)
	code, v := w.post("categorize", testWriteToken, fmt.Sprintf(`{"transaction_id": %d, "category": "Restaurants & Cafés", "rule": true}`, w.wolt200))
	if code != 200 {
		t.Fatalf("%d %v", code, v)
	}
	wantField(t, v, "Restaurants & Cafés", "transaction", "category")
	var rules int
	w.db.QueryRow(`SELECT COUNT(*) FROM rules WHERE pattern = 'WOLT' AND origin = 'user'`).Scan(&rules)
	if rules != 1 {
		t.Errorf("rules: %d", rules)
	}
	undo := int64(at(t, v, "undo").(float64))
	code, v = w.post("note", testWriteToken, fmt.Sprintf(`{"transaction_id": %d, "note": "Nino's birthday"}`, w.wolt200))
	wantField(t, v, "Nino's birthday", "transaction", "note")

	w.writer(now.Add(11 * time.Minute))
	if code, _ := w.post("undo", testWriteToken, fmt.Sprintf(`{"undo": %d}`, undo)); code != 400 {
		t.Errorf("undone too late: %d", code)
	}
	w.writer(now.Add(5 * time.Minute))
	code, v = w.post("undo", testWriteToken, fmt.Sprintf(`{"undo": %d}`, undo))
	wantField(t, v, "Food delivery", "transaction", "category")
	w.db.QueryRow(`SELECT COUNT(*) FROM rules WHERE pattern = 'WOLT' AND origin = 'user'`).Scan(&rules)
	if code != 200 || rules != 0 {
		t.Errorf("undo: %d, rules %d", code, rules)
	}
}

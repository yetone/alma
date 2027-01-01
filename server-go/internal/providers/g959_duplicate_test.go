package providers

import (
	"testing"
)

// G959: a create with an id that already exists answers 409 with a readable
// message, never the SQLite primary-key error, and leaves the row as it was.
func TestG959CreateDuplicateID(t *testing.T) {
	r := newRig(t)
	body := `{"id":"deepseek","name":"DeepSeek","type":"deepseek","apiKey":"","models":[],"enabled":true,"baseURL":"https://api.deepseek.com"}`
	w, err := r.do(t, "POST", "/api/providers", body)
	if err != nil || w.Code != 201 {
		t.Fatalf("first create: %v %d %s", err, w.Code, w.Body.String())
	}
	w, err = r.do(t, "POST", "/api/providers", body)
	if err != nil {
		t.Fatalf("duplicate create: %v", err)
	}
	if w.Code != 409 || w.Body.String() != `{"error":"Provider already exists"}` {
		t.Fatalf("duplicate create: %d %s", w.Code, w.Body.String())
	}
	var n int
	if err := r.db.QueryRow(`select count(*) from providers where id = 'deepseek'`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("rows after duplicate create: %d %v", n, err)
	}
}

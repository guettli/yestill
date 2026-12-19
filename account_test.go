package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestAdminExportsAndDeletesAChild(t *testing.T) {
	a := testApp(t)
	h := a.routes()
	admin, ac := newUser(t, a, "Papa")
	kid, kc := newUser(t, a, "Till")
	other, _ := newUser(t, a, "Lea")
	ts := time.Now().UTC().Format(time.RFC3339)
	for _, id := range []int64{kid.ID, other.ID} {
		for _, q := range []string{
			`INSERT INTO transcript(user_id, ts, role, text) VALUES (?, '` + ts + `', 'user', 'Ich hab einen Dall')`,
			`INSERT INTO memories(user_id, ts, text) VALUES (?, '` + ts + `', 'mag Bälle')`,
			`INSERT INTO game_log(user_id, ts, key, choice, correct) VALUES (?, '` + ts + `', 'k', 'x', 1)`,
		} {
			if _, err := a.db.db.Exec(q, id); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := a.db.setDayPhoto(kid.ID, dayKey(time.Now()), "image/jpeg", tinyJPEG); err != nil {
		t.Fatal(err)
	}
	req := func(method, path, body string) *http.Request {
		return httptest.NewRequest(method, path, strings.NewReader(body))
	}

	// Export: everything of this child, nothing of the other one, no passkeys.
	if rec := do(t, h, req("GET", "/api/admin/users/2/export", ""), kc); rec.Code != http.StatusForbidden {
		t.Fatalf("a child must not export: %d", rec.Code)
	}
	rec := do(t, h, req("GET", "/api/admin/users/2/export", ""), ac)
	if rec.Code != http.StatusOK {
		t.Fatalf("export: %d %s", rec.Code, rec.Body)
	}
	if cd := rec.Header().Get("Content-Disposition"); !strings.Contains(cd, `filename="yestill-Till-`) {
		t.Errorf("download name: %q", cd)
	}
	var exp map[string]json.RawMessage
	if err := json.Unmarshal(rec.Body.Bytes(), &exp); err != nil {
		t.Fatal(err)
	}
	body := rec.Body.String()
	for _, want := range []string{"Ich hab einen Dall", "mag Bälle", `"name": "Till"`} {
		if !strings.Contains(body, want) {
			t.Errorf("export lacks %q", want)
		}
	}
	for _, table := range exportTables {
		if _, ok := exp[table]; !ok {
			t.Errorf("export lacks table %s", table)
		}
	}
	var photos []map[string]any
	_ = json.Unmarshal(exp["day_photos"], &photos)
	if len(photos) != 1 || photos[0]["data"] == "" {
		t.Errorf("photo missing in export: %v", photos)
	}
	if strings.Contains(body, "Lea") || strings.Contains(body, "Till-cred") || strings.Contains(body, "handle") {
		t.Error("export contains another child or passkey data")
	}

	// Delete: the name must match, admins cannot be deleted.
	if rec := do(t, h, req("DELETE", "/api/admin/users/2", `{"name":"Tim"}`), ac); rec.Code != http.StatusBadRequest {
		t.Fatalf("wrong name: %d", rec.Code)
	}
	if rec := do(t, h, req("DELETE", "/api/admin/users/1", `{"name":"Papa"}`), ac); rec.Code != http.StatusBadRequest {
		t.Fatalf("deleting an admin (here: oneself): %d", rec.Code)
	}
	if rec := do(t, h, req("DELETE", "/api/admin/users/2", `{"name":"Till"}`), kc); rec.Code != http.StatusForbidden {
		t.Fatalf("a child must not delete: %d", rec.Code)
	}
	if rec := do(t, h, req("DELETE", "/api/admin/users/2", `{"name":" Till "}`), ac); rec.Code != http.StatusOK {
		t.Fatalf("delete: %d %s", rec.Code, rec.Body)
	}
	if rec := do(t, h, req("DELETE", "/api/admin/users/2", `{"name":"Till"}`), ac); rec.Code != http.StatusNotFound {
		t.Fatalf("delete twice: %d", rec.Code)
	}
	for _, table := range append([]string{"credentials", "sessions"}, exportTables...) {
		var n int
		if err := a.db.db.QueryRow(`SELECT COUNT(*) FROM `+table+` WHERE user_id = ?`, kid.ID).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n != 0 {
			t.Errorf("%s: %d rows of the deleted child left", table, n)
		}
	}
	var left int
	_ = a.db.db.QueryRow(`SELECT COUNT(*) FROM transcript WHERE user_id = ?`, other.ID).Scan(&left)
	if left != 1 {
		t.Errorf("the other child's data must stay: %d", left)
	}
	if rec := do(t, h, req("GET", "/api/me", ""), kc); rec.Code == http.StatusOK && strings.Contains(rec.Body.String(), "Till") {
		t.Error("the deleted child's session still works")
	}
	if _, err := a.db.userByID(admin.ID); err != nil {
		t.Error("the admin must stay")
	}
}

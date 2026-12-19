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
	if cd := rec.Header().Get("Content-Disposition"); !strings.Contains(cd, "attachment") || !strings.Contains(cd, "yestill-Till-") {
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

	// The ids of deleted children are not given out again, even the highest one.
	if rec := do(t, h, req("DELETE", "/api/admin/users/3", `{"name":"Lea"}`), ac); rec.Code != http.StatusOK {
		t.Fatalf("delete Lea: %d", rec.Code)
	}
	next, _ := newUser(t, a, "Max")
	if next.ID != 4 {
		t.Errorf("new user got id %d, want 4 (2 and 3 were deleted)", next.ID)
	}
}

func TestAdminDeleteNonASCIIName(t *testing.T) {
	a := testApp(t)
	h := a.routes()
	_, ac := newUser(t, a, "Papa")
	newUser(t, a, "Jürgen")
	rec := do(t, h, httptest.NewRequest("GET", "/api/admin/users/2/export", nil), ac)
	if cd := rec.Header().Get("Content-Disposition"); !strings.Contains(cd, "filename*=utf-8''yestill-J%C3%BCrgen-") {
		t.Errorf("download name: %q", cd)
	}
	if rec := do(t, h, httptest.NewRequest("DELETE", "/api/admin/users/2", strings.NewReader(`{"name":"Jürgen"}`)), ac); rec.Code != http.StatusOK {
		t.Fatalf("delete: %d %s", rec.Code, rec.Body)
	}
}

// Every table with child data must be exported (and deleted by cascade): a new migration
// must not be forgotten here.
func TestExportCoversEveryUserTable(t *testing.T) {
	a := testApp(t)
	rows, err := a.db.db.Query(`SELECT m.name FROM sqlite_master m JOIN pragma_table_info(m.name) c
		WHERE m.type = 'table' AND c.name = 'user_id' ORDER BY m.name`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var tables []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatal(err)
		}
		tables = append(tables, name)
	}
	rows.Close() // one connection only: close before the next query
	known := map[string]bool{"credentials": true, "sessions": true}
	for _, tbl := range exportTables {
		known[tbl] = true
	}
	if len(tables) < len(known) {
		t.Fatalf("found only %v", tables)
	}
	for _, name := range tables {
		if !known[name] {
			t.Errorf("table %s has a user_id but is not in exportTables", name)
		}
		var fk int
		if err := a.db.db.QueryRow(`SELECT COUNT(*) FROM pragma_foreign_key_list(?) WHERE "table" = 'users' AND on_delete = 'CASCADE'`, name).Scan(&fk); err != nil {
			t.Fatal(err)
		}
		if fk != 1 {
			t.Errorf("table %s: user_id must reference users ON DELETE CASCADE", name)
		}
	}
}

package main

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/go-webauthn/webauthn/webauthn"
	_ "modernc.org/sqlite"
)

const schema = `
CREATE TABLE IF NOT EXISTS users (
	id         INTEGER PRIMARY KEY,
	handle     BLOB NOT NULL UNIQUE,
	name       TEXT NOT NULL,
	approved   INTEGER NOT NULL DEFAULT 0,
	is_admin   INTEGER NOT NULL DEFAULT 0,
	profile    TEXT NOT NULL DEFAULT '',
	created_at TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS credentials (
	id      BLOB PRIMARY KEY,
	user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	data    TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS sessions (
	token      TEXT PRIMARY KEY,
	user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	expires_at TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS transcript (
	id      INTEGER PRIMARY KEY,
	user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	ts      TEXT NOT NULL,
	role    TEXT NOT NULL,
	text    TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS transcript_user_ts ON transcript(user_id, ts);
`

// migrations run once each, tracked by PRAGMA user_version. Append only.
var migrations = []string{
	`ALTER TABLE users ADD COLUMN lang TEXT NOT NULL DEFAULT 'de-DE'`,
	`ALTER TABLE users ADD COLUMN target_words TEXT NOT NULL DEFAULT '';
	 ALTER TABLE users ADD COLUMN tempo TEXT NOT NULL DEFAULT 'langsam';
	 ALTER TABLE users ADD COLUMN pause_seconds REAL NOT NULL DEFAULT 2.5;
	 ALTER TABLE users ADD COLUMN wait_seconds REAL NOT NULL DEFAULT 15;
	 ALTER TABLE transcript ADD COLUMN latency_ms INTEGER NOT NULL DEFAULT 0;`,
	`CREATE TABLE memories (
		id      INTEGER PRIMARY KEY,
		user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
		ts      TEXT NOT NULL,
		text    TEXT NOT NULL
	 );
	 CREATE INDEX memories_user ON memories(user_id, id);
	 CREATE TABLE summaries (
		id          INTEGER PRIMARY KEY,
		user_id     INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
		ts          TEXT NOT NULL,
		upto_id     INTEGER NOT NULL,
		parent_note TEXT NOT NULL,
		new_words   TEXT NOT NULL,
		turns       INTEGER NOT NULL,
		longest     TEXT NOT NULL
	 );
	 CREATE INDEX summaries_user ON summaries(user_id, id);
	 ALTER TABLE users ADD COLUMN use_memories INTEGER NOT NULL DEFAULT 1;`,
	`CREATE TABLE day_notes (
		user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
		day     TEXT NOT NULL,
		text    TEXT NOT NULL,
		PRIMARY KEY (user_id, day)
	 );
	 ALTER TABLE transcript ADD COLUMN unclear INTEGER NOT NULL DEFAULT 0;`,
	`ALTER TABLE users ADD COLUMN session_minutes INTEGER NOT NULL DEFAULT 10;`,
	`CREATE TABLE usage_daily (
		user_id       INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
		day           TEXT NOT NULL,
		turns         INTEGER NOT NULL DEFAULT 0,
		input_tokens  INTEGER NOT NULL DEFAULT 0,
		cache_read    INTEGER NOT NULL DEFAULT 0,
		cache_write   INTEGER NOT NULL DEFAULT 0,
		output_tokens INTEGER NOT NULL DEFAULT 0,
		tts_chars     INTEGER NOT NULL DEFAULT 0,
		stt_calls     INTEGER NOT NULL DEFAULT 0,
		PRIMARY KEY (user_id, day)
	 );
	 ALTER TABLE transcript ADD COLUMN stt_ms INTEGER NOT NULL DEFAULT 0;
	 ALTER TABLE transcript ADD COLUMN first_token_ms INTEGER NOT NULL DEFAULT 0;`,
	`ALTER TABLE transcript ADD COLUMN alert INTEGER NOT NULL DEFAULT 0;`,
	`CREATE TABLE game_cards (
		user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
		key     TEXT NOT NULL,
		skill   TEXT NOT NULL,
		level   INTEGER NOT NULL,
		box     INTEGER NOT NULL,
		due     TEXT NOT NULL,
		reps    INTEGER NOT NULL DEFAULT 0,
		lapses  INTEGER NOT NULL DEFAULT 0,
		correct INTEGER NOT NULL DEFAULT 0,
		last_ts TEXT NOT NULL,
		PRIMARY KEY (user_id, key)
	 );
	 CREATE TABLE game_log (
		id      INTEGER PRIMARY KEY,
		user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
		ts      TEXT NOT NULL,
		key     TEXT NOT NULL,
		choice  TEXT NOT NULL,
		correct INTEGER NOT NULL
	 );`,
	`CREATE TABLE feedback (
		id      INTEGER PRIMARY KEY,
		user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
		ts      TEXT NOT NULL,
		page    TEXT NOT NULL,
		text    TEXT NOT NULL,
		context TEXT NOT NULL,
		done    INTEGER NOT NULL DEFAULT 0
	 );
	 ALTER TABLE users ADD COLUMN show_feedback INTEGER NOT NULL DEFAULT 1;`,
	`CREATE TABLE day_photos (
		user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
		day     TEXT NOT NULL,
		mime    TEXT NOT NULL,
		data    BLOB NOT NULL,
		PRIMARY KEY (user_id, day)
	);`,
	// Ids of deleted users are never given out again (in-memory state may still use them).
	`CREATE TABLE deleted_users (id INTEGER PRIMARY KEY);`,
	// Answers the app recorded offline carry the app's event id: a resent batch counts once.
	`ALTER TABLE game_log ADD COLUMN event_id TEXT;
	 CREATE UNIQUE INDEX game_log_event ON game_log(user_id, event_id) WHERE event_id IS NOT NULL;`,
}

func migrate(db *sql.DB) error {
	var version int
	if err := db.QueryRow(`PRAGMA user_version`).Scan(&version); err != nil {
		return err
	}
	for i := version; i < len(migrations); i++ {
		tx, err := db.Begin()
		if err != nil {
			return err
		}
		if _, err := tx.Exec(migrations[i]); err != nil {
			tx.Rollback()
			return fmt.Errorf("migration %d: %w", i+1, err)
		}
		if _, err := tx.Exec(fmt.Sprintf(`PRAGMA user_version = %d`, i+1)); err != nil {
			tx.Rollback()
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}
	return nil
}

type store struct {
	db *sql.DB
}

type user struct {
	ID             int64  `json:"id"`
	Handle         []byte `json:"-"`
	Name           string `json:"name"`
	Approved       bool   `json:"approved"`
	IsAdmin        bool   `json:"isAdmin"`
	Profile        string `json:"profile"`
	Lang           string `json:"lang"`
	UseMemories    bool   `json:"useMemories"`    // memories of earlier conversations go into the prompt
	SessionMinutes int    `json:"sessionMinutes"` // after this, the goodbye button is highlighted (0 = never)
	ShowFeedback   bool   `json:"showFeedback"`   // feedback button on the child's pages
	// Per-child settings, edited by an admin.
	TargetWords  string    `json:"targetWords"`  // one word or short phrase per line
	Tempo        string    `json:"tempo"`        // speaking tempo of the voice, see tempos
	PauseSeconds float64   `json:"pauseSeconds"` // silence that ends a recording
	WaitSeconds  float64   `json:"waitSeconds"`  // how long to wait for the child to start
	CreatedAt    time.Time `json:"createdAt"`
	creds        []webauthn.Credential
}

func (u *user) WebAuthnID() []byte                         { return u.Handle }
func (u *user) WebAuthnName() string                       { return u.Name }
func (u *user) WebAuthnDisplayName() string                { return u.Name }
func (u *user) WebAuthnCredentials() []webauthn.Credential { return u.creds }

func openStore(path string) (*store, error) {
	db, err := sql.Open("sqlite", path+"?_pragma=foreign_keys(1)&_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_pragma=secure_delete(1)")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(schema); err != nil {
		return nil, err
	}
	if err := migrate(db); err != nil {
		return nil, err
	}
	return &store{db: db}, nil
}

func randomToken(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func now() string { return time.Now().UTC().Format(time.RFC3339) }

// createUser stores a new user with its first passkey. The very first user becomes an approved admin;
// everybody else waits for approval.
func (s *store) createUser(u *user, cred *webauthn.Credential) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	var count int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM users`).Scan(&count); err != nil {
		return err
	}
	u.IsAdmin = count == 0
	u.Approved = count == 0
	u.CreatedAt = time.Now().UTC()

	res, err := tx.Exec(`INSERT INTO users(id, handle, name, approved, is_admin, created_at)
		VALUES (MAX(COALESCE((SELECT MAX(id) FROM users), 0), COALESCE((SELECT MAX(id) FROM deleted_users), 0)) + 1, ?, ?, ?, ?, ?)`,
		u.Handle, u.Name, u.Approved, u.IsAdmin, u.CreatedAt.Format(time.RFC3339))
	if err != nil {
		return err
	}
	u.ID, err = res.LastInsertId()
	if err != nil {
		return err
	}
	data, err := json.Marshal(cred)
	if err != nil {
		return err
	}
	if _, err := tx.Exec(`INSERT INTO credentials(id, user_id, data) VALUES (?, ?, ?)`, cred.ID, u.ID, string(data)); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *store) updateCredential(userID int64, cred *webauthn.Credential) error {
	data, err := json.Marshal(cred)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(`UPDATE credentials SET data = ? WHERE id = ? AND user_id = ?`, string(data), cred.ID, userID)
	return err
}

const userCols = `id, handle, name, approved, is_admin, profile, lang, use_memories, session_minutes, show_feedback, target_words, tempo, pause_seconds, wait_seconds, created_at`

func scanUser(row interface{ Scan(...any) error }) (*user, error) {
	u := &user{}
	var created string
	if err := row.Scan(&u.ID, &u.Handle, &u.Name, &u.Approved, &u.IsAdmin, &u.Profile, &u.Lang, &u.UseMemories, &u.SessionMinutes, &u.ShowFeedback, &u.TargetWords, &u.Tempo, &u.PauseSeconds, &u.WaitSeconds, &created); err != nil {
		return nil, err
	}
	u.CreatedAt, _ = time.Parse(time.RFC3339, created)
	return u, nil
}

func (s *store) loadCreds(u *user) error {
	rows, err := s.db.Query(`SELECT data FROM credentials WHERE user_id = ?`, u.ID)
	if err != nil {
		return err
	}
	defer rows.Close()
	u.creds = nil
	for rows.Next() {
		var data string
		if err := rows.Scan(&data); err != nil {
			return err
		}
		var c webauthn.Credential
		if err := json.Unmarshal([]byte(data), &c); err != nil {
			return err
		}
		u.creds = append(u.creds, c)
	}
	return rows.Err()
}

func (s *store) userByHandle(handle []byte) (*user, error) {
	u, err := scanUser(s.db.QueryRow(`SELECT `+userCols+` FROM users WHERE handle = ?`, handle))
	if err != nil {
		return nil, err
	}
	return u, s.loadCreds(u)
}

func (s *store) userByID(id int64) (*user, error) {
	return scanUser(s.db.QueryRow(`SELECT `+userCols+` FROM users WHERE id = ?`, id))
}

func (s *store) listUsers() ([]*user, error) {
	rows, err := s.db.Query(`SELECT ` + userCols + ` FROM users ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*user{}
	for rows.Next() {
		u, err := scanUser(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

// userUpdate holds the fields an admin may change; nil means unchanged.
type userUpdate struct {
	Approved       *bool    `json:"approved"`
	IsAdmin        *bool    `json:"isAdmin"`
	Profile        *string  `json:"profile"`
	TargetWords    *string  `json:"targetWords"`
	Tempo          *string  `json:"tempo"`
	PauseSeconds   *float64 `json:"pauseSeconds"`
	WaitSeconds    *float64 `json:"waitSeconds"`
	UseMemories    *bool    `json:"useMemories"`
	SessionMinutes *int     `json:"sessionMinutes"`
	ShowFeedback   *bool    `json:"showFeedback"`
}

// updateUser applies upd. Returns sql.ErrNoRows for unknown ids.
func (s *store) updateUser(id int64, upd userUpdate) error {
	res, err := s.db.Exec(`UPDATE users SET
		approved      = COALESCE(?, approved),
		is_admin      = COALESCE(?, is_admin),
		profile       = COALESCE(?, profile),
		target_words  = COALESCE(?, target_words),
		tempo         = COALESCE(?, tempo),
		pause_seconds = COALESCE(?, pause_seconds),
		wait_seconds  = COALESCE(?, wait_seconds),
		use_memories  = COALESCE(?, use_memories),
		session_minutes = COALESCE(?, session_minutes),
		show_feedback = COALESCE(?, show_feedback)
		WHERE id = ?`, upd.Approved, upd.IsAdmin, upd.Profile, upd.TargetWords, upd.Tempo, upd.PauseSeconds, upd.WaitSeconds, upd.UseMemories, upd.SessionMinutes, upd.ShowFeedback, id)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

func (s *store) noUsers() (bool, error) {
	var n int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM users`).Scan(&n)
	return n == 0, err
}

func (s *store) deleteExpiredSessions() error {
	_, err := s.db.Exec(`DELETE FROM sessions WHERE expires_at < ?`, now())
	return err
}

const sessionTTL = 90 * 24 * time.Hour

func (s *store) createSession(userID int64) (string, error) {
	token := randomToken(32)
	_, err := s.db.Exec(`INSERT INTO sessions(token, user_id, expires_at) VALUES (?, ?, ?)`,
		token, userID, time.Now().Add(sessionTTL).UTC().Format(time.RFC3339))
	return token, err
}

func (s *store) userBySession(token string) (*user, error) {
	var userID int64
	var expires string
	err := s.db.QueryRow(`SELECT user_id, expires_at FROM sessions WHERE token = ?`, token).Scan(&userID, &expires)
	if err != nil {
		return nil, err
	}
	exp, _ := time.Parse(time.RFC3339, expires)
	if time.Now().After(exp) {
		_ = s.deleteSession(token)
		return nil, errors.New("session expired")
	}
	return s.userByID(userID)
}

func (s *store) deleteSession(token string) error {
	_, err := s.db.Exec(`DELETE FROM sessions WHERE token = ?`, token)
	return err
}

func (s *store) addTranscript(userID int64, role, text string, latency time.Duration) error {
	_, err := s.db.Exec(`INSERT INTO transcript(user_id, ts, role, text, latency_ms) VALUES (?, ?, ?, ?, ?)`,
		userID, now(), role, text, latency.Milliseconds())
	return err
}

// recentUtteranceLength estimates the child's typical utterance length in words from the last n
// utterances (a robust variant of the "mean length of utterance" speech therapists use): the median,
// ignoring outliers longer than 12 words (recognition errors, an adult talking). It returns 0 while
// there are fewer than 5 utterances.
func (s *store) recentUtteranceLength(userID int64, n int) (float64, error) {
	rows, err := s.db.Query(`SELECT text FROM transcript WHERE user_id = ? AND role = 'user' AND unclear = 0 ORDER BY id DESC LIMIT ?`, userID, n)
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	var lengths []int
	for rows.Next() {
		var t string
		if err := rows.Scan(&t); err != nil {
			return 0, err
		}
		if n := len(strings.Fields(t)); n > 0 && n <= 12 {
			lengths = append(lengths, n)
		}
	}
	if err := rows.Err(); err != nil {
		return 0, err
	}
	if len(lengths) < 5 {
		return 0, nil
	}
	sort.Ints(lengths)
	mid := len(lengths) / 2
	if len(lengths)%2 == 1 {
		return float64(lengths[mid]), nil
	}
	return float64(lengths[mid-1]+lengths[mid]) / 2, nil
}

type transcriptLine struct {
	TS        string `json:"ts"`
	Role      string `json:"role"`
	Text      string `json:"text"`
	LatencyMS int64  `json:"latencyMs,omitempty"`
	STTMS     int64  `json:"sttMs,omitempty"`
	TokenMS   int64  `json:"firstTokenMs,omitempty"`
	Unclear   bool   `json:"unclear,omitempty"` // the AI did not understand this utterance
	Alert     bool   `json:"alert,omitempty"`   // the parents should know about this
}

func (s *store) transcript(userID int64, limit int) ([]transcriptLine, error) {
	rows, err := s.db.Query(`SELECT ts, role, text, latency_ms, unclear, stt_ms, first_token_ms, alert FROM (
		SELECT id, ts, role, text, latency_ms, unclear, stt_ms, first_token_ms, alert FROM transcript WHERE user_id = ? ORDER BY id DESC LIMIT ?
	) ORDER BY id`, userID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []transcriptLine{}
	for rows.Next() {
		var l transcriptLine
		if err := rows.Scan(&l.TS, &l.Role, &l.Text, &l.LatencyMS, &l.Unclear, &l.STTMS, &l.TokenMS, &l.Alert); err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

func (s *store) turnsToday(userID int64) (int, error) {
	y, m, d := time.Now().In(appLocation).Date()
	start := time.Date(y, m, d, 0, 0, 0, 0, appLocation).UTC().Format(time.RFC3339)
	var n int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM transcript WHERE user_id = ? AND role IN ('user', 'tap') AND ts >= ?`, userID, start).Scan(&n)
	return n, err
}

type memory struct {
	ID   int64  `json:"id"`
	TS   string `json:"ts"`
	Text string `json:"text"`
}

type summaryRow struct {
	TS         string `json:"ts"`
	ParentNote string `json:"parentNote"`
	NewWords   string `json:"newWords"`
	Turns      int    `json:"turns"`
	Longest    string `json:"longest"`
}

// unsummarized returns the transcript lines after the last summary, the id of the last line and
// the progress mark it started from (for addSummary).
func (s *store) unsummarized(userID int64) ([]transcriptLine, int64, int64, error) {
	var upto int64
	if err := s.db.QueryRow(`SELECT COALESCE(MAX(upto_id), 0) FROM summaries WHERE user_id = ?`, userID).Scan(&upto); err != nil {
		return nil, 0, 0, err
	}
	rows, err := s.db.Query(`SELECT id, ts, role, text FROM transcript WHERE user_id = ? AND id > ? ORDER BY id LIMIT 400`, userID, upto)
	if err != nil {
		return nil, 0, 0, err
	}
	defer rows.Close()
	var out []transcriptLine
	var last int64
	for rows.Next() {
		var l transcriptLine
		if err := rows.Scan(&last, &l.TS, &l.Role, &l.Text); err != nil {
			return nil, 0, 0, err
		}
		out = append(out, l)
	}
	return out, last, upto, rows.Err()
}

// addSummary stores a summary covering the transcript up to uptoID; at is the conversation time.
func (s *store) addSummary(userID, fromID, uptoID int64, at string, sum summary, turns int, longest string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var done int64
	if err := tx.QueryRow(`SELECT COALESCE(MAX(upto_id), 0) FROM summaries WHERE user_id = ?`, userID).Scan(&done); err != nil {
		return err
	}
	if done != fromID || done >= uptoID {
		return nil // someone else summarized (part of) these lines meanwhile
	}
	ts := at
	for _, m := range sum.Memories {
		if m = strings.TrimSpace(m); m == "" {
			continue
		}
		if _, err := tx.Exec(`INSERT INTO memories(user_id, ts, text) VALUES (?, ?, ?)`, userID, ts, firstRunes(m, 300)); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(`INSERT INTO summaries(user_id, ts, upto_id, parent_note, new_words, turns, longest) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		userID, ts, uptoID, firstRunes(strings.TrimSpace(sum.ParentNote), 1000), firstRunes(strings.Join(sum.NewWords, ", "), 1000), turns, longest); err != nil {
		return err
	}
	return tx.Commit()
}

// memories returns the newest memories first.
func (s *store) memories(userID int64, limit int) ([]memory, error) {
	rows, err := s.db.Query(`SELECT id, ts, text FROM memories WHERE user_id = ? ORDER BY id DESC LIMIT ?`, userID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []memory{}
	for rows.Next() {
		var m memory
		if err := rows.Scan(&m.ID, &m.TS, &m.Text); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// summaries returns the newest summaries with content first.
func (s *store) summaries(userID int64, limit int) ([]summaryRow, error) {
	rows, err := s.db.Query(`SELECT ts, parent_note, new_words, turns, longest FROM summaries
		WHERE user_id = ? AND turns > 0 ORDER BY id DESC LIMIT ?`, userID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []summaryRow{}
	for rows.Next() {
		var r summaryRow
		if err := rows.Scan(&r.TS, &r.ParentNote, &r.NewWords, &r.Turns, &r.Longest); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *store) deleteMemory(id int64) error {
	_, err := s.db.Exec(`DELETE FROM memories WHERE id = ?`, id)
	return err
}

// lastTranscriptTime returns the time of the newest transcript line (zero if none).
func (s *store) lastTranscriptTime(userID int64) (time.Time, error) {
	var ts sql.NullString
	if err := s.db.QueryRow(`SELECT MAX(ts) FROM transcript WHERE user_id = ?`, userID).Scan(&ts); err != nil {
		return time.Time{}, err
	}
	if !ts.Valid {
		return time.Time{}, nil
	}
	return time.Parse(time.RFC3339, ts.String)
}

// dayKey is the calendar day in the app's time zone, e.g. "2026-12-15".
func dayKey(t time.Time) string {
	return t.In(appLocation).Format("2006-01-02")
}

// setDayNote stores what the parents tell about a day; an empty text removes it.
func (s *store) setDayNote(userID int64, day, text string) error {
	if strings.TrimSpace(text) == "" {
		_, err := s.db.Exec(`DELETE FROM day_notes WHERE user_id = ? AND day = ?`, userID, day)
		return err
	}
	_, err := s.db.Exec(`INSERT INTO day_notes(user_id, day, text) VALUES (?, ?, ?)
		ON CONFLICT(user_id, day) DO UPDATE SET text = excluded.text`, userID, day, strings.TrimSpace(text))
	return err
}

func (s *store) dayNote(userID int64, day string) (string, error) {
	var text string
	err := s.db.QueryRow(`SELECT text FROM day_notes WHERE user_id = ? AND day = ?`, userID, day).Scan(&text)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return text, err
}

// markLastUtteranceUnclear flags the child's newest utterance as not understood by the AI.
func (s *store) markLastUtteranceUnclear(userID int64) error {
	_, err := s.db.Exec(`UPDATE transcript SET unclear = 1 WHERE id =
		(SELECT MAX(id) FROM transcript WHERE user_id = ? AND role = 'user')`, userID)
	return err
}

// addAnswer stores the AI's answer with the turn's timings.
func (s *store) addAnswer(userID int64, text string, t timings) error {
	_, err := s.db.Exec(`INSERT INTO transcript(user_id, ts, role, text, latency_ms, stt_ms, first_token_ms) VALUES (?, ?, 'assistant', ?, ?, ?, ?)`,
		userID, now(), text, t.FirstAudio.Milliseconds(), t.STT.Milliseconds(), t.FirstToken.Milliseconds())
	return err
}

// markLastChildLineAlert flags the child's newest line (spoken or tapped) for the parents.
func (s *store) markLastChildLineAlert(userID int64) error {
	_, err := s.db.Exec(`UPDATE transcript SET alert = 1 WHERE id =
		(SELECT MAX(id) FROM transcript WHERE user_id = ? AND role IN ('user', 'tap'))`, userID)
	return err
}

// recentAlerts counts the flagged lines of the last days.
func (s *store) recentAlerts(userID int64, since time.Time) (int, error) {
	var n int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM transcript WHERE user_id = ? AND alert = 1 AND ts >= ?`,
		userID, since.UTC().Format(time.RFC3339)).Scan(&n)
	return n, err
}

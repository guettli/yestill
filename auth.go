package main

import (
	"crypto/rand"
	"crypto/subtle"
	"database/sql"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/webauthn"
)

// ceremonyStore keeps WebAuthn challenges between the begin and finish requests.
type ceremonyStore struct {
	mu sync.Mutex
	m  map[string]ceremony
}

type ceremony struct {
	session *webauthn.SessionData
	user    *user // only for registration
	expires time.Time
}

func newCeremonyStore() *ceremonyStore {
	return &ceremonyStore{m: map[string]ceremony{}}
}

func (c *ceremonyStore) put(cer ceremony) string {
	c.mu.Lock()
	defer c.mu.Unlock()
	for k, v := range c.m {
		if time.Now().After(v.expires) {
			delete(c.m, k)
		}
	}
	if len(c.m) >= maxCeremonies {
		return ""
	}
	key := randomToken(16)
	cer.expires = time.Now().Add(5 * time.Minute)
	c.m[key] = cer
	return key
}

func (c *ceremonyStore) take(key string) (ceremony, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	cer, ok := c.m[key]
	delete(c.m, key)
	if !ok || time.Now().After(cer.expires) {
		return ceremony{}, false
	}
	return cer, true
}

const maxCeremonies = 2000

const (
	sessionCookie  = "sf_session"
	ceremonyCookie = "sf_ceremony"
)

func (a *app) secureCookies() bool {
	return strings.HasPrefix(a.cfg.RPOrigin, "https://")
}

func (a *app) setCookie(w http.ResponseWriter, name, value string, maxAge time.Duration) {
	http.SetCookie(w, &http.Cookie{
		Name:     name,
		Value:    value,
		Path:     "/",
		MaxAge:   int(maxAge.Seconds()),
		HttpOnly: true,
		Secure:   a.secureCookies(),
		SameSite: http.SameSiteLaxMode,
	})
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

func httpError(w http.ResponseWriter, msg string, code int) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": msg})
}

func (a *app) registerBegin(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name       string `json:"name"`
		SetupToken string `json:"setupToken"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		httpError(w, "bad request", http.StatusBadRequest)
		return
	}
	req.Name = strings.TrimSpace(req.Name)
	if req.Name == "" || len(req.Name) > 60 {
		httpError(w, "Bitte einen Namen angeben (max. 60 Zeichen).", http.StatusBadRequest)
		return
	}
	empty, err := a.db.noUsers()
	if err != nil {
		httpError(w, "internal error", http.StatusInternalServerError)
		return
	}
	if empty && !a.firstRegistrationAllowed(req.SetupToken) {
		httpError(w, "Für den ersten Benutzer (Admin) wird der Einrichtungs-Code gebraucht.", http.StatusForbidden)
		return
	}
	handle := make([]byte, 32)
	_, _ = rand.Read(handle)
	u := &user{Handle: handle, Name: req.Name}

	creation, session, err := a.wa.BeginRegistration(u,
		webauthn.WithResidentKeyRequirement(protocol.ResidentKeyRequirementRequired),
	)
	if err != nil {
		log.Printf("register begin: %v", err)
		httpError(w, "internal error", http.StatusInternalServerError)
		return
	}
	key := a.ceremonies.put(ceremony{session: session, user: u})
	if key == "" {
		httpError(w, "busy, try again later", http.StatusServiceUnavailable)
		return
	}
	a.setCookie(w, ceremonyCookie, key, 5*time.Minute)
	writeJSON(w, creation)
}

func (a *app) registerFinish(w http.ResponseWriter, r *http.Request) {
	c, err := r.Cookie(ceremonyCookie)
	if err != nil {
		httpError(w, "no registration in progress", http.StatusBadRequest)
		return
	}
	cer, ok := a.ceremonies.take(c.Value)
	if !ok || cer.user == nil {
		httpError(w, "registration expired, please retry", http.StatusBadRequest)
		return
	}
	a.setCookie(w, ceremonyCookie, "", -time.Second)
	cred, err := a.wa.FinishRegistration(cer.user, *cer.session, r)
	if err != nil {
		log.Printf("register finish: %v", err)
		httpError(w, "Passkey konnte nicht gespeichert werden.", http.StatusBadRequest)
		return
	}
	if err := a.db.createUser(cer.user, cred); err != nil {
		log.Printf("create user: %v", err)
		httpError(w, "internal error", http.StatusInternalServerError)
		return
	}
	if err := a.startSession(w, cer.user.ID); err != nil {
		httpError(w, "internal error", http.StatusInternalServerError)
		return
	}
	writeJSON(w, cer.user)
}

func (a *app) loginBegin(w http.ResponseWriter, r *http.Request) {
	assertion, session, err := a.wa.BeginDiscoverableLogin()
	if err != nil {
		log.Printf("login begin: %v", err)
		httpError(w, "internal error", http.StatusInternalServerError)
		return
	}
	key := a.ceremonies.put(ceremony{session: session})
	if key == "" {
		httpError(w, "busy, try again later", http.StatusServiceUnavailable)
		return
	}
	a.setCookie(w, ceremonyCookie, key, 5*time.Minute)
	writeJSON(w, assertion)
}

func (a *app) loginFinish(w http.ResponseWriter, r *http.Request) {
	c, err := r.Cookie(ceremonyCookie)
	if err != nil {
		httpError(w, "no login in progress", http.StatusBadRequest)
		return
	}
	cer, ok := a.ceremonies.take(c.Value)
	if !ok {
		httpError(w, "login expired, please retry", http.StatusBadRequest)
		return
	}
	a.setCookie(w, ceremonyCookie, "", -time.Second)
	var found *user
	handler := func(rawID, userHandle []byte) (webauthn.User, error) {
		u, err := a.db.userByHandle(userHandle)
		if err != nil {
			return nil, err
		}
		found = u
		return u, nil
	}
	_, cred, err := a.wa.FinishPasskeyLogin(handler, *cer.session, r)
	if err != nil || found == nil {
		log.Printf("login finish: %v", err)
		httpError(w, "Anmeldung fehlgeschlagen.", http.StatusUnauthorized)
		return
	}
	if cred.Authenticator.CloneWarning {
		log.Printf("login: clone warning for user %d", found.ID)
	}
	if err := a.db.updateCredential(found.ID, cred); err != nil {
		log.Printf("update credential: %v", err)
	}
	if err := a.startSession(w, found.ID); err != nil {
		httpError(w, "internal error", http.StatusInternalServerError)
		return
	}
	writeJSON(w, found)
}

func (a *app) startSession(w http.ResponseWriter, userID int64) error {
	token, err := a.db.createSession(userID)
	if err != nil {
		log.Printf("create session: %v", err)
		return err
	}
	a.setCookie(w, sessionCookie, token, sessionTTL)
	return nil
}

func (a *app) logout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(sessionCookie); err == nil {
		_ = a.db.deleteSession(c.Value)
	}
	a.setCookie(w, sessionCookie, "", -time.Second)
	writeJSON(w, map[string]bool{"ok": true})
}

func (a *app) currentUser(r *http.Request) *user {
	c, err := r.Cookie(sessionCookie)
	if err != nil {
		return nil
	}
	u, err := a.db.userBySession(c.Value)
	if err != nil {
		if !errors.Is(err, sql.ErrNoRows) {
			log.Printf("session lookup: %v", err)
		}
		return nil
	}
	return u
}

func (a *app) me(w http.ResponseWriter, r *http.Request) {
	u := a.currentUser(r)
	if u == nil {
		httpError(w, "not logged in", http.StatusUnauthorized)
		return
	}
	writeJSON(w, u)
}

type userHandler func(w http.ResponseWriter, r *http.Request, u *user)

func (a *app) requireApproved(h userHandler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		u := a.currentUser(r)
		if u == nil {
			httpError(w, "not logged in", http.StatusUnauthorized)
			return
		}
		if !u.Approved {
			httpError(w, "Dein Zugang ist noch nicht freigeschaltet.", http.StatusForbidden)
			return
		}
		h(w, r, u)
	}
}

func (a *app) requireAdmin(h userHandler) http.HandlerFunc {
	return a.requireApproved(func(w http.ResponseWriter, r *http.Request, u *user) {
		if !u.IsAdmin {
			httpError(w, "forbidden", http.StatusForbidden)
			return
		}
		h(w, r, u)
	})
}

func (a *app) adminUsers(w http.ResponseWriter, r *http.Request, _ *user) {
	users, err := a.db.listUsers()
	if err != nil {
		httpError(w, "internal error", http.StatusInternalServerError)
		return
	}
	type adminUser struct {
		*user
		TodayNote     string `json:"todayNote"`
		YesterdayNote string `json:"yesterdayNote"`
		Alerts        int    `json:"alerts"` // flagged child lines in the last 7 days
		HasPhoto      bool   `json:"hasPhoto"`
	}
	out := make([]adminUser, 0, len(users))
	today, yesterday := dayKey(noonDaysAgo(time.Now(), 0)), dayKey(noonDaysAgo(time.Now(), 1))
	for _, u := range users {
		t, err := a.db.dayNote(u.ID, today)
		if err != nil {
			httpError(w, "internal error", http.StatusInternalServerError)
			return
		}
		y, err := a.db.dayNote(u.ID, yesterday)
		if err != nil {
			httpError(w, "internal error", http.StatusInternalServerError)
			return
		}
		alerts, err := a.db.recentAlerts(u.ID, time.Now().AddDate(0, 0, -7))
		if err != nil {
			httpError(w, "internal error", http.StatusInternalServerError)
			return
		}
		out = append(out, adminUser{user: u, TodayNote: t, YesterdayNote: y, Alerts: alerts, HasPhoto: a.todayPhoto(u.ID) != nil})
	}
	writeJSON(w, out)
}

func (a *app) adminUpdateUser(w http.ResponseWriter, r *http.Request, admin *user) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		httpError(w, "bad id", http.StatusBadRequest)
		return
	}
	var req userUpdate
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		httpError(w, "bad request", http.StatusBadRequest)
		return
	}
	if id == admin.ID && ((req.Approved != nil && !*req.Approved) || (req.IsAdmin != nil && !*req.IsAdmin)) {
		httpError(w, "Du kannst dich nicht selbst sperren.", http.StatusBadRequest)
		return
	}
	if req.Profile != nil && len(*req.Profile) > 8000 {
		httpError(w, "Profil zu lang (max. 8000 Zeichen).", http.StatusBadRequest)
		return
	}
	if msg := validateUpdate(req); msg != "" {
		httpError(w, msg, http.StatusBadRequest)
		return
	}
	if err := a.db.updateUser(id, req); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			httpError(w, "no such user", http.StatusNotFound)
			return
		}
		httpError(w, "internal error", http.StatusInternalServerError)
		return
	}
	writeJSON(w, map[string]bool{"ok": true})
}

func (a *app) adminTranscript(w http.ResponseWriter, r *http.Request, _ *user) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		httpError(w, "bad id", http.StatusBadRequest)
		return
	}
	lines, err := a.db.transcript(id, 200)
	if err != nil {
		httpError(w, "internal error", http.StatusInternalServerError)
		return
	}
	writeJSON(w, lines)
}

// firstRegistrationAllowed decides whether someone may create the very first (admin) account.
// It fails closed: without ADMIN_SETUP_TOKEN nobody may, except in FAKE_AI development mode.
func (a *app) firstRegistrationAllowed(token string) bool {
	if a.cfg.AdminSetupToken == "" {
		return a.cfg.FakeAI
	}
	return subtle.ConstantTimeCompare([]byte(token), []byte(a.cfg.AdminSetupToken)) == 1
}

func validateUpdate(u userUpdate) string {
	if u.TargetWords != nil && utf8.RuneCountInString(*u.TargetWords) > 2000 {
		return "Zu viele Zielwörter (max. 2000 Zeichen)."
	}
	if u.Tempo != nil {
		if _, ok := localeFor(defaultLang).Tempos[*u.Tempo]; !ok {
			return "Unbekanntes Sprechtempo."
		}
	}
	if u.PauseSeconds != nil && (*u.PauseSeconds < 0.5 || *u.PauseSeconds > 8) {
		return "Pause muss zwischen 0,5 und 8 Sekunden liegen."
	}
	if u.SessionMinutes != nil && (*u.SessionMinutes < 0 || *u.SessionMinutes > 120) {
		return "Übungszeit muss zwischen 0 und 120 Minuten liegen."
	}
	if u.WaitSeconds != nil && (*u.WaitSeconds < 3 || *u.WaitSeconds > 40) {
		return "Wartezeit muss zwischen 3 und 40 Sekunden liegen."
	}
	return ""
}

// requireLogin allows any logged-in user, approved or not (e.g. feedback while waiting).
func (a *app) requireLogin(h userHandler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		u := a.currentUser(r)
		if u == nil {
			httpError(w, "not logged in", http.StatusUnauthorized)
			return
		}
		h(w, r, u)
	}
}

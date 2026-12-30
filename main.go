// yestill ("Sprechfreund"): a voice conversation partner that helps a child practise speaking.
//
// Pipeline per turn: browser records audio -> speech-to-text -> chat model -> text-to-speech (all OpenAI) -> browser plays.
package main

import (
	"embed"
	"time"
	_ "time/tzdata"

	"io/fs"
	"log"
	"net/http"
	"os"
	"strconv"
	"strings"

	"github.com/go-webauthn/webauthn/webauthn"
)

//go:embed web
var webFS embed.FS

type config struct {
	ListenAddr           string
	RPID                 string
	RPOrigin             string
	DBPath               string
	ChatModel            string
	ReasoningEffort      string // "low"; empty: the model default
	OpenAIKey            string
	STTModel             string
	TTSModel             string
	TTSVoice             string
	MaxTurnsPerDay       int
	MaxSTTPerDay         int
	RetentionDays        int // conversations and game answers older than this are deleted; 0 = never
	ConversationMaxTurns int
	FakeAI               bool
	AdminSetupToken      string
	SummaryIdle          time.Duration // a conversation quiet this long gets summarized
}

func env(key, def string) string {
	v := os.Getenv(key)
	if v == "" {
		return def
	}
	return v
}

func envInt(key string, def int) int {
	v, err := strconv.Atoi(os.Getenv(key))
	if err != nil {
		return def
	}
	return v
}

func loadConfig() config {
	return config{
		ListenAddr:           env("LISTEN_ADDR", ":8080"),
		RPID:                 env("RP_ID", "localhost"),
		RPOrigin:             env("RP_ORIGIN", "http://localhost:8080"),
		DBPath:               env("DB_PATH", "sprechfreund.db"),
		ChatModel:            env("CHAT_MODEL", "gpt-6.2-sol"),
		ReasoningEffort:      env("REASONING_EFFORT", "low"),
		OpenAIKey:            os.Getenv("OPENAI_API_KEY"),
		STTModel:             env("STT_MODEL", "gpt-4o-transcribe"),
		TTSModel:             env("TTS_MODEL", "gpt-4o-mini-tts"),
		TTSVoice:             env("TTS_VOICE", "coral"),
		MaxTurnsPerDay:       envInt("MAX_TURNS_PER_DAY", 300),
		MaxSTTPerDay:         envInt("MAX_STT_PER_DAY", 600),
		RetentionDays:        envInt("RETENTION_DAYS", 365),
		ConversationMaxTurns: envInt("CONVERSATION_MAX_TURNS", 15),
		FakeAI:               os.Getenv("FAKE_AI") == "1",
		AdminSetupToken:      os.Getenv("ADMIN_SETUP_TOKEN"),
		SummaryIdle:          time.Duration(envInt("SUMMARY_IDLE_SECONDS", 600)) * time.Second,
	}
}

type app struct {
	cfg        config
	db         *store
	wa         *webauthn.WebAuthn
	ceremonies *ceremonyStore
	talk       *talker
	backoff    *summaryBackoff
	sayLimit   *rateLimiter
	games      *gamer
	// feedbackLimit keeps one account from flooding the feedback (and paid dictation).
	feedbackLimit *rateLimiter
}

// appLocation is the time zone of the families using the app (TZ, default Europe/Berlin).
// The container has no zoneinfo, hence the embedded time/tzdata.
var appLocation = time.UTC

func main() {
	cfg := loadConfig()
	if loc, err := time.LoadLocation(env("TZ", "Europe/Berlin")); err == nil {
		appLocation = loc
	}
	if len(os.Args) > 1 && os.Args[1] == "-eval" {
		// Check the prompt against the real model (see eval.go).
		if err := runEval(cfg, max(1, envInt("EVAL_RUNS", 3)), os.Stdout, "."); err != nil {
			log.Fatal(err)
		}
		return
	}
	talk, err := newTalkerFromConfig(cfg)
	if err != nil {
		log.Fatal(err)
	}

	db, err := openStore(cfg.DBPath)
	if err != nil {
		log.Fatal(err)
	}

	wa, err := webauthn.New(&webauthn.Config{
		RPID:          cfg.RPID,
		RPDisplayName: "Sprechfreund",
		RPOrigins:     strings.Split(cfg.RPOrigin, ","),
	})
	if err != nil {
		log.Fatal(err)
	}

	a := &app{
		cfg:           cfg,
		db:            db,
		wa:            wa,
		ceremonies:    newCeremonyStore(),
		talk:          talk,
		backoff:       newSummaryBackoff(),
		sayLimit:      newRateLimiter(30, time.Minute),
		games:         newGamer(),
		feedbackLimit: newRateLimiter(20, time.Hour),
	}

	log.Printf("listening on %s (RP_ID=%s, origin=%s, model=%s, fakeAI=%v)", cfg.ListenAddr, cfg.RPID, cfg.RPOrigin, cfg.ChatModel, cfg.FakeAI)
	if cfg.AdminSetupToken == "" {
		log.Println("warning: ADMIN_SETUP_TOKEN is not set; the first (admin) account cannot be registered (allowed only with FAKE_AI=1)")
	}
	go a.janitor()
	go a.summaryLoop()
	banks() // the games for the app, built before serving (their randomness is seeded, see rnd)
	srv := &http.Server{
		Addr:              cfg.ListenAddr,
		Handler:           a.routes(),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       90 * time.Second,
		IdleTimeout:       120 * time.Second,
	}
	log.Fatal(srv.ListenAndServe())
}

func newTalkerFromConfig(cfg config) (*talker, error) {
	if cfg.FakeAI {
		f := newFakeAI()
		return newTalker(cfg, f, f, f), nil
	}
	if cfg.OpenAIKey == "" {
		// Start anyway so admins can register and set up profiles; every turn reports the problem.
		log.Println("warning: OPENAI_API_KEY is not set; spoken turns will fail (FAKE_AI=1 runs without AI services)")
		u := unconfiguredAI{}
		return newTalker(cfg, u, u, u), nil
	}
	audio := &openAIAudio{
		key:      cfg.OpenAIKey,
		sttModel: cfg.STTModel,
		ttsModel: cfg.TTSModel,
		voice:    cfg.TTSVoice,
		http:     &http.Client{Timeout: 60 * time.Second},
	}
	return newTalker(cfg, audio, audio, newOpenAIChat(cfg)), nil
}

func (a *app) routes() http.Handler {
	static, err := fs.Sub(webFS, "web")
	if err != nil {
		panic(err)
	}

	mux := http.NewServeMux()
	mux.Handle("GET /", http.FileServerFS(static))

	authLimit := newRateLimiter(30, time.Minute)
	mux.HandleFunc("POST /auth/register/begin", authLimit.wrap(a.registerBegin))
	mux.HandleFunc("POST /auth/register/finish", authLimit.wrap(a.registerFinish))
	mux.HandleFunc("POST /auth/login/begin", authLimit.wrap(a.loginBegin))
	mux.HandleFunc("POST /auth/login/finish", authLimit.wrap(a.loginFinish))
	mux.HandleFunc("POST /auth/logout", a.logout)
	mux.HandleFunc("GET /api/me", a.me)

	mux.HandleFunc("POST /api/turn", a.requireApproved(a.turn))
	mux.HandleFunc("POST /api/reset", a.requireApproved(a.reset))
	mux.HandleFunc("GET /api/topics", a.requireApproved(a.topics))
	mux.HandleFunc("GET /api/cues", a.requireApproved(a.cues))
	mux.HandleFunc("POST /api/say", a.requireApproved(a.say))
	mux.HandleFunc("GET /api/game/skills", a.requireApproved(a.gameSkillsList))
	mux.HandleFunc("GET /api/game/next", a.requireApproved(a.gameNext))
	mux.HandleFunc("POST /api/game/answer", a.requireApproved(a.gameAnswer))
	mux.HandleFunc("POST /api/game/spoken", a.requireApproved(a.gameSpoken))
	mux.HandleFunc("GET /api/game/cues", a.requireApproved(a.gameCues))
	mux.HandleFunc("GET /api/game/picker-cues", a.requireApproved(a.gamePickerCues))
	mux.HandleFunc("GET /api/game/cards", a.requireApproved(a.gameCardsList))
	mux.HandleFunc("POST /api/game/events", a.requireApproved(a.gameEvents))
	mux.HandleFunc("GET /api/content/manifest", a.requireApproved(a.contentManifest))
	mux.HandleFunc("GET /api/content/bank/{skill}", a.requireApproved(a.contentBank))
	mux.HandleFunc("GET /api/admin/users/{id}/games", a.requireAdmin(a.adminGameProgress))
	mux.HandleFunc("POST /api/admin/selftest", a.requireAdmin(a.adminSelftest))
	mux.HandleFunc("POST /api/feedback", a.requireLogin(a.postFeedback))
	mux.HandleFunc("GET /api/admin/feedback", a.requireAdmin(a.adminFeedback))
	mux.HandleFunc("POST /api/admin/feedback/{id}/done", a.requireAdmin(a.adminFeedbackDone))
	mux.HandleFunc("GET /api/admin/voice-preview", a.requireAdmin(a.adminVoicePreview))
	mux.HandleFunc("POST /api/admin/stt-test", a.requireAdmin(a.adminSTTTest))

	mux.HandleFunc("GET /api/admin/users", a.requireAdmin(a.adminUsers))
	mux.HandleFunc("POST /api/admin/users/{id}", a.requireAdmin(a.adminUpdateUser))
	mux.HandleFunc("GET /api/admin/users/{id}/transcript", a.requireAdmin(a.adminTranscript))
	mux.HandleFunc("GET /api/admin/users/{id}/export", a.requireAdmin(a.adminExportUser))
	mux.HandleFunc("DELETE /api/admin/users/{id}", a.requireAdmin(a.adminDeleteUser))
	mux.HandleFunc("GET /api/admin/users/{id}/memories", a.requireAdmin(a.adminMemories))
	mux.HandleFunc("GET /api/admin/users/{id}/report", a.requireAdmin(a.adminReport))
	mux.HandleFunc("GET /api/admin/users/{id}/usage", a.requireAdmin(a.adminUsage))
	mux.HandleFunc("POST /api/admin/users/{id}/day-note", a.requireAdmin(a.adminSetDayNote))
	mux.HandleFunc("POST /api/admin/users/{id}/day-photo", a.requireAdmin(a.adminSetDayPhoto))
	mux.HandleFunc("DELETE /api/admin/users/{id}/day-photo", a.requireAdmin(a.adminDeleteDayPhoto))
	mux.HandleFunc("GET /api/admin/users/{id}/day-photo", a.requireAdmin(a.adminDayPhoto))
	mux.HandleFunc("GET /api/photo/today", a.requireApproved(a.childPhoto))
	mux.HandleFunc("POST /api/admin/memories/{id}/delete", a.requireAdmin(a.adminDeleteMemory))

	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("ok")) })
	return securityHeaders(sameOrigin(strings.Split(a.cfg.RPOrigin, ","), mux))
}

func securityHeaders(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Permissions-Policy", "microphone=(self)")
		h.ServeHTTP(w, r)
	})
}

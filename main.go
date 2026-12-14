// Sprechfreund: a voice conversation partner that helps a child practise speaking.
//
// Pipeline per turn: browser records audio -> speech-to-text -> Claude -> text-to-speech -> browser plays.
package main

import (
	"embed"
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
	ListenAddr      string
	RPID            string
	RPOrigin        string
	DBPath          string
	ClaudeModel     string
	OpenAIKey       string
	STTModel        string
	TTSModel        string
	TTSVoice        string
	MaxTurnsPerDay  int
	ConversationMax int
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
		ListenAddr:      env("LISTEN_ADDR", ":8080"),
		RPID:            env("RP_ID", "localhost"),
		RPOrigin:        env("RP_ORIGIN", "http://localhost:8080"),
		DBPath:          env("DB_PATH", "sprechfreund.db"),
		ClaudeModel:     env("CLAUDE_MODEL", "claude-opus-5-5"),
		OpenAIKey:       os.Getenv("OPENAI_API_KEY"),
		STTModel:        env("STT_MODEL", "gpt-4o-transcribe"),
		TTSModel:        env("TTS_MODEL", "gpt-4o-mini-tts"),
		TTSVoice:        env("TTS_VOICE", "coral"),
		MaxTurnsPerDay:  envInt("MAX_TURNS_PER_DAY", 300),
		ConversationMax: envInt("CONVERSATION_MAX_MESSAGES", 30),
	}
}

type app struct {
	cfg        config
	db         *store
	wa         *webauthn.WebAuthn
	ceremonies *ceremonyStore
	talk       *talker
}

func main() {
	cfg := loadConfig()
	if cfg.OpenAIKey == "" {
		log.Fatal("OPENAI_API_KEY is required (speech-to-text and text-to-speech)")
	}
	if os.Getenv("ANTHROPIC_API_KEY") == "" {
		log.Println("warning: ANTHROPIC_API_KEY is not set; the Anthropic SDK will try other credential sources")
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
		cfg:        cfg,
		db:         db,
		wa:         wa,
		ceremonies: newCeremonyStore(),
		talk:       newTalker(cfg, db),
	}

	static, err := fs.Sub(webFS, "web")
	if err != nil {
		log.Fatal(err)
	}

	mux := http.NewServeMux()
	mux.Handle("GET /", http.FileServerFS(static))

	mux.HandleFunc("POST /auth/register/begin", a.registerBegin)
	mux.HandleFunc("POST /auth/register/finish", a.registerFinish)
	mux.HandleFunc("POST /auth/login/begin", a.loginBegin)
	mux.HandleFunc("POST /auth/login/finish", a.loginFinish)
	mux.HandleFunc("POST /auth/logout", a.logout)
	mux.HandleFunc("GET /api/me", a.me)

	mux.HandleFunc("POST /api/turn", a.requireApproved(a.turn))
	mux.HandleFunc("POST /api/reset", a.requireApproved(a.reset))

	mux.HandleFunc("GET /api/admin/users", a.requireAdmin(a.adminUsers))
	mux.HandleFunc("POST /api/admin/users/{id}", a.requireAdmin(a.adminUpdateUser))
	mux.HandleFunc("GET /api/admin/users/{id}/transcript", a.requireAdmin(a.adminTranscript))

	log.Printf("listening on %s (RP_ID=%s, origin=%s, model=%s)", cfg.ListenAddr, cfg.RPID, cfg.RPOrigin, cfg.ClaudeModel)
	log.Fatal(http.ListenAndServe(cfg.ListenAddr, mux))
}

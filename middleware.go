package main

import (
	"log"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

// sameOrigin rejects state-changing requests from other sites. SameSite=Lax cookies already block
// classic CSRF; this also covers sibling subdomains.
func sameOrigin(allowed []string, h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet || r.Method == http.MethodHead {
			h.ServeHTTP(w, r)
			return
		}
		if r.Header.Get("Sec-Fetch-Site") == "cross-site" {
			httpError(w, "cross-site request", http.StatusForbidden)
			return
		}
		origin := r.Header.Get("Origin")
		if origin == "" {
			h.ServeHTTP(w, r)
			return
		}
		for _, o := range allowed {
			if strings.EqualFold(strings.TrimSpace(o), origin) {
				h.ServeHTTP(w, r)
				return
			}
		}
		httpError(w, "bad origin", http.StatusForbidden)
	})
}

// rateLimiter is a small fixed-window limiter per client IP for unauthenticated endpoints.
type rateLimiter struct {
	mu     sync.Mutex
	limit  int
	window time.Duration
	hits   map[string]*window
}

type window struct {
	start time.Time
	n     int
}

func newRateLimiter(limit int, d time.Duration) *rateLimiter {
	return &rateLimiter{limit: limit, window: d, hits: map[string]*window{}}
}

func clientIP(r *http.Request) string {
	// Behind Traefik the real client is the first X-Forwarded-For entry. Only the proxy can reach us,
	// so trusting it is fine; without the header fall back to the TCP peer.
	if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
		ip, _, _ := strings.Cut(xff, ",")
		return strings.TrimSpace(ip)
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

func (l *rateLimiter) allow(key string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	w := l.hits[key]
	if w == nil || now.Sub(w.start) > l.window {
		if len(l.hits) > 10000 {
			l.hits = map[string]*window{}
		}
		l.hits[key] = &window{start: now, n: 1}
		return true
	}
	w.n++
	return w.n <= l.limit
}

func (l *rateLimiter) wrap(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !l.allow(clientIP(r)) {
			httpError(w, "too many requests", http.StatusTooManyRequests)
			return
		}
		h(w, r)
	}
}

// janitor periodically removes expired sessions and idle conversations.
func (a *app) janitor() {
	for range time.Tick(time.Hour) {
		if err := a.db.deleteExpiredSessions(); err != nil {
			log.Printf("janitor: %v", err)
		}
		a.talk.dropIdle()
	}
}

package main

import (
	"database/sql"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"strconv"
	"time"
)

// Photo of the day: a parent adds a photo of something the child did today (the zoo, a cake). It
// becomes the topic card "📷 Foto"; the model sees the photo (small) when the card is tapped,
// together with the parents' note of the day. Photos stay in the local database for a week.

const (
	photoMaxBytes = 3 << 20 // the browser shrinks photos to about 1024 px before upload
	photoKeepDays = 7
)

func (s *store) setDayPhoto(userID int64, day, mime string, data []byte) error {
	if _, err := s.db.Exec(`INSERT INTO day_photos(user_id, day, mime, data) VALUES (?, ?, ?, ?)
		ON CONFLICT(user_id, day) DO UPDATE SET mime = excluded.mime, data = excluded.data`, userID, day, mime, data); err != nil {
		return err
	}
	// Old photos are not needed any more.
	_, err := s.db.Exec(`DELETE FROM day_photos WHERE day < ?`, dayKey(time.Now().AddDate(0, 0, -photoKeepDays)))
	return err
}

func (s *store) deleteDayPhoto(userID int64, day string) error {
	_, err := s.db.Exec(`DELETE FROM day_photos WHERE user_id = ? AND day = ?`, userID, day)
	return err
}

// dayPhoto returns the photo of a day, or nil.
func (s *store) dayPhoto(userID int64, day string) (*image, error) {
	img := &image{}
	err := s.db.QueryRow(`SELECT mime, data FROM day_photos WHERE user_id = ? AND day = ?`, userID, day).Scan(&img.Mime, &img.Data)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return img, err
}

func (a *app) todayPhoto(userID int64) *image {
	img, err := a.db.dayPhoto(userID, dayKey(time.Now()))
	if err != nil {
		log.Printf("photo: %v", err)
	}
	return img
}

// photoMime accepts JPEG, PNG and WebP, recognised by their content.
func photoMime(data []byte) string {
	switch m := http.DetectContentType(data); m {
	case "image/jpeg", "image/png", "image/webp":
		return m
	}
	return ""
}

func (a *app) adminSetDayPhoto(w http.ResponseWriter, r *http.Request, _ *user) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		httpError(w, "bad id", http.StatusBadRequest)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, photoMaxBytes+64<<10)
	file, _, err := r.FormFile("photo")
	if err != nil {
		httpError(w, "Foto fehlt oder ist zu groß.", http.StatusBadRequest)
		return
	}
	data, err := io.ReadAll(file)
	file.Close()
	if err != nil {
		httpError(w, "Foto zu groß.", http.StatusBadRequest)
		return
	}
	mime := photoMime(data)
	if mime == "" {
		httpError(w, "Bitte ein JPEG-, PNG- oder WebP-Foto.", http.StatusBadRequest)
		return
	}
	if err := a.db.setDayPhoto(id, dayKey(time.Now()), mime, data); err != nil {
		httpError(w, "internal error", http.StatusInternalServerError)
		return
	}
	writeJSON(w, map[string]any{"ok": true})
}

func (a *app) adminDeleteDayPhoto(w http.ResponseWriter, r *http.Request, _ *user) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		httpError(w, "bad id", http.StatusBadRequest)
		return
	}
	if err := a.db.deleteDayPhoto(id, dayKey(time.Now())); err != nil {
		httpError(w, "internal error", http.StatusInternalServerError)
		return
	}
	writeJSON(w, map[string]any{"ok": true})
}

func (a *app) adminDayPhoto(w http.ResponseWriter, r *http.Request, _ *user) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		httpError(w, "bad id", http.StatusBadRequest)
		return
	}
	servePhoto(w, a.todayPhoto(id))
}

// childPhoto serves the child's own photo of today.
func (a *app) childPhoto(w http.ResponseWriter, r *http.Request, u *user) {
	servePhoto(w, a.todayPhoto(u.ID))
}

func servePhoto(w http.ResponseWriter, img *image) {
	if img == nil {
		http.NotFound(w, nil)
		return
	}
	w.Header().Set("Content-Type", img.Mime)
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("Content-Length", fmt.Sprint(len(img.Data)))
	_, _ = w.Write(img.Data)
}

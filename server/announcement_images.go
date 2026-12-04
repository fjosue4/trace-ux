package main

import (
	"database/sql"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"strconv"

	"trace-ux/server/store"
)

// handleUploadAnnouncementImage stores an image an admin pasted, dropped or
// picked in the announcement editor. Like the widget icon it is posted as raw
// bytes: the format is decided by decoding them, so a multipart wrapper would
// only add a Content-Type the server must ignore anyway.
func (s *Server) handleUploadAnnouncementImage(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeErr(w, http.StatusBadRequest, "invalid site id")
		return
	}
	// One extra byte so an oversized upload is detected rather than truncated
	// into something that happens to still decode.
	limit := int64(store.MaxAnnouncementImageBytes + 1)
	raw, err := io.ReadAll(io.LimitReader(http.MaxBytesReader(w, r.Body, limit), limit))
	if err != nil || len(raw) > store.MaxAnnouncementImageBytes {
		writeErr(w, http.StatusRequestEntityTooLarge, fmt.Sprintf("image must be at most %d MB", store.MaxAnnouncementImageBytes>>20))
		return
	}
	// The validation messages are written for the person choosing the file.
	if _, _, _, err := store.DecodeAnnouncementImage(raw); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	img, err := s.store.SaveAnnouncementImage(id, raw)
	if errors.Is(err, sql.ErrNoRows) {
		writeErr(w, http.StatusNotFound, "site not found")
		return
	}
	if err != nil {
		log.Printf("announcements: save image for site %d: %v", id, err)
		writeErr(w, http.StatusInternalServerError, "could not save image")
		return
	}
	// Absolute, because the body is rendered by the widget on the customer's
	// page, where a server-relative path would point at their own domain.
	img.URL = s.originFor(r) + img.URL
	writeJSON(w, http.StatusCreated, img)
}

// handlePublicAnnouncementImage serves an announcement image to visitors of the
// tracked site and to the dashboard, as /api/announcement-images/<key>.<ext>
// with an optional ?size=small|medium. The key is random and an image is never
// replaced in place, so every URL is safe to cache forever.
func (s *Server) handlePublicAnnouncementImage(w http.ResponseWriter, r *http.Request) {
	key := store.SplitAnnouncementImageFile(r.PathValue("file"))
	if len(key) != 32 {
		http.NotFound(w, r)
		return
	}
	img, err := s.store.GetAnnouncementImage(key, r.URL.Query().Get("size"))
	if err != nil {
		log.Printf("announcements: load image %s: %v", key, err)
		http.Error(w, "could not load image", http.StatusInternalServerError)
		return
	}
	if img == nil {
		http.NotFound(w, r)
		return
	}
	// The MIME comes from decoding the bytes, never from the upload. With the
	// global nosniff header, and a sandbox policy for anyone opening the URL
	// directly, the response cannot be treated as script or markup.
	w.Header().Set("Content-Type", img.MIME)
	w.Header().Set("Content-Disposition", "inline")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
	w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	w.Write(img.Bytes)
}

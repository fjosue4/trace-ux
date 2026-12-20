package main

import (
	"log"
	"net/http"
	"time"

	"trace-ux/server/store"
)

// How often one user on one device may refresh their last-seen time. Pages
// fire several requests at once and some poll; "last seen" only needs to be
// right to about a minute.
const userActivityInterval = time.Minute

// The dashboard sets this header on requests made while its tab is hidden, so
// a tab left open overnight does not make someone look active.
const backgroundRequestHeader = "X-TraceUX-Background"

type userActivityKey struct {
	userID                       int64
	browser, os, device, country string
}

// recordUserActivity notes who is using the dashboard, from which device and
// country. It never records what they opened. The write happens off the request
// path because it shares its connection with every ingest write, and a busy
// ingest must not slow the dashboard down.
func (s *Server) recordUserActivity(userID int64, r *http.Request) {
	if r.Header.Get(backgroundRequestHeader) != "" {
		return
	}
	// The live ticket socket reconnects on its own for as long as a tab exists.
	if r.Header.Get("Upgrade") != "" {
		return
	}
	browser, osName, device := store.ParseUA(s.userAgent(r))
	key := userActivityKey{userID, browser, osName, device, s.countryFromRequest(r)}
	now := time.Now()

	s.userActivityMu.Lock()
	if now.Sub(s.userActivityAt[key]) < userActivityInterval {
		s.userActivityMu.Unlock()
		return
	}
	if s.userActivityAt == nil {
		s.userActivityAt = make(map[userActivityKey]time.Time)
	}
	s.userActivityAt[key] = now
	s.userActivityMu.Unlock()

	s.userActivityWrites.Add(1)
	go func() {
		defer s.userActivityWrites.Done()
		if err := s.store.RecordUserActivity(userID, key.browser, key.os, key.device, key.country, now); err != nil {
			log.Printf("user activity: %v", err)
		}
	}()
}

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"os"
	"slices"
	"testing"
	"time"
)

func TestDownloadPacing(t *testing.T) {
	file, err := os.CreateTemp(t.TempDir(), "export")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	data := bytes.Repeat([]byte("abcde"), 60000)
	if _, err := file.Write(data); err != nil {
		t.Fatal(err)
	}
	s := &Server{}
	r := httptest.NewRequest("GET", "/download", nil)
	r.Header.Set("Range", "bytes=10-262153")
	w := httptest.NewRecorder()
	start := time.Now()
	s.serveSessionExport(w, r, "session", file)
	if time.Since(start) < 100*time.Millisecond || w.Code != 206 || !bytes.Equal(data[10:262154], w.Body.Bytes()) {
		t.Fatal("wrong range or rate", w.Code, w.Body.Len(), time.Since(start))
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if n, err := (pacedExportWriter{w, s, ctx}).Write(data); n != 0 || !errors.Is(err, context.Canceled) {
		t.Fatal("did not stop", n, err)
	}
	s.exportDownloads = maxSessionExportJobs
	w = httptest.NewRecorder()
	s.serveSessionExport(w, r, "session", file)
	if w.Code != 429 {
		t.Fatal("concurrency limit ignored")
	}
}

func TestAISessionPagingAndCancellation(t *testing.T) {
	index := slices.IndexFunc(aiTools, func(tool aiTool) bool { return tool.name == "search_sessions" })
	if index < 0 {
		t.Fatal("missing session search")
	}
	tool := aiTools[index]
	if in, ok := tool.arguments(map[string]json.RawMessage{"site_id": []byte("1")}); !ok || in.Limit != 10 {
		t.Fatal(in)
	}
	for _, params := range []string{`{"site_id":1,"limit":21}`, `{"site_id":1,"search":"a b c d e"}`, `{"site_id":1,"errors_only":true}`} {
		var args map[string]json.RawMessage
		if err := json.Unmarshal([]byte(params), &args); err != nil {
			t.Fatal(err)
		}
		if _, ok := tool.arguments(args); ok {
			t.Fatal(params)
		}
	}
	a := &aiAPI{sessionQueue: make(chan struct{}, 1), sessionSlot: make(chan struct{}, 1), paused: make(chan struct{})}
	if !a.takeSessionSlot(t.Context()) {
		t.Fatal("slot unavailable")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if a.takeSessionSlot(ctx) {
		t.Fatal("waiter ignored cancellation")
	}
	close(a.paused)
	if a.takeSessionSlot(t.Context()) {
		t.Fatal("pause ignored")
	}
}

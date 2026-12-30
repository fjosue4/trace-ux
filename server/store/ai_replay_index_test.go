package store

import (
	"encoding/json"
	"path/filepath"
	"testing"
	"time"
)

func TestAIReplayBackfill(t *testing.T) {
	s, err := OpenStore(filepath.Join(t.TempDir(), "replay.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	db := s.DB
	exec := func(q string) {
		t.Helper()
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO sites(id,name,site_key,created_at) VALUES(1,'A','a',1),(2,'B','b',1);
	INSERT INTO users(id,username,password_hash,created_at) VALUES(1,'owner','unused',1);
	INSERT INTO ai_grants(id,user_id,name,scopes,issuer,client,redirect,challenge,access_hash,created,expires,access_until)
	VALUES('a',1,'A','sessions','x','','','','a',1,unixepoch()+3600,unixepoch()+3600);
	INSERT INTO ai_sites VALUES('a',1);`)
	save := func(site int64, id string, seq int, events ...string) {
		t.Helper()
		var raw []json.RawMessage
		for _, e := range events {
			raw = append(raw, json.RawMessage(e))
		}
		if err := s.SaveEvents(site, id, seq, raw); err != nil {
			t.Fatal(err)
		}
	}
	wait := func(id, status string) {
		t.Helper()
		var got string
		for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
			if err := db.QueryRow("SELECT coalesce((SELECT status FROM ai_replay_state WHERE session_id=?),'')", id).Scan(&got); err != nil {
				t.Fatal(err)
			}
			if got == status {
				return
			}
		}
		t.Fatalf("status for %q: want %q, got %q", id, status, got)
	}
	count := func(want int) {
		t.Helper()
		var got int
		if err := db.QueryRow("SELECT count(*) FROM ai_replay_events").Scan(&got); err != nil || got != want {
			t.Fatalf("got %d events, want %d, err %v", got, want, err)
		}
	}
	click := `{"type":3,"timestamp":1300,"data":{"source":2,"type":2,"id":2,"x":10,"y":20}}`
	save(1, "test", 0, `{"type":4,"timestamp":1000,"data":{"href":"https://shop.example/start?token=private"}}`, `{"type":2,"timestamp":1200,"data":{"node":{"id":1,"type":0,"childNodes":[{"id":2,"type":2,"tagName":"button","attributes":{"aria-label":"Buy"}}]}}}`)
	save(1, "test", 1, click)
	save(2, "other", 0, click)
	exec("UPDATE sessions SET last_seen=1")
	if err := s.indexAIReplay(t.Context(), 1, "test", "wrong-issuer"); err != nil {
		t.Fatal(err)
	}
	wait("test", "")
	s.ConfigureAIReplay("x", nil)
	wait("test", "ready")
	var label, page string
	if err := db.QueryRow("SELECT label,url FROM ai_replay_events WHERE session_id='test'").Scan(&label, &page); err != nil || label != "Buy" || page != "https://shop.example/start" {
		t.Fatal(label, page, err)
	}
	s.ConfigureAIReplay("", nil)
	count(1)
	// A retry can change the bytes without changing sequence numbers or row counts.
	save(1, "test", 1, click, click)
	wait("test", "")
	count(0)
	s.ConfigureAIReplay("x", nil)
	s.QueueAIReplay(1, "test", 0, 0)
	wait("test", "ready")
	count(2)
	if err := s.indexAIReplay(t.Context(), 2, "other", "x"); err != nil {
		t.Fatal(err)
	}
	wait("other", "")
	s.ConfigureAIReplay("", nil)
	save(1, "test", 2, click)
	count(0)
	s.ConfigureAIReplay("x", nil)
	s.QueueAIReplay(1, "", 1, time.Now().Unix()+1)
	wait("test", "ready")
	count(3)
	exec("UPDATE chunks SET data=x'FF' WHERE session_id='test' AND seq=2")
	count(0)
	s.QueueAIReplay(1, "test", 0, 0)
	wait("test", "partial")
	count(2)
	exec("DELETE FROM sessions WHERE id='test'")
	wait("test", "")
	count(0)
}

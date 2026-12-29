package store

import (
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

func TestAISessionSearch(t *testing.T) {
	s, err := OpenStore(filepath.Join(t.TempDir(), "ai.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	waitForSearchState(t, s, "ready")
	_, err = s.DB.Exec(`
 INSERT INTO sites(id,name,site_key,created_at) VALUES(1,'test','a',1);
 INSERT INTO users(id,username,password_hash,created_at) VALUES(1,'viewer','unused',1);
 INSERT INTO ai_grants(id,user_id,name,scopes,issuer,client,redirect,challenge,access_hash,created,expires,access_until)
 VALUES ('one',1,'sessions','sessions','x','','','','one',1,unixepoch()+300,unixepoch()+300),
 ('both',1,'both','sessions logs','x','','','','both',1,unixepoch()+300,unixepoch()+300);
 INSERT INTO ai_sites VALUES('one',1),('both',1);
 INSERT INTO sessions(id,site_id,started_at,last_seen,duration_ms,initial_url,exit_url,user_id,browser,os,device,country)
 VALUES ('first',1,unixepoch(),unixepoch(),9000,'https://shop.example/start?veryprivate','https://shop.example/exit#veryprivate','u1','Safari','iOS','mobile','HN');
 INSERT INTO pages(session_id,idx,url,title,entered_at) VALUES('first',0,'https://shop.example/order?veryprivate','Checkout',unixepoch());
 INSERT INTO custom_events(session_id,ts,name,track_id) VALUES('first',1,'click','paynow'),('first',2,'opened',''),('first',3,'started',''),('first',4,'finished','');
 INSERT INTO logs(site_id,session_id,client_seq,timestamp_ms,severity,message,created_at)
 VALUES(1,'first',1,unixepoch()*1000,'error','Declined',unixepoch());
 `)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().Unix()
	in := AIRead{From: now - 60, To: now + 60, Limit: 10, Site: 1, Search: "CHECKOUT paynow", User: "u1", Browser: "safari", Country: "hn", OS: "ios", Device: "mobile", MinDuration: 5000}
	query := func(grant string, filter AIRead, n int) []map[string]any {
		t.Helper()
		rows, err := s.AIQuery(t.Context(), grant, grant, "search_sessions", filter)
		if err != nil || len(rows) != n {
			t.Fatalf("query %q got %#v err %v", filter.Search, rows, err)
		}
		return rows
	}
	var indexed map[string]any
	for _, mode := range []string{"ready", "off"} {
		if mode == "off" {
			if err := s.SetSearchIndexEnabled(false, "test"); err != nil {
				t.Fatal(err)
			}
			waitForSearchState(t, s, "off")
		}
		row := query("one", in, 1)[0]
		if row["error_count"] != nil || row["latest_error"] != nil || row["match_1"] != "https://shop.example/order Checkout" || row["match_2"] != "click paynow" || row["recent_actions"] != "opened → started → finished" || row["exit_page"] != "https://shop.example/exit" {
			t.Fatalf("summary %+v", row)
		}
		if mode == "ready" {
			indexed = row
		} else if !reflect.DeepEqual(indexed, row) {
			t.Fatal("indexed and fallback results differ")
		}
		f := in
		f.MinDuration = 10000
		query("one", f, 0)
		f = in
		f.Search = "veryprivate"
		query("both", f, 0)
		f.Search = "checkout declined"
		query("one", f, 0)
		f.ErrorsOnly = true
		if _, err := s.AIQuery(t.Context(), "one", "one", "search_sessions", f); err == nil {
			t.Fatal("error filter without log access")
		}
		full := query("both", f, 1)[0]
		if full["error_count"] != int64(1) || full["latest_error"] != "Declined" {
			t.Fatal(full)
		}
	}
}

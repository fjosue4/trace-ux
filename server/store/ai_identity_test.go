package store

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestAISessionIdentity(t *testing.T) {
	s, err := OpenStore(filepath.Join(t.TempDir(), "identity.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	_, err = s.DB.Exec(`
 INSERT INTO sites(id,name,site_key,created_at) VALUES(1,'shop','a',1),(2,'other','b',1);
 INSERT INTO users(id,username,password_hash,created_at) VALUES(1,'viewer','unused',1);
 INSERT INTO ai_grants(id,user_id,name,scopes,issuer,client,redirect,challenge,access_hash,created,expires,access_until)
 VALUES ('basic',1,'sessions','sessions','x','','','','basic',1,unixepoch()+300,unixepoch()+300),
 ('both',1,'both','sessions tickets','x','','','','both',1,unixepoch()+300,unixepoch()+300);
 INSERT INTO ai_sites VALUES('basic',1),('both',1);
 INSERT INTO sessions(id,site_id,started_at,last_seen,duration_ms,initial_url,user_id,client_id,remote_id,event_count,viewport_w,referrer,utm_source,utm_medium,utm_campaign,ip_hash)
 VALUES ('first',1,unixepoch(),unixepoch(),9000,'/home','vsmith@example.org','ACME Inc','remote-42',25,1234,'https://source.example/refer?private','Newsletter','Email','Spring','private'),
 ('other',2,unixepoch(),unixepoch(),9000,'/home','private','ACME Inc','remote-42',25,1234,'','Newsletter','Email','Spring','private');
 INSERT INTO tickets(site_id,session_id,user_id,name,email,visitor_key,subject,created_at,updated_at)
 VALUES (1,'first','vsmith@example.org','Vanessa Smith','private@example.org','private','private',1,1),
 (1,'first','vsmith@example.org','V Smith','','private','private',2,2),
 (1,'first','another','private mismatch','','private','private',3,3),
 (2,'first','vsmith@example.org','private other site','','private','private',4,4),
 (1,'elsewhere','vsmith@example.org','private other session','','private','private',5,5);
 `)
	if err != nil {
		t.Fatal(err)
	}
	query := func(grant, tool string, in AIRead, count int) map[string]any {
		t.Helper()
		in.From, in.To = time.Now().Unix()-60, time.Now().Unix()+60
		in.Site, in.Limit = 1, 10
		rows, err := s.AIQuery(t.Context(), grant, grant, tool, in)
		if err != nil || len(rows) != count {
			t.Fatalf("%s %s (%+v): got %d rows, want %d, err %v", grant, tool, in, len(rows), count, err)
		}
		if count == 0 {
			return nil
		}
		row := rows[0]
		raw, err := json.Marshal(row)
		if err != nil || strings.Contains(string(raw), "private") {
			t.Fatalf("ungranted data or invalid response: %s, %v", raw, err)
		}
		if _, ok := row["ticket_name"]; ok && grant == "basic" {
			t.Fatal("ticket identity returned without Tickets permission")
		}
		if row["user_id"] != "vsmith@example.org" || row["client_id"] != "ACME Inc" || row["remote_id"] != "remote-42" ||
			row["event_count"] != int64(25) || row["viewport_w"] != int64(1234) || row["referrer"] != "https://source.example/refer" {
			t.Fatalf("session metadata missing: %v", row)
		}
		return row
	}

	for _, id := range []string{"VSMI", "acme", "OTE-42"} {
		query("basic", "search_sessions", AIRead{Identity: id}, 1)
	}
	query("basic", "search_sessions", AIRead{Identity: "vanessa"}, 0)
	query("both", "search_sessions", AIRead{Identity: "private"}, 0)
	query("both", "search_sessions", AIRead{Identity: "%"}, 0)
	query("both", "search_sessions", AIRead{Referrer: "private"}, 0)
	query("both", "search_sessions", AIRead{User: "vsmith"}, 0)
	query("both", "search_sessions", AIRead{ClientID: "acme"}, 0)
	query("both", "search_sessions", AIRead{RemoteID: "remote"}, 0)
	active := true
	in := AIRead{Identity: "VaneSS", User: "vsmith@example.org", ClientID: "ACME Inc", RemoteID: "remote-42", Search: "home", URL: "home", Referrer: "REFER", UTMSource: "news", UTMMedium: "mail", UTMCampaign: "spring", Active: &active}
	if row := query("both", "search_sessions", in, 1); row["ticket_name"] != "Vanessa Smith" {
		t.Fatalf("missing matching ticket name: %v", row)
	}
	active = false
	query("both", "search_sessions", in, 0)
	query("basic", "get_session", AIRead{Session: "first"}, 1)
	if row := query("both", "get_session", AIRead{Session: "first"}, 1); row["ticket_name"] != "V Smith" {
		t.Fatalf("expected latest same-user ticket name: %v", row)
	}
}

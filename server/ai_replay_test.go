package main

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestAIReplayInvestigation(t *testing.T) {
	f := newGrantFixture(t)
	token := f.issue()
	// Neither the clicked label nor the dialog title is a custom event or page.
	events := []json.RawMessage{
		[]byte(`{"type":4,"timestamp":100000,"data":{"href":"https://app.example/home?confidential"}}`),
		[]byte(`{"type":2,"timestamp":100000,"data":{"node":{"type":0,"id":1,"childNodes":[{"type":2,"id":2,"tagName":"button","childNodes":[{"type":3,"id":3,"textContent":"Bulk Import"}]}]}}}`),
		[]byte(`{"type":3,"timestamp":103200,"data":{"source":2,"type":2,"id":3,"x":210,"y":180}}`),
		[]byte(`{"type":3,"timestamp":103500,"data":{"source":0,"texts":[{"id":3,"value":"Changed"}],"adds":[{"parentId":1,"node":{"type":2,"id":4,"tagName":"div","attributes":{"role":"dialog","aria-label":"Bulk Add Contact Groups"}}}]}}`),
	}
	if err := f.s.store.SaveEvents(1, "recorded", 0, events); err != nil {
		t.Fatal(err)
	}
	_, err := f.s.store.DB.Exec(`UPDATE sessions SET user_id='vanessa@example.org',client_id='group-42',remote_id='abc',started_at=100,duration_ms=20000 WHERE id='recorded';
 INSERT INTO pages(session_id,idx,url,title,entered_at,left_at) VALUES('recorded',0,'/contacts?confidential','Contacts',102,110);`)
	if err != nil {
		t.Fatal(err)
	}
	args := object{"site_id": 1, "from": 99, "to": 123, "click": "bulk import", "identity": "Vanes", "popup": "Contact Groups"}
	row := f.readRows(token, "search_sessions", args, 1)[0]
	if row["matched_click"] != "Bulk Import" || row["matched_popup"] != "Bulk Add Contact Groups" || row["client_id"] != "group-42" || row["user_id"] != "vanessa@example.org" || row["replay_status"] != "ready" || row["matched_click_ms"] != float64(103200) {
		t.Fatal(row)
	}
	f.readRows(token, "search_sessions", object{"site_id": 1, "from": 99, "to": 103, "click": "Bulk Import"}, 0)
	f.readRows(token, "search_sessions", object{"site_id": 1, "from": 99, "to": 123, "search": "Bulk Import"}, 1)
	row = f.readRows(token, "get_session_clicks", object{"site_id": 1, "session_id": "recorded", "element": "button", "search": "IMPORT"}, 1)[0]
	if row["label"] != "Bulk Import" || row["page"] != "/contacts" || row["timestamp_ms"] != float64(103200) || row["x"] != float64(210) || row["session_url"] != grantOrigin+"/replay/recorded" {
		t.Fatal(row)
	}
	row = f.readRows(token, "get_session_popups", object{"site_id": 1, "session_id": "recorded"}, 1)[0]
	if row["kind"] != "popup" || row["label"] != "Bulk Add Contact Groups" {
		t.Fatal(row)
	}
	rows := f.readRows(token, "get_session_timeline", object{"site_id": 1, "session_id": "recorded"}, 3)
	if rows[0]["dwell_ms"] != float64(8000) || rows[1]["kind"] != "click" || rows[2]["kind"] != "popup" {
		t.Fatal(rows)
	}
	noSessions := f.issueScopes("logs")
	f.rpc(noSessions, "tools/call", object{"name": "get_session_clicks", "arguments": object{"site_id": 1, "session_id": "recorded"}}, true)
	if _, err = f.s.store.DB.Exec("UPDATE chunks SET data=x'FF' WHERE session_id='recorded'"); err != nil {
		t.Fatal(err)
	}
	out := f.rpc(token, "tools/call", object{"name": "search_sessions", "arguments": args}, false)
	if !strings.Contains(out, `failed\":1`) || strings.Contains(out, "Bulk Import") {
		t.Fatal(out)
	}
}

func TestAISessionTimelinePermissions(t *testing.T) {
	f := newGrantFixture(t)
	_, err := f.s.store.DB.Exec(`
 INSERT INTO sessions(id,site_id,started_at,last_seen,duration_ms) VALUES('visit',1,100,115,15000);
 INSERT INTO custom_events(session_id,ts,name,track_id,details) VALUES('visit',101000,'submit','import','{"step":2,"customer":{"name":"confidential"}}');
 INSERT INTO logs(site_id,session_id,client_seq,timestamp_ms,severity,message,created_at) VALUES(1,'visit',1,102000,'error','upload failed',102);
 INSERT INTO feedback(site_id,session_id,rating,comment,created_at) VALUES(1,'visit',1,'Upload problem',103);
 INSERT INTO tickets(site_id,visitor_key,subject,session_id,created_at,updated_at) VALUES(1,'confidential','Need help','visit',104,104);`)
	if err != nil {
		t.Fatal(err)
	}
	limited := f.issue()
	full := f.issueScopes("sessions", "logs", "feedback", "tickets")
	args := object{"site_id": 1, "session_id": "visit"}
	summary := f.readRows(limited, "get_session", args, 1)[0]
	if summary["ticket_count"] != nil || summary["log_count"] != nil || summary["feedback_count"] != nil {
		t.Fatal(summary)
	}
	row := f.readRows(limited, "get_session_timeline", args, 1)[0]
	if row["details_incomplete"] != true || row["raw_details"] != nil || row["details"].([]any)[0].(object)["value"] != float64(2) {
		t.Fatal(row)
	}
	rows := f.readRows(full, "get_session_timeline", args, 4)
	if rows[1]["severity"] != "error" || rows[1]["log_url"] != grantOrigin+"/logs/log/1" || rows[2]["comment"] != "Upload problem" || rows[3]["subject"] != "Need help" {
		t.Fatal(rows)
	}
	for _, kind := range []string{"log", "ticket", "feedback"} {
		args["kind"] = kind
		f.rpc(limited, "tools/call", object{"name": "get_session_timeline", "arguments": args}, true)
	}
}

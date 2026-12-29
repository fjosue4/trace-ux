package main

import (
	"encoding/json"
	"strings"
	"testing"
)

func (f *grantFixture) issueScopes(scopes ...string) string {
	f.t.Helper()
	value, err := json.Marshal(scopes)
	if err != nil {
		f.t.Fatal(err)
	}
	body := strings.Replace(grantBody, `["sessions"]`, string(value), 1)
	var resp struct{ Token string }
	if err := json.Unmarshal([]byte(f.check(grantRequest("POST", "/api/ai", body, f.owner), 201)), &resp); err != nil {
		f.t.Fatal(err)
	}
	return resp.Token
}

func (f *grantFixture) readRows(token, tool string, args object, count int) []object {
	f.t.Helper()
	result := f.rpc(token, "tools/call", object{"name": tool, "arguments": args}, false)
	var data struct{ Content []struct{ Text string } }
	var payload struct {
		Rows []object `json:"untrusted_data"`
	}
	if json.Unmarshal([]byte(result), &data) != nil || len(data.Content) != 1 ||
		json.Unmarshal([]byte(data.Content[0].Text), &payload) != nil || len(payload.Rows) != count ||
		strings.Contains(result, "confidential") {
		f.t.Fatalf("%s(%v) expected %d records, got %s", tool, args, count, result)
	}
	return payload.Rows
}

func TestAIFilteredQueries(t *testing.T) {
	f := newGrantFixture(t)
	_, err := f.s.store.DB.Exec(`
 INSERT INTO sites(id,name,site_key,created_at) VALUES(2,'confidential','other',1);
 INSERT INTO services(id,site_id,name,key_hash,key_prefix,key_suffix,created_at) VALUES
 (1,1,'Payments','hash1','confidential','confidential',1),(2,1,'Shipping','hash2','','',1),(3,2,'confidential','hash3','','',1);
 INSERT INTO sessions(id,site_id,started_at,last_seen,duration_ms,initial_url,exit_url,page_count,browser,device) VALUES
 ('abc-123_x',1,unixepoch(),unixepoch(),8000,'/start?confidential','/receipt#confidential',3,'Safari','mobile'),
 ('other',1,unixepoch(),unixepoch(),12000,'/start','/checkout',1,'Chrome','desktop'),
 ('confidential',2,unixepoch(),unixepoch(),8000,'/start','/receipt',3,'Safari','mobile');
 INSERT INTO pages(session_id,idx,url,title,entered_at) VALUES('abc-123_x',0,'/checkout?confidential','Confirm payment',unixepoch());
 INSERT INTO custom_events(session_id,ts,name,track_id) VALUES('abc-123_x',unixepoch()*1000,'click','pay');
 INSERT INTO logs(site_id,service_id,environment,timestamp_ms,severity,message,extra,url,created_at) VALUES
 (1,1,'prod',unixepoch()*1000,'error','timeout','confidential','/pay?confidential',1),
 (1,1,'prod',unixepoch()*1000,'error','timeout','confidential','/pay',1),
 (1,1,'test',unixepoch()*1000,'error','timeout','','/pay',1),
 (1,2,'prod',unixepoch()*1000,'error','timeout','','/pay',1),
 (1,1,'prod',unixepoch()*1000,'warn','retry','','/pay',1),
 (2,3,'prod',unixepoch()*1000,'error','confidential','','/pay',1);
 INSERT INTO logs(site_id,session_id,client_seq,timestamp_ms,severity,message,created_at) VALUES
 (1,'abc-123_x',1,unixepoch()*1000,'error','declined',1),
 (1,'abc-123_x',2,unixepoch()*1000,'info','retry',1);
 INSERT INTO performance_metrics(site_id,bucket_start,endpoint,service,environment,version,request_count,error_count,max_duration_ms)
 VALUES(1,unixepoch(),'/pay','Payments','prod','v2',10,3,500),(1,unixepoch(),'/pay','Payments','prod','v1',5,0,10);
 INSERT INTO tickets(id,site_id,visitor_key,subject,session_id,created_at,updated_at)
 VALUES(1,1,'confidential','Problem','abc-123_x',1,unixepoch());
 INSERT INTO ticket_messages(ticket_id,author,body,created_at) VALUES(1,'visitor','Help',1);
 INSERT INTO feedback(site_id,rating,comment,session_id,survey_id,created_at)
 VALUES(1,0,'Slow','abc-123_x','shop',unixepoch()),(1,5,'Fast','confidential','shop',unixepoch());
 INSERT INTO analyze_reports(owner_user_id,name,visibility,source,site_id,definition,created_at,updated_at)
 VALUES(1,'Clicks','private','event',1,'{"source":"event","site_id":1,"match":{"name":"click"}}',1,1);`)
	if err != nil {
		t.Fatal(err)
	}
	token := f.issueScopes("sessions", "logs", "tickets", "performance", "analytics", "feedback")
	init := f.rpc(token, "initialize", object{"protocolVersion": "2025-11-25"}, false)
	if !strings.Contains(init, grantOrigin+"/replay/{session_id}") || !strings.Contains(init, "session_url") {
		t.Fatal(init)
	}
	for _, tc := range []struct {
		tool string
		args object
		n    int
		key  string
		want any
	}{
		{"list_sites", object{"search": "tes"}, 1, "site_id", float64(1)},
		{"list_log_services", object{"search": "PAY"}, 1, "service", "Payments"},
		{"search_logs", object{"service": "PAYMENTS", "severity": "error", "environment": "PROD", "search": "time", "url": "pay"}, 2, "service_id", float64(1)},
		{"search_logs", object{"service_id": 2, "source": "service"}, 1, "service", "Shipping"},
		{"search_logs", object{"service_id": 3}, 0, "", nil},
		{"search_logs", object{"service": "%' OR 1=1 --"}, 0, "", nil},
		{"search_logs", object{"url": "confidential"}, 0, "", nil},
		{"search_logs", object{"source": "browser", "severity": "info"}, 1, "session_url", grantOrigin + "/replay/abc-123_x"},
		{"get_frequent_errors", object{"service_id": 1, "environment": "prod", "min_count": 2}, 1, "occurrences", float64(2)},
		{"get_frequent_errors", object{"service": "Shipping", "min_count": 2}, 0, "", nil},
		{"search_sessions", object{"url": "checkOUT", "entry_url": "/start", "exit_url": "receipt", "search": "confirm click", "action": "PAY", "log_search": "declin", "severity": "error", "min_pages": 2, "max_pages": 3, "max_duration_ms": 8000}, 1, "session_url", grantOrigin + "/replay/abc-123_x"},
		{"search_sessions", object{"errors_only": true, "log_search": "retry"}, 0, "", nil},
		{"search_sessions", object{"url": "confidential"}, 0, "", nil},
		{"search_sessions", object{"device": "mobile", "min_pages": 4}, 0, "", nil},
		{"search_sessions", object{"action": "checkout"}, 0, "", nil},
		{"get_session", object{"session_id": "abc-123_x"}, 1, "session_url", grantOrigin + "/replay/abc-123_x"},
		{"get_session_logs", object{"session_id": "abc-123_x", "severity": "error", "search": "declined"}, 1, "session_url", grantOrigin + "/replay/abc-123_x"},
		{"get_session_timeline", object{"session_id": "abc-123_x", "kind": "page", "search": "checkout"}, 1, "page", "/checkout"},
		{"get_session_timeline", object{"session_id": "abc-123_x", "kind": "action", "from": 1, "to": 2}, 0, "", nil},
		{"get_performance", object{"service": "payments", "environment": "PROD", "version": "v2", "search": "pay", "min_count": 5, "min_errors": 1, "min_latency_ms": 500}, 1, "requests", float64(10)},
		{"get_performance", object{"min_latency_ms": 501}, 0, "", nil},
		{"search_tickets", object{"status": "open", "search": "problem", "session_id": "abc-123_x"}, 1, "session_url", grantOrigin + "/replay/abc-123_x"},
		{"search_tickets", object{"status": "archived"}, 0, "", nil},
		{"get_ticket", object{"ticket_id": 1, "author": "visitor", "search": "help"}, 1, "session_url", grantOrigin + "/replay/abc-123_x"},
		{"get_feedback", object{"survey_id": "shop", "rating": 0, "session_id": "abc-123_x"}, 1, "session_url", grantOrigin + "/replay/abc-123_x"},
		{"get_feedback", object{"search": "fast"}, 1, "session_id", nil},
		{"get_analytics", object{"browser": "safari", "min_pages": 3}, 1, "sessions", float64(1)},
		{"list_reports", object{"search": "click", "source": "event"}, 1, "name", "Clicks"},
		{"get_report_results", object{"report_id": 1, "min_count": 2}, 0, "", nil},
	} {
		if tc.tool != "list_sites" {
			tc.args["site_id"] = 1
		}
		rows := f.readRows(token, tc.tool, tc.args, tc.n)
		for _, row := range rows {
			if row[tc.key] != tc.want {
				t.Fatalf("%s %v got %v, want %v", tc.tool, tc.args, row, tc.want)
			}
			if row["source"] == "service" && row["session_url"] != nil {
				t.Fatal("service log linked to a recording")
			}
		}
	}
}

func TestAIFilterScopes(t *testing.T) {
	f := newGrantFixture(t)
	sessions := f.issue()
	logs := f.issueScopes("logs", "feedback")
	_, err := f.s.store.DB.Exec(`
 INSERT INTO sessions(id,site_id,started_at,last_seen,duration_ms) VALUES ('sess',1,unixepoch(),unixepoch(),2000);
 INSERT INTO logs(site_id,session_id,client_seq,timestamp_ms,severity,message,created_at)
 VALUES(1,'sess',1,unixepoch()*1000,'error','declined',1);
 INSERT INTO feedback(site_id,rating,comment,session_id,survey_id,created_at)
 VALUES(1,2,'Slow','sess','shop',unixepoch());`)
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range []string{"get_feedback", "search_logs"} {
		row := f.readRows(logs, tool, object{"site_id": 1}, 1)[0]
		if row["session_url"] != nil || (tool == "get_feedback" && row["session_id"] != nil) {
			t.Fatal(row)
		}
	}
	if init := f.rpc(logs, "initialize", object{}, false); strings.Contains(init, "/replay/") {
		t.Fatal(init)
	}
	schema := f.rpc(sessions, "tools/list", nil, false)
	for _, key := range []string{"log_search", "list_log_services", "severity", "errors_only"} {
		if strings.Contains(schema, key) {
			t.Fatalf("unexpected field %q", key)
		}
	}
	if !strings.Contains(schema, "entry_url") || !strings.Contains(schema, "max_duration_ms") {
		t.Fatal(schema)
	}
	for _, tc := range []struct {
		token, tool string
		args        object
	}{
		{sessions, "list_log_services", object{}},
		{sessions, "search_sessions", object{"log_search": "x"}},
		{sessions, "search_sessions", object{"severity": "error"}},
		{sessions, "search_sessions", object{"min_pages": 3, "max_pages": 1}},
		{sessions, "search_sessions", object{"min_duration_ms": 500, "max_duration_ms": 1}},
		{sessions, "search_sessions", object{"url": "\x00"}},
		{logs, "search_logs", object{"source": "browser", "service": "x"}},
		{logs, "search_logs", object{"session_id": "abc", "environment": "prod"}},
		{logs, "search_logs", object{"source": "unknown"}},
		{logs, "search_logs", object{"service_id": 0}},
		{logs, "get_feedback", object{"session_id": "abc"}},
		{logs, "get_feedback", object{"rating": -1}},
	} {
		tc.args["site_id"] = 1
		f.rpc(tc.token, "tools/call", object{"name": tc.tool, "arguments": tc.args}, true)
	}
}

func TestAILogDetailPermissionAndRedaction(t *testing.T) {
	f := newGrantFixture(t)
	_, err := f.s.store.DB.Exec(`
 INSERT INTO sites(id,name,site_key,created_at) VALUES(2,'other','other',1);
 INSERT INTO services(id,site_id,name,key_hash,key_prefix,key_suffix,created_at) VALUES
 (1,1,'Mail','hash1','confidential','confidential',1),(2,2,'Other','hash2','','',1);
 INSERT INTO logs(id,site_id,service_id,timestamp_ms,severity,message,extra,created_at) VALUES
 (12,1,1,unixepoch()*1000,'warn','blocked','{"can_auto_respond":false,"channel":"email","customer":{"name":"confidential"},"order":{"total":"confidential"},"pipeline_log":[{"block_reason":"policy","text":"test@confidential.com","api_key":"confidential"}]}',1),
 (13,2,2,unixepoch()*1000,'warn','confidential','{"channel":"confidential"}',1);`)
	if err != nil {
		t.Fatal(err)
	}
	f.check(grantRequest("POST", "/api/ai", strings.Replace(grantBody, `"sessions"`, `"log_details"`, 1), f.owner), 400)
	limited := f.issueScopes("sessions")
	if strings.Contains(f.rpc(limited, "tools/list", nil, false), `"get_log"`) {
		t.Fatal("details exposed without Logs")
	}
	full := f.issueScopes("logs")
	legacy := f.issueScopes("logs", "log_details")
	if _, err := f.s.store.DB.Exec("UPDATE ai_grants SET scopes='logs log_details' WHERE access_hash=?", aiHash(legacy)); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(f.check(grantRequest("GET", "/api/ai", "", f.owner), 200), "log_details") {
		t.Fatal("retired scope displayed")
	}
	for _, tok := range []string{legacy, full} {
		list := f.rpc(tok, "tools/list", nil, false)
		if !strings.Contains(list, `"get_log"`) {
			t.Fatal(list)
		}
		r := f.readRows(tok, "search_logs", object{"site_id": 1}, 1)[0]
		if r["log_url"] != grantOrigin+"/logs/log/12" || r["extra"] != nil || r["has_extra"] != float64(1) {
			t.Fatal(r)
		}
	}
	f.readRows(legacy, "get_log", object{"site_id": 1, "log_id": 12}, 1)
	f.rpc(limited, "tools/call", object{"name": "get_log", "arguments": object{"site_id": 1, "log_id": 12}}, true)
	f.rpc(full, "tools/call", object{"name": "get_log", "arguments": object{"site_id": 1}}, true)
	f.readRows(full, "get_log", object{"site_id": 1, "log_id": 13}, 0)
	r := f.readRows(full, "get_log", object{"site_id": 1, "log_id": 12, "limit": 2}, 1)[0]
	if r["next_offset"] != float64(2) || r["omitted_fields"] != true || r["log_url"] != grantOrigin+"/logs/log/12" {
		t.Fatal(r)
	}
	items := r["extra"].([]any)
	if items[0].(object)["value"] != false || items[1].(object)["value"] != "email" {
		t.Fatal(items)
	}
	r = f.readRows(full, "get_log", object{"site_id": 1, "log_id": 12, "offset": 2}, 1)[0]
	items = r["extra"].([]any)
	if len(items) != 2 || items[0].(object)["value"] != "policy" || items[1].(object)["value"] != "[redacted]" || r["next_offset"] != nil {
		t.Fatal(r)
	}
}

func TestAILogDetailChunks(t *testing.T) {
	message := strings.Repeat("x", 1020) + " tux_svc_confidential " + strings.Repeat("é", 600)
	raw := `{"pipeline_log":"[{\"block_reason\":\"policy\",\"api-key\":\"confidential\"}]","purchase":{"id":"confidential"}}`
	var text, reason string
	for offset := 0; offset < 10; offset++ {
		row := object{"raw_extra": raw, "raw_message": message}
		aiLogDetails(row, offset, 1)
		if strings.Contains(aiOutput([]object{row}), "confidential") || row["raw_extra"] != nil || row["raw_message"] != nil {
			t.Fatal("private field leaked")
		}
		if offset == 0 {
			text = row["message"].(string)
		}
		item := row["extra"].([]object)[0]
		switch item["path"] {
		case "extra.pipeline_log[0].block_reason":
			reason = item["value"].(string)
		case "message_continued":
			text += item["value"].(string)
		default:
			t.Fatal(item)
		}
		if row["next_offset"] == nil {
			break
		}
		if row["next_offset"] != offset+1 {
			t.Fatal("bad offset")
		}
	}
	if reason != "policy" || text != diagnosticText(message) {
		t.Fatal("missing or corrupt diagnostics")
	}
}

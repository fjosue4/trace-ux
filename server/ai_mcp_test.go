package main

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func (f *grantFixture) rpc(token, method string, params object, wantError bool) string {
	f.t.Helper()
	raw, err := json.Marshal(object{"jsonrpc": "2.0", "method": method, "id": "test", "params": params})
	if err != nil {
		f.t.Fatal(err)
	}
	r := grantRequest("POST", "/mcp", string(raw), "")
	r.Header.Set("Authorization", "Bearer "+token)
	body := f.check(r, 200)
	var resp struct {
		Result json.RawMessage
		Error  json.RawMessage
	}
	if json.Unmarshal([]byte(body), &resp) != nil || (resp.Error != nil) != wantError || (resp.Result == nil) != wantError {
		f.t.Fatalf("%s %v: %s", method, params, body)
	}
	return string(resp.Result)
}

func TestAIToolBoundaries(t *testing.T) {
	f := newGrantFixture(t)
	db := f.s.store.DB
	if _, err := f.s.store.CreateSite("hidden", "https://hidden.example"); err != nil {
		t.Fatal(err)
	}
	for id, label := range []string{"visible", "hidden"} {
		site := id + 1
		_, err := db.Exec(`
 INSERT INTO services(id,site_id,name,key_hash,key_prefix,key_suffix,created_at) VALUES(?2,?2,?1,?1,'confidential','confidential',1);
 INSERT INTO sessions(id,site_id,started_at,last_seen,duration_ms,initial_url,user_id) VALUES(?1,?2,unixepoch(),unixepoch(),5000,'https://example.org/checkout?token=confidential','customer');
 INSERT INTO ai_replay_state(session_id,status,generation) VALUES(?1,'ready','test');
 INSERT INTO ai_replay_events(session_id,ordinal,timestamp_ms,kind,url,element,label,x,y,node_id) VALUES
 (?1,0,unixepoch()*1000,'click','/checkout','button',?1,1,2,3),
 (?1,1,unixepoch()*1000,'popup','/checkout','dialog',?1,0,0,4);
 INSERT INTO pages(session_id,idx,url,entered_at) VALUES(?1,0,'https://example.org/'||?1||'#confidential',unixepoch());
 INSERT INTO custom_events(session_id,ts,name) VALUES(?1,unixepoch()*1000,?1);
 INSERT INTO logs(site_id,session_id,client_seq,timestamp_ms,severity,message,extra,created_at) VALUES(?2,?1,1,unixepoch()*1000,'error',?1||' Bearer confidential a@example.org','confidential',unixepoch());
 INSERT INTO performance_metrics(site_id,bucket_start,endpoint,request_count) VALUES(?2,unixepoch(),?1,?2);
 INSERT INTO tickets(id,site_id,visitor_key,email,subject,created_at,updated_at) VALUES(?2,?2,'confidential','confidential',?1,unixepoch(),unixepoch());
 INSERT INTO ticket_messages(ticket_id,author,body,created_at) VALUES(?2,'visitor',?1,unixepoch());
 INSERT INTO feedback(site_id,rating,comment,created_at) VALUES(?2,5,?1,unixepoch());
 INSERT INTO analyze_reports(owner_user_id,name,visibility,source,site_id,definition,created_at,updated_at)
 VALUES(1,?1,'private','event',?2,json_object('source','event','site_id',?2,'match',json_object('name',?1)),1,1),(2,'confidential','private','event',?2,'{}',1,1);`, label, site)
		if err != nil {
			t.Fatal(err)
		}
	}
	narrow := f.issue()
	list := f.rpc(narrow, "tools/list", nil, false)
	if strings.Contains(list, "search_logs") || !strings.Contains(list, "get_session") || strings.Contains(list, `"required":null`) {
		t.Fatal(list)
	}
	grant := strings.Replace(grantBody, `"sessions"`, `"sessions","logs","tickets","analytics","feedback","performance"`, 1)
	var resp struct{ Token string }
	if err := json.Unmarshal([]byte(f.check(grantRequest("POST", "/api/ai", grant, f.owner), 201)), &resp); err != nil {
		t.Fatal(err)
	}
	token := resp.Token
	call := func(tok, name string, args object, deny bool) string {
		t.Helper()
		return f.rpc(tok, "tools/call", object{"name": name, "arguments": args}, deny)
	}
	for _, tool := range aiTools {
		args := object{}
		if tool.name != "list_sites" {
			args["site_id"] = 1
		}
		if strings.Contains(tool.required, "session_id") {
			args["session_id"] = "visible"
		}
		if tool.name == "get_log" {
			args["log_id"] = 1
		}
		if tool.name == "get_report_results" {
			args["report_id"] = 1
		}
		if tool.name == "get_ticket" {
			args["ticket_id"] = 1
		}
		if tool.scope != "" && tool.scope != "sessions" {
			call(narrow, tool.name, args, true)
		}
		result := call(token, tool.name, args, false)
		for _, s := range []string{"hidden", "confidential", "a@example.org", "site_key", "untrusted_data\\\":[]"} {
			if strings.Contains(result, s) {
				t.Errorf("%s: unexpected %q in %s", tool.name, s, result)
			}
		}
		if tool.name == "list_sites" {
			continue
		}
		args["site_id"] = 2
		call(token, tool.name, args, true)
		args["site_id"] = 1
		if args["ticket_id"] != nil || args["session_id"] != nil {
			if args["ticket_id"] != nil {
				args["ticket_id"] = 2
			} else {
				args["session_id"] = "hidden"
			}
			if result := call(token, tool.name, args, false); !strings.Contains(result, `untrusted_data\":[]`) {
				t.Errorf("cross-site ID returned data: %s", result)
			}
		}
	}
	for _, id := range []int{2, 3} {
		call(token, "get_report_results", object{"site_id": 1, "report_id": id}, true)
	}
	r := grantRequest("DELETE", "/api/sites/1", "", "")
	r.Header.Set("Authorization", "Bearer "+token)
	f.check(r, 401)
	history := f.check(grantRequest("GET", "/api/ai", "", f.owner), 200)
	if !strings.Contains(history, "list_reports") || strings.Contains(history, "visible") {
		t.Fatalf("invalid activity: %s", history)
	}
	if _, err := db.Exec("DELETE FROM sites WHERE id=1"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("INSERT INTO sites(id,name,site_key,created_at) VALUES(1,'replacement','replacement',1)"); err != nil {
		t.Fatal(err)
	}
	call(token, "search_sessions", object{"site_id": 1}, true)
	if result := call(token, "list_sites", object{}, false); strings.Contains(result, "replacement") {
		t.Fatal(result)
	}
}

func TestAIReadOnlyAdmin(t *testing.T) {
	f := newGrantFixture(t)
	body := strings.Replace(grantBody, `"user_id":1`, `"user_id":2`, 1)
	var out struct{ Token string }
	if err := json.Unmarshal([]byte(f.check(grantRequest("POST", "/api/ai", body, f.other), 201)), &out); err != nil {
		t.Fatal(err)
	}
	f.rpc(out.Token, "tools/call", object{"name": "delete_session"}, true)
	for i := 0; i < 59; i++ {
		f.rpc(out.Token, "ping", nil, false)
	}
	f.bearer(out.Token, 429)
}

func TestAIResponseFiltering(t *testing.T) {
	for _, s := range []string{"Bearer confidential", "password=confidential", "/a?query=confidential", "a@confidential.com", "tux_svc_confidential", "tux_apm_confidential", "https://confidential:secret@example.org/path", "tux_ro_confidential", "tux_rf_confidential", "https://example.com/#confidential", fmt.Sprintf("%064x", 1)} {
		out := aiOutput([]map[string]any{{"message": s}})
		if strings.Contains(out, "confidential") || strings.Contains(out, s) {
			t.Error(out)
		}
	}
}

func TestAIInvalidCalls(t *testing.T) {
	f := newGrantFixture(t)
	token := f.issue()
	for _, args := range []object{{}, {"site_id": 0}, {"site_id": 1, "limit": 51}, {"site_id": 1, "offset": -1}, {"site_id": 1, "from": 1}, {"site_id": 1, "sql": "DELETE"}, {"site_id": 1, "Site": 2}, {"site_id": "1"}} {
		f.rpc(token, "tools/call", object{"name": "search_sessions", "arguments": args}, true)
	}
	for _, name := range []string{"delete_session", "reply_ticket", "update_user", "http_request"} {
		f.rpc(token, "tools/call", object{"name": name, "arguments": object{"site_id": 1}}, true)
	}
	f.rpc(token, "resources/read", object{"uri": "file:///data"}, true)
}

package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"trace-ux/server/store"
)

const (
	grantOrigin     = "https://trace.example"
	grantRedirect   = "https://claude.ai/api/mcp/auth_callback"
	grantClient     = "https://claude.ai/oauth/mcp-oauth-client-metadata"
	grantBody       = `{"user_id":1,"name":"personal","password":"test-password","sites":[1],"scopes":["sessions"],"days":7}`
	grantInitialize = `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25","capabilities":{},"clientInfo":{"name":"test","version":"1"}}}`
)

type grantFixture struct {
	t            *testing.T
	s            *Server
	h            http.Handler
	owner, other string
	ownerID      int64
}

func newGrantFixture(t *testing.T) *grantFixture {
	t.Helper()
	s, _ := newTestServer(t)
	s.cfg.SecureCookies = true
	s.cfg.AIOrigin = grantOrigin
	if _, err := s.store.CreateSite("test", "https://test.example"); err != nil {
		t.Fatal(err)
	}
	hash, err := store.HashPassword("test-password")
	if err != nil {
		t.Fatal(err)
	}
	user := func(name, role string) (int64, string) {
		u, err := s.store.CreateUser(name, hash, role)
		if err != nil {
			t.Fatal(err)
		}
		session, err := s.store.CreateAuthSession(u.ID)
		if err != nil {
			t.Fatal(err)
		}
		return u.ID, session
	}
	id, owner := user("owner", "viewer")
	_, other := user("other", "admin")
	return &grantFixture{t, s, s.routes(), owner, other, id}
}

func grantRequest(method, path, body, cookie string) *http.Request {
	r := httptest.NewRequest(method, grantOrigin+path, strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Accept", "application/json, text/event-stream")
	if cookie != "" {
		r.AddCookie(&http.Cookie{Name: authCookie, Value: cookie})
		r.Header.Set("Origin", grantOrigin)
		r.Header.Set("X-TraceUX-AI", "1")
	}
	return r
}

func (f *grantFixture) check(r *http.Request, want int) string {
	f.t.Helper()
	w := httptest.NewRecorder()
	f.h.ServeHTTP(w, r)
	if w.Code != want {
		f.t.Fatalf("%s %s: got %d, want %d", r.Method, r.URL.Path, w.Code, want)
	}
	if (want == 200 || want == 201) && !strings.HasPrefix(r.URL.Path, "/.well-known/") {
		if w.Header().Get("Cache-Control") != "no-store" {
			f.t.Fatal("sensitive response was cacheable")
		}
	}
	return w.Body.String()
}

func (f *grantFixture) bearer(token string, want int) {
	f.t.Helper()
	r := grantRequest("POST", "/mcp", grantInitialize, "")
	r.Header.Set("Authorization", "Bearer "+token)
	if body := f.check(r, want); want == 200 && !strings.Contains(body, `"serverInfo"`) {
		f.t.Fatal("initialize failed")
	}
}

func (f *grantFixture) issue() string {
	f.t.Helper()
	var out struct{ Token string }
	body := f.check(grantRequest("POST", "/api/ai", grantBody, f.owner), 201)
	if json.Unmarshal([]byte(body), &out) != nil || !strings.HasPrefix(out.Token, "tux_ro_") {
		f.t.Fatal("missing personal token")
	}
	return out.Token
}

func TestAIManagementGuards(t *testing.T) {
	f := newGrantFixture(t)
	create := func() *http.Request { return grantRequest("POST", "/api/ai", grantBody, f.owner) }
	f.check(grantRequest("POST", "/api/ai", grantBody, ""), 401)
	f.check(grantRequest("GET", "/api/ai", "", ""), 401)
	// A second tab may have switched accounts after the form was rendered.
	f.check(grantRequest("POST", "/api/ai", grantBody, f.other), 403)
	for _, header := range []string{"Origin", "X-TraceUX-AI"} {
		r := create()
		r.Header.Del(header)
		f.check(r, 403)
	}
	r := create()
	r.Header.Set("Origin", "https://evil.example")
	f.check(r, 403)
	f.check(grantRequest("POST", "/api/ai", strings.ReplaceAll(grantBody, "test-password", "wrong"), f.owner), 403)
	for _, replacement := range [][2]string{
		{"sessions", "admin"}, {`["sessions"]`, "[]"}, {"[1]", "[]"}, {"[1]", "[1,1]"}, {"[1]", "[999]"},
		{":7", ":0"}, {":7", ":91"}, {`"days":7`, `"days":7,"role":"admin"`},
	} {
		body := strings.ReplaceAll(grantBody, replacement[0], replacement[1])
		f.check(grantRequest("POST", "/api/ai", body, f.owner), 400)
	}
	var n int
	if err := f.s.store.DB.QueryRow("SELECT count(*) FROM ai_grants").Scan(&n); err != nil || n != 0 {
		t.Fatalf("unexpected grants after rejection: count %d, error %v", n, err)
	}
}

func TestAIPersonalTokenIsolation(t *testing.T) {
	f := newGrantFixture(t)
	token := f.issue()
	f.bearer(token, 200)
	f.bearer(f.owner, 401)
	f.check(grantRequest("POST", "/mcp", grantInitialize, f.owner), 401)
	f.check(grantRequest("GET", "/api/auth/me", "", token), 401)
	r := grantRequest("POST", "/mcp", grantInitialize, "")
	r.Header.Set("Authorization", "Bearer "+token)
	r.Header.Set("Origin", "https://evil.example")
	f.check(r, 403)
	var id, hash string
	if err := f.s.store.DB.QueryRow("SELECT id,access_hash FROM ai_grants").Scan(&id, &hash); err != nil {
		t.Fatal(err)
	}
	if hash != aiHash(token) || hash == token {
		t.Fatal("personal token not stored as digest")
	}
	list := f.check(grantRequest("GET", "/api/ai", "", f.owner), 200)
	if !json.Valid([]byte(list)) || !strings.Contains(list, id) || strings.Contains(list, token) || strings.Contains(list, hash) {
		t.Fatal("invalid connection list or secret disclosure")
	}
	if strings.Contains(f.check(grantRequest("GET", "/api/ai", "", f.other), 200), id) {
		t.Fatal("another account saw a private grant")
	}
	f.check(grantRequest("DELETE", "/api/ai/"+id, "", f.other), 200)
	f.bearer(token, 200)
	f.check(grantRequest("DELETE", "/api/ai/"+id, "", f.owner), 200)
	f.bearer(token, 401)
}

func TestAIGrantInvalidation(t *testing.T) {
	f := newGrantFixture(t)
	token := f.issue()
	if _, err := f.s.store.DB.Exec("UPDATE ai_grants SET expires=unixepoch()-1"); err != nil {
		t.Fatal(err)
	}
	f.bearer(token, 401)
	token = f.issue()
	if err := f.s.store.UpdateUserRole(f.ownerID, "admin"); err != nil {
		t.Fatal(err)
	}
	f.bearer(token, 401)
	token = f.issue()
	replacement, err := store.HashPassword("test-password")
	if err != nil {
		t.Fatal(err)
	}
	if err := f.s.store.UpdateUserPassword(f.ownerID, replacement); err != nil {
		t.Fatal(err)
	}
	f.bearer(token, 401)
	token = f.issue()
	if err := f.s.store.DeleteUser(f.ownerID); err != nil {
		t.Fatal(err)
	}
	f.bearer(token, 401)
}

func TestAIOAuthConsentAndRotation(t *testing.T) {
	f := newGrantFixture(t)
	verifier := strings.Repeat("P", 64)
	auth := url.Values{"client_id": {grantClient}, "redirect_uri": {grantRedirect}, "response_type": {"code"},
		"resource": {grantOrigin + "/mcp"}, "scope": {"traceux.read offline_access"}, "state": {"opaque+state/="},
		"code_challenge_method": {"S256"}, "code_challenge": {aiHash(verifier)}}
	consent := func(query string, want int) string {
		t.Helper()
		body := strings.TrimSuffix(grantBody, "}") + `,"authorization":"` + query + `"}`
		return f.check(grantRequest("POST", "/api/ai", body, f.owner), want)
	}
	for key, bad := range map[string]string{"client_id": "unknown", "redirect_uri": grantRedirect + "/elsewhere", "code_challenge_method": "plain", "code_challenge": "", "state": "", "scope": "admin", "resource": "https://evil.example/mcp"} {
		old := auth.Get(key)
		auth.Set(key, bad)
		consent(auth.Encode(), 400)
		auth.Set(key, old)
	}
	consent(auth.Encode()+"&client_id=ChatGPT", 400)
	var out struct{ Redirect string }
	if err := json.Unmarshal([]byte(consent(auth.Encode(), 200)), &out); err != nil {
		t.Fatal(err)
	}
	callback, err := url.Parse(out.Redirect)
	if err != nil || !strings.HasPrefix(out.Redirect, grantRedirect+"?") || callback.Query().Get("state") != auth.Get("state") || callback.Query().Get("iss") != grantOrigin {
		t.Fatal("unexpected authorization callback")
	}
	code := callback.Query().Get("code")
	if code == "" {
		t.Fatal("missing code")
	}
	f.bearer(code, 401)
	f.canDisable(f.other, true) // A pending OAuth code is not a usable token.
	meta := f.check(grantRequest("GET", "/.well-known/oauth-protected-resource/mcp", "", ""), 200)
	if !strings.Contains(meta, grantOrigin+"/mcp") {
		t.Fatal("invalid resource metadata")
	}
	issuer := f.check(grantRequest("GET", "/.well-known/oauth-authorization-server", "", ""), 200)
	if !strings.Contains(issuer, grantOrigin+"/oauth/token") || !strings.Contains(issuer, `"client_id_metadata_document_supported":true`) {
		t.Fatal("invalid authorization server metadata")
	}
	type tokens struct {
		Access  string `json:"access_token"`
		Refresh string `json:"refresh_token"`
	}
	exchange := func(form url.Values, want int) tokens {
		t.Helper()
		r := grantRequest("POST", "/oauth/token", form.Encode(), "")
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")

		body := f.check(r, want)
		var out tokens
		if err := json.Unmarshal([]byte(body), &out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	form := url.Values{"code": {code}, "grant_type": {"authorization_code"}, "redirect_uri": {grantRedirect}, "code_verifier": {verifier}, "client_id": {grantClient}, "client_secret": {"wrong"}}
	exchange(form, 401)
	form.Del("client_secret")
	form.Set("code_verifier", strings.Repeat("Z", 64))
	exchange(form, 400)
	form.Set("code_verifier", verifier)
	form.Set("redirect_uri", grantRedirect+"/other")
	exchange(form, 400)
	form.Set("redirect_uri", grantRedirect)
	form.Set("resource", "https://evil.example/mcp")
	exchange(form, 400)
	form.Set("resource", grantOrigin+"/mcp")
	pair := exchange(form, 200)
	exchange(form, 400)
	access := pair.Access
	refresh := pair.Refresh
	f.bearer(access, 200)
	f.canDisable(f.other, false)
	f.bearer(refresh, 401)
	form = url.Values{"client_id": {grantClient}, "grant_type": {"refresh_token"}, "refresh_token": {refresh}}
	form.Set("client_id", "https://chatgpt.com/oauth/client.json")
	exchange(form, 400)
	form.Set("client_id", grantClient)
	form.Set("scope", "admin")
	exchange(form, 400)
	form.Del("scope")
	rotated := exchange(form, 200)
	f.bearer(access, 401)
	newAccess := rotated.Access
	f.bearer(newAccess, 200)
	exchange(form, 400)
	f.bearer(newAccess, 401)
	if err := json.Unmarshal([]byte(consent(auth.Encode(), 200)), &out); err != nil {
		t.Fatal(err)
	}
	callback, _ = url.Parse(out.Redirect)
	pair = exchange(url.Values{"grant_type": {"authorization_code"}, "client_id": {grantClient}, "redirect_uri": {grantRedirect}, "code_verifier": {verifier}, "code": {callback.Query().Get("code")}}, 200)
	newAccess = pair.Access
	if _, err := f.s.store.DB.Exec("UPDATE ai_grants SET access_until=unixepoch()-1"); err != nil {
		t.Fatal(err)
	}
	f.bearer(newAccess, 401)
	f.canDisable(f.other, false) // A working refresh token keeps the connection active.
	f.check(toggleAI(f.other, false), 403)
	form.Set("refresh_token", pair.Refresh)
	if err := f.s.store.UpdateUserRole(f.ownerID, "admin"); err != nil {
		t.Fatal(err)
	}
	exchange(form, 400)
	f.canDisable(f.other, true)
}

func TestAIOptInConfiguration(t *testing.T) {
	t.Setenv("TRACE_UX_AI_ORIGIN", "")
	cfg := Config{SecureCookies: true}
	if err := cfg.configureAI(); err != nil || cfg.AIOrigin != "" {
		t.Fatal("AI must start disabled")
	}
	s, _ := newTestServer(t)
	w := httptest.NewRecorder()
	s.routes().ServeHTTP(w, grantRequest("POST", "/mcp", grantInitialize, ""))
	if w.Code != 404 {
		t.Fatalf("disabled MCP endpoint returned %d", w.Code)
	}
	for _, invalid := range []string{"http://trace.example", "https://trace.example/app", "https://user@trace.example", "https://trace.example?query"} {
		t.Setenv("TRACE_UX_AI_ORIGIN", invalid)
		if cfg.configureAI() == nil {
			t.Errorf("accepted invalid origin %q", invalid)
		}
	}
	t.Setenv("TRACE_UX_AI_ORIGIN", grantOrigin)
	cfg.SecureCookies = false
	if cfg.configureAI() == nil {
		t.Fatal("AI enabled without secure cookies")
	}
	cfg.SecureCookies = true
	if err := cfg.configureAI(); err != nil || cfg.AIOrigin != grantOrigin {
		t.Fatal("expected built-in OAuth clients on HTTPS")
	}
}

func TestAIChatGPTBinding(t *testing.T) {
	f := newGrantFixture(t)
	const id = "https://chatgpt.com/oauth/client.json"
	const redirect = "https://chatgpt.com/connector_platform_oauth_redirect"
	v := strings.Repeat("X", 64)
	auth := url.Values{"client_id": {id}, "redirect_uri": {redirect}, "response_type": {"code"}, "state": {"check"}, "code_challenge_method": {"S256"}, "code_challenge": {aiHash(v)}, "resource": {grantOrigin + "/mcp"}}
	create := func(want int) string {
		body := strings.TrimSuffix(grantBody, "}") + `,"authorization":"` + auth.Encode() + `"}`
		return f.check(grantRequest("POST", "/api/ai", body, f.owner), want)
	}
	var out struct{ Redirect string }
	if json.Unmarshal([]byte(create(200)), &out) != nil {
		t.Fatal("missing callback")
	}
	callback, err := url.Parse(out.Redirect)
	if err != nil || !strings.HasPrefix(out.Redirect, redirect+"?") {
		t.Fatal("unexpected callback")
	}
	form := url.Values{"client_id": {id}, "redirect_uri": {redirect}, "code_verifier": {v}, "grant_type": {"authorization_code"}, "code": {callback.Query().Get("code")}}
	r := grantRequest("POST", "/oauth/token", form.Encode(), "")
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	var pair struct {
		Access string `json:"access_token"`
	}
	if json.Unmarshal([]byte(f.check(r, 200)), &pair) != nil {
		t.Fatal("missing token")
	}
	f.bearer(pair.Access, 200)
	auth.Set("redirect_uri", grantRedirect)
	create(400)
}

func toggleAI(cookie string, enabled bool) *http.Request {
	body := `{"enabled":false}`
	if enabled {
		body = `{"enabled":true}`
	}
	return grantRequest("PUT", "/api/ai/settings", body, cookie)
}

func (f *grantFixture) canDisable(cookie string, want bool) {
	f.t.Helper()
	var result struct {
		CanDisable *bool `json:"can_disable"`
	}
	body := f.check(grantRequest("GET", "/api/ai", "", cookie), 200)
	if json.Unmarshal([]byte(body), &result) != nil || result.CanDisable == nil || *result.CanDisable != want {
		f.t.Fatalf("want can_disable=%v, got %s", want, body)
	}
}

func TestAIAdminSwitch(t *testing.T) {
	s, _ := newTestServer(t)
	s.cfg.SecureCookies = true
	if err := s.store.EnsureAdmin("test-password"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.store.CreateSite("test", "https://test.example"); err != nil {
		t.Fatal(err)
	}
	admin, err := s.store.CreateAuthSession(1)
	if err != nil {
		t.Fatal(err)
	}
	viewer, err := s.store.CreateUser("viewer", "unused", "viewer")
	if err != nil {
		t.Fatal(err)
	}
	other, err := s.store.CreateAuthSession(viewer.ID)
	if err != nil {
		t.Fatal(err)
	}
	f := &grantFixture{t: t, s: s, h: s.routes(), owner: admin, other: other, ownerID: 1}
	settings := func(enabled bool) {
		t.Helper()
		var out struct {
			Enabled  bool
			Endpoint string
		}
		body := f.check(grantRequest("GET", "/api/ai", "", f.owner), 200)
		if json.Unmarshal([]byte(body), &out) != nil || out.Enabled != enabled || (enabled && out.Endpoint != grantOrigin+"/mcp") || (!enabled && out.Endpoint != "") {
			t.Fatal(body)
		}
	}
	settings(false)
	f.check(toggleAI("", true), 401)
	for _, header := range []string{"Origin", "X-TraceUX-AI"} {
		r := toggleAI(f.other, true)
		r.Header.Del(header)
		f.check(r, 403)
	}
	for _, bad := range []string{"http://trace.example", "https://evil.example", "null"} {
		r := toggleAI(f.other, true)
		r.Header.Set("Origin", bad)
		f.check(r, 403)
	}
	for _, body := range []string{`{}`, `{"enabled":null}`, `{"enabled":true,"origin":"https://evil.example"}`} {
		f.check(grantRequest("PUT", "/api/ai/settings", body, f.other), 400)
	}
	f.s.cfg.SecureCookies = false
	f.check(toggleAI(f.other, true), 403)
	f.s.cfg.SecureCookies = true
	settings(false)
	f.check(toggleAI(f.other, true), 200)
	settings(true)
	token := f.issue()
	f.bearer(token, 200)
	f.h = f.s.routes()
	settings(true)
	f.bearer(token, 200)
	f.canDisable(f.owner, true)
	f.canDisable(f.other, false)
	f.check(toggleAI(f.other, false), 403)
	f.bearer(token, 200)
	f.check(toggleAI(f.owner, false), 200)
	settings(false)
	f.bearer(token, 404)
	// Simulate a create handler that captured the enabled origin before the pause.
	stale := &aiAPI{Server: s, origin: grantOrigin}
	w := httptest.NewRecorder()
	s.auth(stale.create)(w, grantRequest("POST", "/api/ai", grantBody, f.owner))
	if w.Code != 409 {
		t.Fatalf("stale settings allowed grant creation: %d", w.Code)
	}
	f.check(grantRequest("POST", "/oauth/token", "", ""), 404)
	f.check(grantRequest("POST", "/api/ai", grantBody, f.owner), 404)
	f.check(grantRequest("GET", "/.well-known/oauth-authorization-server", "", ""), 404)
	f.check(grantRequest("GET", "/.well-known/oauth-protected-resource/mcp", "", ""), 404)
	// A saved pause takes precedence over a legacy deployment default.
	f.s.cfg.AIOrigin = grantOrigin
	f.h = f.s.routes()
	settings(false)
	f.bearer(token, 404)
	f.check(toggleAI(f.other, true), 200)
	f.bearer(token, 200)
	f.check(toggleAI(f.owner, false), 200)
	var list struct{ Grants []struct{ ID string } }
	if err := json.Unmarshal([]byte(f.check(grantRequest("GET", "/api/ai", "", f.owner), 200)), &list); err != nil || len(list.Grants) != 1 {
		t.Fatal("paused grant missing")
	}
	f.check(grantRequest("DELETE", "/api/ai/"+list.Grants[0].ID, "", f.owner), 200)
	f.check(toggleAI(f.other, true), 200)
	f.bearer(token, 401)
	f.canDisable(f.other, true)
}

func TestAIProtectsActiveConnectionsAcrossUsers(t *testing.T) {
	f := newGrantFixture(t)
	// This fixture has a viewer with ID 1 and a different administrator.
	f.canDisable(f.owner, true)
	f.check(toggleAI(f.owner, false), 200)
	f.check(toggleAI(f.owner, true), 200)
	f.canDisable(f.other, true)
	token := f.issue()
	f.canDisable(f.owner, false)
	f.canDisable(f.other, false)
	f.check(toggleAI(f.owner, false), 403)
	f.check(toggleAI(f.other, false), 403)
	f.bearer(token, 200)
	// Recreating the name on another account cannot recover the override.
	u, err := f.s.store.CreateUser("admin", "unused", "admin")
	if err != nil {
		t.Fatal(err)
	}
	replacement, err := f.s.store.CreateAuthSession(u.ID)
	if err != nil {
		t.Fatal(err)
	}
	f.canDisable(replacement, false)
	f.check(toggleAI(replacement, false), 403)
	other := f.check(grantRequest("GET", "/api/ai", "", f.other), 200)
	if !strings.Contains(other, `"grants":[]`) {
		t.Fatal("another user's token was disclosed")
	}
	if _, err := f.s.store.DB.Exec("UPDATE ai_grants SET expires=unixepoch()"); err != nil {
		t.Fatal(err)
	}
	f.canDisable(f.other, true)
	f.check(toggleAI(f.other, false), 200)
	f.check(toggleAI(f.owner, true), 200)
	f.issue()
	f.issue()
	var grants struct{ Grants []struct{ ID string } }
	if json.Unmarshal([]byte(f.check(grantRequest("GET", "/api/ai", "", f.owner), 200)), &grants) != nil || len(grants.Grants) != 2 {
		t.Fatal("missing grant")
	}
	f.check(grantRequest("DELETE", "/api/ai/"+grants.Grants[0].ID, "", f.owner), 200)
	f.canDisable(f.owner, false)
	f.check(toggleAI(f.other, false), 403)
	f.check(grantRequest("DELETE", "/api/ai/"+grants.Grants[1].ID, "", f.owner), 200)
	f.canDisable(f.owner, true)
	f.check(toggleAI(f.owner, false), 200)
}

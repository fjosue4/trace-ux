package main

import (
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"trace-ux/server/store"
)

const browserLogBody = `{"logs":[{"severity":"error","message":"[engage-error] File upload failed"}]}`

func browserLogRequest(t *testing.T, method, url, key, origin, body string) *http.Response {
	t.Helper()
	req, err := http.NewRequest(method, url+"/api/logs/ingest", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	if method == http.MethodOptions {
		req.Header.Set("Access-Control-Request-Method", "POST")
		req.Header.Set("Access-Control-Request-Headers", "content-type,x-traceux-service-key")
	} else {
		req.Header.Set("Content-Type", "application/json")
	}
	if key != "" {
		req.Header.Set("X-TraceUX-Service-Key", key)
	}
	if origin != "" {
		req.Header.Set("Origin", origin)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	return resp
}

func TestServiceKeysStayServerOnlyByDefault(t *testing.T) {
	srv, ts := newTestServer(t)
	site := mustCreateNotifyTestSite(t, srv)
	service, key, err := srv.store.CreateService(site.ID, "billing-api")
	if err != nil {
		t.Fatal(err)
	}
	if service.BrowserLogs || len(service.BrowserOrigins) != 0 {
		t.Fatalf("new service defaults = %v %v, want browser logs off", service.BrowserLogs, service.BrowserOrigins)
	}

	// A row written the way pre-v33 code wrote it gets the column defaults.
	if _, err := srv.store.DB.Exec(`INSERT INTO services (site_id, name, key_hash, key_prefix, key_suffix, created_at)
		VALUES (?, 'legacy', 'legacy-hash', 'tux_svc_', 'abcd', 1)`, site.ID); err != nil {
		t.Fatal(err)
	}
	services, err := srv.store.ListServices(site.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range services {
		if s.BrowserLogs || s.BrowserOrigins == nil || len(s.BrowserOrigins) != 0 {
			t.Fatalf("service %q = browser_logs %v origins %#v, want off and []", s.Name, s.BrowserLogs, s.BrowserOrigins)
		}
	}

	// Server callers (no Origin) behave exactly as before.
	if resp := browserLogRequest(t, http.MethodPost, ts.URL, key, "", browserLogBody); resp.StatusCode != http.StatusOK || resp.Header.Get("Access-Control-Allow-Origin") != "" {
		t.Fatalf("server ingest: status %d, allow-origin %q", resp.StatusCode, resp.Header.Get("Access-Control-Allow-Origin"))
	}
	// No service opted in: the preflight keeps its old 404 and grants nothing.
	resp := browserLogRequest(t, http.MethodOptions, ts.URL, "", "https://acme.example", "")
	if resp.StatusCode != http.StatusNotFound || resp.Header.Get("Access-Control-Allow-Origin") != "" {
		t.Fatalf("preflight without opt-in: status %d, allow-origin %q", resp.StatusCode, resp.Header.Get("Access-Control-Allow-Origin"))
	}
	// A browser-style POST with a server-only key is still accepted (unchanged) but not readable cross-origin.
	resp = browserLogRequest(t, http.MethodPost, ts.URL, key, "https://acme.example", browserLogBody)
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Access-Control-Allow-Origin") != "" {
		t.Fatalf("server-only key from a browser: status %d, allow-origin %q", resp.StatusCode, resp.Header.Get("Access-Control-Allow-Origin"))
	}
}

func TestBrowserLogsUseSiteOriginWhenNoOriginsListed(t *testing.T) {
	srv, ts := newTestServer(t)
	site := mustCreateNotifyTestSite(t, srv)
	_, key, err := srv.store.CreateServiceWithBrowserLogs(site.ID, "web", store.ServiceBrowserLogs{Enabled: true})
	if err != nil {
		t.Fatal(err)
	}

	resp := browserLogRequest(t, http.MethodOptions, ts.URL, "", "https://acme.example", "")
	if resp.StatusCode != http.StatusNoContent || resp.Header.Get("Access-Control-Allow-Origin") != "https://acme.example" {
		t.Fatalf("preflight: status %d, allow-origin %q", resp.StatusCode, resp.Header.Get("Access-Control-Allow-Origin"))
	}
	if allowed := resp.Header.Get("Access-Control-Allow-Headers"); !strings.Contains(allowed, "X-TraceUX-Service-Key") {
		t.Fatalf("preflight allow-headers = %q", allowed)
	}
	resp = browserLogRequest(t, http.MethodPost, ts.URL, key, "https://acme.example", browserLogBody)
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Access-Control-Allow-Origin") != "https://acme.example" {
		t.Fatalf("browser ingest: status %d, allow-origin %q", resp.StatusCode, resp.Header.Get("Access-Control-Allow-Origin"))
	}
	if resp := browserLogRequest(t, http.MethodOptions, ts.URL, "", "https://evil.example", ""); resp.Header.Get("Access-Control-Allow-Origin") != "" {
		t.Fatal("preflight granted an origin no service allows")
	}
	if resp := browserLogRequest(t, http.MethodPost, ts.URL, key, "https://evil.example", browserLogBody); resp.Header.Get("Access-Control-Allow-Origin") != "" {
		t.Fatal("ingest granted an origin the service does not allow")
	}
}

func TestBrowserLogsExplicitOriginsAndRevocation(t *testing.T) {
	srv, ts := newTestServer(t)
	site := mustCreateNotifyTestSite(t, srv)
	service, key, err := srv.store.CreateServiceWithBrowserLogs(site.ID, "engage", store.ServiceBrowserLogs{
		Enabled: true,
		Origins: []string{"https://Engage.Example/", "https://engage.example", " http://localhost:3000 "},
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(service.BrowserOrigins, ","); got != "https://engage.example,http://localhost:3000" {
		t.Fatalf("normalized origins = %q", got)
	}
	for _, origin := range []string{"https://engage.example", "http://localhost:3000"} {
		if resp := browserLogRequest(t, http.MethodPost, ts.URL, key, origin, browserLogBody); resp.Header.Get("Access-Control-Allow-Origin") != origin {
			t.Fatalf("origin %s not granted", origin)
		}
	}
	// With an explicit list the site URL is no longer implied.
	if resp := browserLogRequest(t, http.MethodOptions, ts.URL, "", "https://acme.example", ""); resp.Header.Get("Access-Control-Allow-Origin") != "" {
		t.Fatal("site origin granted although the service lists its own origins")
	}

	if err := srv.store.RevokeServiceKey(site.ID, service.ID); err != nil {
		t.Fatal(err)
	}
	if resp := browserLogRequest(t, http.MethodOptions, ts.URL, "", "https://engage.example", ""); resp.Header.Get("Access-Control-Allow-Origin") != "" {
		t.Fatal("preflight granted for a revoked key")
	}
}

func TestBrowserOriginValidation(t *testing.T) {
	srv, _ := newTestServer(t)
	site := mustCreateNotifyTestSite(t, srv)
	for _, bad := range []string{"engage.example", "ftp://engage.example", "https://engage.example/path", "https://engage.example?x=1", "https://user@engage.example"} {
		if _, _, err := srv.store.CreateServiceWithBrowserLogs(site.ID, "svc", store.ServiceBrowserLogs{Enabled: true, Origins: []string{bad}}); err == nil || !strings.Contains(err.Error(), "browser origin") {
			t.Fatalf("origin %q: err = %v, want browser origin error", bad, err)
		}
	}
}

func TestUpdateServiceKeepsBrowserLogsWhenFieldsOmitted(t *testing.T) {
	srv, ts := newTestServer(t)
	site := mustCreateNotifyTestSite(t, srv)
	service, _, err := srv.store.CreateServiceWithBrowserLogs(site.ID, "engage", store.ServiceBrowserLogs{Enabled: true, Origins: []string{"https://engage.example"}})
	if err != nil {
		t.Fatal(err)
	}
	cookie := loginAdminForServicesTest(t, ts.URL)

	patch := func(body string) (int, store.Service) {
		t.Helper()
		req, _ := http.NewRequest(http.MethodPatch, ts.URL+"/api/sites/"+itoa(site.ID)+"/services/"+itoa(service.ID), strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.AddCookie(cookie)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var updated store.Service
		json.NewDecoder(resp.Body).Decode(&updated)
		return resp.StatusCode, updated
	}

	// An older dashboard sends only name and severities: the opt-in survives.
	status, updated := patch(`{"name":"engage-web","inherit_severities":true,"severities":["error"]}`)
	if status != http.StatusOK || !updated.BrowserLogs || strings.Join(updated.BrowserOrigins, ",") != "https://engage.example" {
		t.Fatalf("legacy PATCH: %d %+v", status, updated)
	}
	// Turning it off keeps the origin list for later.
	status, updated = patch(`{"name":"engage-web","inherit_severities":true,"severities":["error"],"browser_logs":false}`)
	if status != http.StatusOK || updated.BrowserLogs || len(updated.BrowserOrigins) != 1 {
		t.Fatalf("disable PATCH: %d %+v", status, updated)
	}
	status, _ = patch(`{"name":"engage-web","inherit_severities":true,"severities":["error"],"browser_logs":true,"browser_origins":["not a url"]}`)
	if status != http.StatusBadRequest {
		t.Fatalf("invalid origin PATCH: got %d, want 400", status)
	}
}

func loginAdminForServicesTest(t *testing.T, baseURL string) *http.Cookie {
	t.Helper()
	resp, err := http.Post(baseURL+"/api/auth/login", "application/json", strings.NewReader(`{"password":"pw"}`))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || len(resp.Cookies()) == 0 {
		t.Fatalf("login: %d", resp.StatusCode)
	}
	return resp.Cookies()[0]
}

func itoa(v int64) string { return strconv.FormatInt(v, 10) }

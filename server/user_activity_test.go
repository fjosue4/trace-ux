package main

import (
	"encoding/json"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"trace-ux/server/store"
)

const (
	uaMacChrome = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0 Safari/537.36"
	uaIPhone    = "Mozilla/5.0 (iPhone; CPU iPhone OS 18_0 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.0 Mobile/15E148 Safari/604.1"
)

func activityGet(t *testing.T, url string, cookie *http.Cookie, headers map[string]string) *http.Response {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.AddCookie(cookie)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	return resp
}

func createActivityViewer(t *testing.T, baseURL string, admin *http.Cookie, name, password string) {
	t.Helper()
	resp := doReq(t, http.MethodPost, baseURL+"/api/users", admin, `{"username":"`+name+`","password":"`+password+`","role":"viewer"}`)
	resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create %s: %d", name, resp.StatusCode)
	}
}

func listActivity(t *testing.T, srv *Server, baseURL string, admin *http.Cookie) (map[string]store.UserWithActivity, string) {
	t.Helper()
	srv.userActivityWrites.Wait()
	resp := doReq(t, http.MethodGet, baseURL+"/api/users", admin, "")
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("list users: %d", resp.StatusCode)
	}
	var raw json.RawMessage
	if err := json.NewDecoder(resp.Body).Decode(&raw); err != nil {
		t.Fatal(err)
	}
	var users []store.UserWithActivity
	if err := json.Unmarshal(raw, &users); err != nil {
		t.Fatal(err)
	}
	out := map[string]store.UserWithActivity{}
	for _, u := range users {
		out[u.Username] = u
	}
	return out, string(raw)
}

func TestUserActivityRecordsDeviceAndCountry(t *testing.T) {
	srv, ts := newTestServer(t)
	_, loopback, _ := net.ParseCIDR("127.0.0.0/8")
	srv.cfg.TrustedProxyCIDRs = []*net.IPNet{loopback}

	admin := login(t, ts.URL, "admin", "pw")
	createActivityViewer(t, ts.URL, admin, "jane", "jane-pass-123")
	createActivityViewer(t, ts.URL, admin, "idle", "idle-pass-123")

	if users, _ := listActivity(t, srv, ts.URL, admin); users["idle"].LastSeen != 0 || users["idle"].Devices == nil || len(users["idle"].Devices) != 0 {
		t.Fatalf("unused account should have no activity and an empty device list: %+v", users["idle"])
	}

	before := time.Now().Unix()
	jane := login(t, ts.URL, "jane", "jane-pass-123")
	for _, h := range []map[string]string{
		{"User-Agent": uaMacChrome, "CF-IPCountry": "HN", "X-Forwarded-For": "203.0.113.9"},
		{"User-Agent": uaMacChrome, "CF-IPCountry": "HN", "X-Forwarded-For": "203.0.113.9"}, // same device: no second row
		{"User-Agent": uaIPhone, "CF-IPCountry": "AR"},
	} {
		activityGet(t, ts.URL+"/api/sites", jane, h).Body.Close()
	}

	users, raw := listActivity(t, srv, ts.URL, admin)
	got := map[string]int{}
	for _, d := range users["jane"].Devices {
		got[strings.Join([]string{d.Browser, d.OS, d.Device, d.Country}, "/")]++
		if d.FirstSeen < before || d.LastSeen < d.FirstSeen {
			t.Errorf("bad timestamps: %+v", d)
		}
	}
	if got["Chrome/macOS/desktop/HN"] != 1 || got["Safari/iOS/mobile/AR"] != 1 {
		t.Fatalf("jane's devices = %v", got)
	}
	if users["jane"].LastSeen < before {
		t.Fatalf("jane last seen = %d, want >= %d", users["jane"].LastSeen, before)
	}
	// Only coarse facts leave the server: no address, no raw UA, no pages.
	for _, leak := range []string{"203.0.113.9", "AppleWebKit", "/api/sites"} {
		if strings.Contains(raw, leak) {
			t.Errorf("activity response contains %q", leak)
		}
	}
}

func TestUserActivityIgnoresBackgroundAndRejectedRequests(t *testing.T) {
	srv, ts := newTestServer(t)
	admin := login(t, ts.URL, "admin", "pw")
	createActivityViewer(t, ts.URL, admin, "jane", "jane-pass-123")
	jane := login(t, ts.URL, "jane", "jane-pass-123")

	activityGet(t, ts.URL+"/api/sites", jane, map[string]string{"User-Agent": uaIPhone, backgroundRequestHeader: "1"}).Body.Close()
	activityGet(t, ts.URL+"/api/sites", &http.Cookie{Name: authCookie, Value: "nope"}, map[string]string{"User-Agent": uaIPhone}).Body.Close()

	users, _ := listActivity(t, srv, ts.URL, admin)
	for _, d := range users["jane"].Devices {
		if d.OS == "iOS" {
			t.Fatalf("background or unauthenticated request was recorded: %+v", d)
		}
	}
	if len(users["jane"].Devices) != 1 {
		t.Fatalf("login itself should be recorded once, got %+v", users["jane"].Devices)
	}
}

func TestUserActivityIsAdminOnlyAndOutlivesLogout(t *testing.T) {
	srv, ts := newTestServer(t)
	admin := login(t, ts.URL, "admin", "pw")
	createActivityViewer(t, ts.URL, admin, "jane", "jane-pass-123")
	jane := login(t, ts.URL, "jane", "jane-pass-123")

	resp := doReq(t, http.MethodGet, ts.URL+"/api/users", jane, "")
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("viewer listing users: %d, want 403", resp.StatusCode)
	}

	doReq(t, http.MethodPost, ts.URL+"/api/auth/logout", jane, "").Body.Close()
	users, _ := listActivity(t, srv, ts.URL, admin)
	if users["jane"].LastSeen == 0 {
		t.Fatal("logging out erased the user's activity")
	}
}

func TestRecordUserActivityKeepsFirstAndLatest(t *testing.T) {
	srv, ts := newTestServer(t)
	admin := login(t, ts.URL, "admin", "pw")
	createActivityViewer(t, ts.URL, admin, "jane", "jane-pass-123")
	rec, err := srv.store.GetUserByUsername("jane")
	if err != nil || rec == nil {
		t.Fatalf("lookup: %v", err)
	}
	for _, at := range []int64{1000, 3000, 2000} { // a late write must not move time back
		if err := srv.store.RecordUserActivity(rec.ID, "Chrome", "macOS", "desktop", "HN", time.Unix(at, 0)); err != nil {
			t.Fatal(err)
		}
	}
	users, _ := listActivity(t, srv, ts.URL, admin)
	d := users["jane"].Devices
	if len(d) != 1 || d[0].FirstSeen != 1000 || d[0].LastSeen != 3000 {
		t.Fatalf("devices = %+v", d)
	}
}

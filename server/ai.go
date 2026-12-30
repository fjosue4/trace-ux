package main

import (
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"trace-ux/server/store"
)

// Pin the published client identities and their exact callbacks. Never
// fetch a user-supplied metadata URL or use it as a redirect target.
type aiClient struct {
	Name     string `json:"name"`
	Redirect string `json:"redirect"`
}

var aiClients = map[string]aiClient{
	"https://claude.ai/oauth/mcp-oauth-client-metadata": {"Claude", "https://claude.ai/api/mcp/auth_callback"},
	"https://chatgpt.com/oauth/client.json":             {"ChatGPT", "https://chatgpt.com/connector_platform_oauth_redirect"},
}

func (c *Config) configureAI() error {
	c.AIOrigin = strings.TrimSuffix(os.Getenv("TRACE_UX_AI_ORIGIN"), "/")
	if c.AIOrigin == "" {
		return nil
	}
	if !validAIOrigin(c.AIOrigin) || !c.SecureCookies {
		return errors.New("TRACE_UX_AI_ORIGIN requires a bare HTTPS origin and secure cookies")
	}
	return nil
}

func validAIOrigin(origin string) bool {
	u, err := url.Parse(origin)
	return err == nil && u.Scheme == "https" && u.Hostname() != "" && u.Port() != "443" &&
		u.Host == strings.ToLower(u.Host) && origin == "https://"+u.Host
}

type aiAPI struct {
	*Server
	origin       string
	remote, user *requestLimiter
	sessionSlot  chan struct{}
	sessionQueue chan struct{}
	paused       chan struct{}
}

type object = map[string]any

// EnsureAdmin creates the first user in an empty users table. The last admin
// cannot be deleted, so a replacement named admin cannot inherit user ID 1.
// Check both identity and current role. A pending OAuth code is not a token,
// but a refreshable grant is still live between access token renewals.
const aiCanDisable = `(
 EXISTS (SELECT 1 FROM users WHERE id=? AND id=1 AND username COLLATE BINARY='admin' AND role='admin')
 OR NOT EXISTS (
   SELECT 1 FROM ai_grants WHERE issuer=? AND expires>unixepoch() AND code_hash IS NULL
   AND ((access_hash IS NOT NULL AND access_until>unixepoch()) OR refresh_hash IS NOT NULL)
 ))`

// A grant or token request may have started before a pause or domain change.
// Check again inside the write statement. No settings row means legacy config.
const aiOriginStillEnabled = `NOT EXISTS (SELECT 1 FROM ai_settings WHERE id=1 AND origin<>?)`

func (s *Server) aiRoutes(mux *http.ServeMux) {
	// Each request gets an immutable origin. Keep rate limits across toggles.
	var current atomic.Pointer[aiAPI]
	var update sync.Mutex
	a := &aiAPI{
		Server:       s,
		sessionSlot:  make(chan struct{}, 1),
		sessionQueue: make(chan struct{}, 4),
		paused:       make(chan struct{}),
		remote:       newRequestLimiter(240, time.Minute),
		user:         newRequestLimiter(60, time.Minute),
	}
	if s.cfg != nil && s.cfg.SecureCookies {
		err := s.store.DB.QueryRow("SELECT origin FROM ai_settings WHERE id=1").Scan(&a.origin)
		if errors.Is(err, sql.ErrNoRows) {
			a.origin = s.cfg.AIOrigin
		} else if err != nil {
			log.Printf("AI connections disabled: cannot read settings: %v", err)
			a.origin = ""
		}
		if !validAIOrigin(a.origin) {
			a.origin = ""
		}
	}
	current.Store(a)
	var capacity func() bool
	if s.cfg != nil && s.cfg.DataDir != "" {
		dir, budget := s.cfg.DataDir, s.cfg.MaxDiskBytes
		free := freeDiskBytes(filepath.Join(dir, "trace_ux.db"))
		capacity = func() bool {
			if bytes, ok := free(); ok && bytes < sessionExportDiskReserve {
				return false
			}
			if budget == 0 {
				return true
			}
			size, err := store.StoreSize(dir)
			return err == nil && size < budget-budget/20
		}
	}
	s.store.ConfigureAIReplay(a.origin, capacity)

	mux.HandleFunc("GET /api/ai", s.auth(func(w http.ResponseWriter, r *http.Request) {
		current.Load().aiList(w, r)
	}))
	dashboard := func(next http.HandlerFunc) http.HandlerFunc {
		return s.auth(func(w http.ResponseWriter, r *http.Request) {
			origin := r.Header.Get("Origin")
			if !validAIOrigin(origin) || origin != "https://"+r.Host || r.Header.Get("X-TraceUX-AI") != "1" {
				writeErr(w, 403, "invalid origin")
				return
			}
			next(w, r)
		})
	}
	mux.HandleFunc("PUT /api/ai/settings", dashboard(func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Enabled *bool `json:"enabled"`
		}
		if aiDecode(http.MaxBytesReader(w, r.Body, 1024), &in) != nil || in.Enabled == nil {
			writeErr(w, 400, "expected an enabled flag")
			return
		}
		origin := ""
		if *in.Enabled {
			if s.cfg == nil || !s.cfg.SecureCookies {
				writeErr(w, 403, "Secure login cookies are required for AI connections.")
				return
			}
			origin = r.Header.Get("Origin")
		}
		update.Lock()
		defer update.Unlock()
		next := *current.Load()
		if origin != "" && next.origin != "" && origin != next.origin {
			writeErr(w, 409, "Turn off AI connections before changing the dashboard domain.")
			return
		}
		// Authorize and write atomically, even if the Settings tab is stale.
		res, err := s.store.DB.ExecContext(r.Context(), `INSERT INTO ai_settings(id,origin)
            SELECT 1,? WHERE ?<>'' OR `+aiCanDisable+`
            ON CONFLICT(id) DO UPDATE SET origin=excluded.origin`, origin, origin, currentUser(r).ID, next.origin)
		if err != nil {
			aiFailure(w)
			return
		}
		if n, err := res.RowsAffected(); err != nil {
			aiFailure(w)
			return
		} else if n != 1 {
			writeErr(w, 403, "Only the original admin account can turn off AI connections while a token is active.")
			return
		}
		if next.origin != origin {
			close(next.paused)
			next.paused = make(chan struct{})
			next.origin = origin
			current.Store(&next)
			s.store.ConfigureAIReplay(origin, capacity)
		}
		writeJSON(w, 200, object{"enabled": origin != ""})
	}))
	// Users can revoke dormant connections even when the server is paused.
	mux.HandleFunc("DELETE /api/ai/{id}", dashboard(a.revoke))

	active := func(next func(*aiAPI, http.ResponseWriter, *http.Request)) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Cache-Control", "no-store")
			api := current.Load()
			if api.origin == "" {
				http.NotFound(w, r)
				return
			}
			if origin := r.Header.Get("Origin"); origin != "" && origin != api.origin {
				writeErr(w, 403, "invalid origin")
				return
			}
			next(api, w, r)
		}
	}
	mux.HandleFunc("POST /api/ai", dashboard(active((*aiAPI).create)))
	remote := func(next func(*aiAPI, http.ResponseWriter, *http.Request)) http.HandlerFunc {
		return active(func(api *aiAPI, w http.ResponseWriter, r *http.Request) {
			if !api.remote.allow(s.clientIP(r)) {
				writeRateLimited(w, "too many requests")
				return
			}
			r.Body = http.MaxBytesReader(w, r.Body, 16384)
			next(api, w, r)
		})
	}
	mux.HandleFunc("POST /mcp", remote((*aiAPI).mcp))
	mux.HandleFunc("/mcp", active(func(_ *aiAPI, w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Allow", "POST")
		w.WriteHeader(405)
	}))
	mux.HandleFunc("POST /oauth/token", remote((*aiAPI).exchange))
	mux.HandleFunc("GET /.well-known/oauth-authorization-server", active((*aiAPI).metadata))
	mux.HandleFunc("GET /.well-known/oauth-protected-resource/mcp", active((*aiAPI).resource))
	mux.HandleFunc("GET /.well-known/oauth-protected-resource", active((*aiAPI).resource))
}

func aiHash(s string) string {
	sum := sha256.Sum256([]byte(s))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

func aiDecode(r io.Reader, out any) error {
	d := json.NewDecoder(r)
	d.DisallowUnknownFields()
	if err := d.Decode(out); err != nil {
		return err
	}
	if d.Decode(new(any)) != io.EOF {
		return errors.New("unexpected input")
	}
	return nil
}

// Older dashboards and stored grants may include the retired log_details
// flag. Ignore it without ever converting it into Logs access.
func aiCurrentScopes(scopes []string) []string {
	return slices.DeleteFunc(scopes, func(scope string) bool { return scope == "log_details" })
}

func (s *aiAPI) aiList(w http.ResponseWriter, r *http.Request) {
	uid := currentUser(r).ID
	rows, err := s.store.DB.QueryContext(r.Context(), `SELECT id,name,scopes,created,expires,client,
 (SELECT json_group_array(site_id) FROM ai_sites WHERE grant_id=g.id),
 (SELECT json_group_array(json_object('tool',tool,'site',site_id,'at',called))
 FROM (SELECT * FROM ai_calls WHERE grant_id=g.id ORDER BY id DESC LIMIT 10))
 FROM ai_grants g WHERE user_id=? AND expires>unixepoch() AND (code_hash IS NULL OR created>unixepoch()-120)
 ORDER BY created DESC`, uid)
	if err != nil {
		aiFailure(w)
		return
	}
	defer rows.Close()
	list := []object{}
	for rows.Next() {
		var id, name, scopes, client, sites, calls string
		var created, expires int64
		if rows.Scan(&id, &name, &scopes, &created, &expires, &client, &sites, &calls) != nil {
			aiFailure(w)
			return
		}
		list = append(list, object{"id": id, "name": name, "client": client, "scopes": aiCurrentScopes(strings.Fields(scopes)), "created": created, "expires": expires, "sites": json.RawMessage(sites), "calls": json.RawMessage(calls)})
	}
	if rows.Err() != nil {
		aiFailure(w)
		return
	}
	settings := object{"enabled": s.origin != "", "grants": list, "secure_cookies": s.cfg != nil && s.cfg.SecureCookies}
	if s.origin != "" {
		var canDisable bool
		if err := s.store.DB.QueryRowContext(r.Context(), "SELECT "+aiCanDisable, uid, s.origin).Scan(&canDisable); err != nil {
			aiFailure(w)
			return
		}
		settings["can_disable"] = canDisable
		settings["endpoint"] = s.origin + "/mcp"
		settings["clients"] = aiClients
	}
	writeJSON(w, 200, settings)
}

func aiFailure(w http.ResponseWriter) { writeErr(w, 500, "connection operation failed") }

func (a *aiAPI) revoke(w http.ResponseWriter, r *http.Request) {
	_, err := a.store.DB.ExecContext(r.Context(), "DELETE FROM ai_grants WHERE id=? AND user_id=?", r.PathValue("id"), currentUser(r).ID)
	if err != nil {
		aiFailure(w)
		return
	}
	writeJSON(w, 200, object{"ok": true})
}

func (a *aiAPI) create(w http.ResponseWriter, r *http.Request) {
	var in struct {
		UserID                        int64 `json:"user_id"`
		Name, Password, Authorization string
		Days                          int
		Sites                         []int64
		Scopes                        []string
	}
	if aiDecode(http.MaxBytesReader(w, r.Body, 16384), &in) != nil {
		writeErr(w, 400, "invalid request")
		return
	}
	uid := currentUser(r).ID
	if in.UserID != uid {
		writeErr(w, 403, "account changed")
		return
	}
	a.initSecurity()
	if !a.loginUserLimiter.allow("ai:" + strconv.FormatInt(uid, 10)) {
		writeRateLimited(w, "too many attempts")
		return
	}
	u, err := a.store.GetUserByID(uid)
	if err != nil || u == nil || !store.VerifyPassword(in.Password, u.PasswordHash) {
		writeErr(w, 403, "check your current password")
		return
	}
	var auth url.Values
	var codeHash, accessHash any
	var raw string
	if in.Authorization != "" {
		auth, err = a.authorization(in.Authorization)
		if err != nil {
			writeErr(w, 400, "invalid OAuth request")
			return
		}
		in.Name = aiClients[auth.Get("client_id")].Name
		raw = rand.Text() + rand.Text()
		codeHash = aiHash(raw)
	} else {
		raw = "tux_ro_" + rand.Text() + rand.Text()
		accessHash = aiHash(raw)
	}
	in.Name = strings.TrimSpace(in.Name)
	in.Scopes = aiCurrentScopes(in.Scopes)
	if len(in.Scopes) > 6 || len(in.Name) < 1 || len(in.Name) > 64 || len(in.Sites) < 1 || len(in.Sites) > 100 || len(in.Scopes) < 1 || in.Days < 1 || in.Days > 90 {
		writeErr(w, 400, "choose a name, 1–100 sites, permissions and 1–90 days")
		return
	}
	for i, scope := range in.Scopes {
		if slices.Contains(in.Scopes[:i], scope) || !slices.Contains([]string{"sessions", "logs", "performance", "tickets", "feedback", "analytics"}, scope) {
			writeErr(w, 400, "invalid permission")
			return
		}
	}
	ctx := r.Context()
	tx, err := a.store.DB.BeginTx(ctx, nil)
	if err != nil {
		aiFailure(w)
		return
	}
	defer tx.Rollback()
	_, err = tx.ExecContext(ctx, "DELETE FROM ai_grants WHERE expires<=unixepoch() OR (code_hash IS NOT NULL AND created<=unixepoch()-120)")
	if err != nil {
		aiFailure(w)
		return
	}
	id := rand.Text()
	now := time.Now().Unix()
	expires := now + int64(in.Days)*86400
	// Recheck identity under the write lock to serialize with password/role changes.
	res, err := tx.ExecContext(ctx, `INSERT INTO ai_grants(id,user_id,name,scopes,issuer,client,redirect,challenge,code_hash,access_hash,created,expires,access_until)
 SELECT ?,id,?,?,?,?,?,?,?,?,?,?,? FROM users WHERE id=? AND password_hash=? AND role=?
 AND (SELECT count(*) FROM ai_grants WHERE user_id=?)<30 AND `+aiOriginStillEnabled, id, in.Name, strings.Join(in.Scopes, " "), a.origin, auth.Get("client_id"), auth.Get("redirect_uri"), auth.Get("code_challenge"), codeHash, accessHash, now, expires, expires, uid, u.PasswordHash, currentUser(r).Role, uid, a.origin)
	if err != nil {
		aiFailure(w)
		return
	}
	if n, _ := res.RowsAffected(); n != 1 {
		writeErr(w, 409, "account or AI settings changed, or 30 connections reached")
		return
	}
	for _, site := range in.Sites {
		if _, err = tx.ExecContext(ctx, "INSERT INTO ai_sites(grant_id,site_id) VALUES (?,?)", id, site); err != nil {
			writeErr(w, 400, "invalid or duplicate site")
			return
		}
	}
	if tx.Commit() != nil {
		aiFailure(w)
		return
	}
	if auth != nil {
		q := url.Values{"code": {raw}, "state": {auth.Get("state")}, "iss": {a.origin}}
		writeJSON(w, 200, object{"redirect": auth.Get("redirect_uri") + "?" + q.Encode()})
		return
	}
	writeJSON(w, 201, object{"token": raw})
}

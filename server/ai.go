package main

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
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
	u, err := url.Parse(c.AIOrigin)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.Port() == "443" || u.Host != strings.ToLower(u.Host) || c.AIOrigin != "https://"+u.Host || !c.SecureCookies {
		return errors.New("TRACE_UX_AI_ORIGIN requires a bare HTTPS origin and secure cookies")
	}
	return nil
}

type aiAPI struct {
	*Server
	origin       string
	remote, user *requestLimiter
}

type object = map[string]any

func (s *Server) aiRoutes(mux *http.ServeMux) {
	enabled := s.cfg != nil && s.cfg.AIOrigin != ""
	mux.HandleFunc("GET /api/ai", s.auth(func(w http.ResponseWriter, r *http.Request) {
		if !enabled {
			writeJSON(w, 200, object{"enabled": false})
			return
		}
		s.aiList(w, r)
	}))
	if !enabled {
		mux.HandleFunc("/mcp", http.NotFound)
		return
	}
	a := &aiAPI{s, s.cfg.AIOrigin, newRequestLimiter(240, time.Minute), newRequestLimiter(60, time.Minute)}
	dashboard := func(next http.HandlerFunc) http.HandlerFunc {
		return s.auth(func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Origin") != a.origin || r.Header.Get("X-TraceUX-AI") != "1" {
				writeErr(w, 403, "invalid origin")
				return
			}
			next(w, r)
		})
	}
	mux.HandleFunc("POST /api/ai", dashboard(a.create))
	mux.HandleFunc("DELETE /api/ai/{id}", dashboard(a.revoke))
	remote := func(next http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Cache-Control", "no-store")
			if origin := r.Header.Get("Origin"); origin != "" && origin != a.origin {
				writeErr(w, 403, "invalid origin")
				return
			}
			if !a.remote.allow(s.clientIP(r)) {
				writeRateLimited(w, "too many requests")
				return
			}
			r.Body = http.MaxBytesReader(w, r.Body, 16384)
			next(w, r)
		}
	}
	mux.HandleFunc("POST /mcp", remote(a.mcp))
	mux.HandleFunc("/mcp", func(w http.ResponseWriter, r *http.Request) { w.Header().Set("Allow", "POST"); w.WriteHeader(405) })

	mux.HandleFunc("POST /oauth/token", remote(a.exchange))
	mux.HandleFunc("GET /.well-known/oauth-authorization-server", a.metadata)
	mux.HandleFunc("GET /.well-known/oauth-protected-resource/mcp", a.resource)
	mux.HandleFunc("GET /.well-known/oauth-protected-resource", a.resource)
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

func (s *Server) aiList(w http.ResponseWriter, r *http.Request) {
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
		list = append(list, object{"id": id, "name": name, "client": client, "scopes": strings.Fields(scopes), "created": created, "expires": expires, "sites": json.RawMessage(sites), "calls": json.RawMessage(calls)})
	}
	if rows.Err() != nil {
		aiFailure(w)
		return
	}
	writeJSON(w, 200, object{"enabled": true, "endpoint": s.cfg.AIOrigin + "/mcp", "clients": aiClients, "grants": list})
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
 AND (SELECT count(*) FROM ai_grants WHERE user_id=?)<30`, id, in.Name, strings.Join(in.Scopes, " "), a.origin, auth.Get("client_id"), auth.Get("redirect_uri"), auth.Get("code_challenge"), codeHash, accessHash, now, expires, expires, uid, u.PasswordHash, currentUser(r).Role, uid)
	if err != nil {
		aiFailure(w)
		return
	}
	if n, _ := res.RowsAffected(); n != 1 {
		writeErr(w, 409, "account changed or 30 connections reached")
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

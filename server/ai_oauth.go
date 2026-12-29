package main

import (
	"crypto/rand"
	"database/sql"
	"errors"
	"net/http"
	"net/url"
	"regexp"
)

// Public clients use S256 PKCE and a fixed HTTPS callback per provider.
func (a *aiAPI) metadata(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, 200, object{
		"issuer": a.origin, "authorization_endpoint": a.origin + "/oauth/authorize", "token_endpoint": a.origin + "/oauth/token",
		"authorization_response_iss_parameter_supported": true,
		"scopes_supported":         []string{"traceux.read", "offline_access"},
		"response_types_supported": []string{"code"}, "grant_types_supported": []string{"authorization_code", "refresh_token"},
		"token_endpoint_auth_methods_supported": []string{"none"},
		"client_id_metadata_document_supported": true,
		"code_challenge_methods_supported":      []string{"S256"},
	})
}

func (a *aiAPI) resource(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, 200, object{"resource": a.origin + "/mcp", "authorization_servers": []string{a.origin},
		"scopes_supported": []string{"traceux.read"}, "bearer_methods_supported": []string{"header"}})
}

func singleParams(v url.Values) bool {
	for _, values := range v {
		if len(values) != 1 {
			return false
		}
	}
	return true
}

func aiOAuthScope(scope string) bool {
	return scope == "" || scope == "traceux.read" || scope == "traceux.read offline_access" || scope == "offline_access traceux.read"
}

var aiVerifier = regexp.MustCompile(`^[A-Za-z0-9._~-]{43,128}$`)
var aiChallenge = regexp.MustCompile(`^[A-Za-z0-9_-]{43}$`)

func (a *aiAPI) authorization(raw string) (url.Values, error) {
	v, err := url.ParseQuery(raw)
	c, ok := aiClients[v.Get("client_id")]
	scope := v.Get("scope")
	if err != nil || !singleParams(v) || !ok || v.Get("redirect_uri") != c.Redirect ||
		v.Get("response_type") != "code" || v.Get("state") == "" ||
		v.Get("code_challenge_method") != "S256" || !aiChallenge.MatchString(v.Get("code_challenge")) ||
		(v.Has("resource") && v.Get("resource") != a.origin+"/mcp") ||
		!aiOAuthScope(scope) {
		return nil, errors.New("invalid authorization")
	}
	return v, nil
}

func (a *aiAPI) exchange(w http.ResponseWriter, r *http.Request) {
	fail := func(status int, code string) { writeJSON(w, status, object{"error": code}) }
	if r.URL.RawQuery != "" || r.ParseForm() != nil || !singleParams(r.PostForm) {
		fail(400, "invalid_request")
		return
	}
	f := r.PostForm
	name := f.Get("client_id")
	c, ok := aiClients[name]
	if !ok || f.Has("client_secret") || r.Header.Get("Authorization") != "" {
		fail(401, "invalid_client")
		return
	}
	if !aiOAuthScope(f.Get("scope")) {
		fail(400, "invalid_scope")
		return
	}
	if f.Has("resource") && f.Get("resource") != a.origin+"/mcp" {
		fail(400, "invalid_target")
		return
	}
	access := "tux_ro_" + rand.Text() + rand.Text()
	refresh := "tux_rf_" + rand.Text() + rand.Text()
	// One atomic compare-and-swap consumes the code or rotates the refresh
	// token. Neither operation can extend the original user-approved lifetime.
	query := `UPDATE ai_grants SET access_hash=?,refresh_hash=?,access_until=min(expires,unixepoch()+3600),code_hash=NULL
 WHERE issuer=? AND client=? AND redirect=? AND expires>unixepoch() AND ` + aiOriginStillEnabled + " "
	args := []any{aiHash(access), aiHash(refresh), a.origin, name, c.Redirect, a.origin}
	switch f.Get("grant_type") {
	case "authorization_code":
		if f.Get("redirect_uri") != c.Redirect || !aiVerifier.MatchString(f.Get("code_verifier")) {
			fail(400, "invalid_grant")
			return
		}
		query += "AND created>unixepoch()-120 AND code_hash=? AND challenge=?"
		args = append(args, aiHash(f.Get("code")), aiHash(f.Get("code_verifier")))
	case "refresh_token":
		// Bound replay-detection records even if a client refreshes in a loop.
		query += "AND refresh_hash=? AND (SELECT count(*) FROM ai_spent_refresh WHERE grant_id=ai_grants.id)<10000"
		args = append(args, aiHash(f.Get("refresh_token")))
	default:
		fail(400, "unsupported_grant_type")
		return
	}
	ctx := r.Context()
	tx, err := a.store.DB.BeginTx(ctx, nil)
	if err != nil {
		fail(500, "server_error")
		return
	}
	defer tx.Rollback()
	var ttl int64
	var grant string
	err = tx.QueryRowContext(ctx, query+" RETURNING access_until-unixepoch(),id", args...).Scan(&ttl, &grant)
	if err != nil {
		if !errors.Is(err, sql.ErrNoRows) {
			fail(500, "server_error")
			return
		}
		// A rotated credential presented again may indicate theft. Revoke
		// the remaining token family, including the current access token.
		if f.Get("grant_type") == "refresh_token" {
			if _, err = tx.ExecContext(ctx, `DELETE FROM ai_grants WHERE client=? AND issuer=? AND id=(SELECT grant_id FROM ai_spent_refresh WHERE hash=?)`, name, a.origin, aiHash(f.Get("refresh_token"))); err != nil || tx.Commit() != nil {
				fail(500, "server_error")
				return
			}
		}

		fail(400, "invalid_grant")
		return
	}
	if f.Get("grant_type") == "refresh_token" {
		if _, err = tx.ExecContext(ctx, `INSERT INTO ai_spent_refresh(hash,grant_id) VALUES (?,?)`, aiHash(f.Get("refresh_token")), grant); err != nil {
			fail(500, "server_error")
			return
		}
	}
	if tx.Commit() != nil {
		fail(500, "server_error")
		return
	}
	writeJSON(w, 200, object{"access_token": access, "token_type": "Bearer", "refresh_token": refresh, "expires_in": ttl, "scope": "traceux.read"})
}

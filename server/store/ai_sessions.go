package store

import (
	"context"
	"database/sql"
	"strconv"
	"strings"
)

// Only search projections we can return. Drop query strings and fragments
// before matching so URL parameters cannot be probed via search hits.
func aiPage(column string) string {
	return "substr(" + column + ",1,min(512,instr(" + column + "||'?', '?')-1,instr(" + column + "||'#','#')-1))"
}

const aiActionSQL = "substr(trim(e.name||' '||e.track_id),1,160)"
const aiLogSession = "l.session_id=s.id AND l.site_id=s.site_id"

// Return an example for each matched term, even if it was hours before
// the last actions. All terms must occur somewhere in the same session.
func aiEvidence(logs bool) string {
	sources := "SELECT " + aiPage("s.initial_url") + " AS evidence UNION ALL SELECT " + aiPage("s.exit_url") +
		" UNION ALL SELECT " + aiPage("p.url") + " || ' ' || substr(p.title,1,128) FROM pages p WHERE p.session_id=s.id" +
		" UNION ALL SELECT " + aiActionSQL + " FROM custom_events e WHERE e.session_id=s.id"
	if logs {
		sources += " UNION ALL SELECT l.severity || ' ' || substr(l.message,1,256) FROM logs l WHERE " + aiLogSession
	}
	return "(SELECT evidence FROM (" + sources + ") WHERE instr(lower(evidence),?)>0 LIMIT 1)"
}

func aiSessionQuery(ctx context.Context, tx *sql.Tx, in AIRead, logs bool) (string, []any) {
	selectSQL := `SELECT s.id AS session_id,s.started_at,s.last_seen,` + sessionDurationExprQualified + ` AS duration_ms,
 s.browser,s.os,s.device,s.country,s.page_count,` + aiPage("s.initial_url") + ` AS page,` + aiPage("s.exit_url") + ` AS exit_page,
 (SELECT group_concat(action,' → ' ORDER BY ts) FROM
   (SELECT ` + aiActionSQL + ` AS action,e.ts FROM custom_events e WHERE e.session_id=s.id ORDER BY e.ts DESC LIMIT 3)
   ) AS recent_actions`
	if logs {
		selectSQL += `,(SELECT count(*) FROM logs l WHERE ` + aiLogSession + ` AND l.severity='error') AS error_count,
 (SELECT substr(l.message,1,256) FROM logs l WHERE ` + aiLogSession + ` AND l.severity='error' ORDER BY timestamp_ms DESC LIMIT 1) AS latest_error`
	}
	where := " FROM sessions s WHERE s.site_id=?"
	if in.Session != "" {
		return selectSQL + where + " AND s.id=?", []any{in.Site, in.Session}
	}
	where += " AND " + sessionListableQualified + " AND s.started_at>=? AND s.started_at<?"
	args := []any{in.Site, in.From, in.To}
	if in.User != "" {
		where += " AND s.user_id=?"
		args = append(args, in.User)
	}
	where, args = aiSessionDimensions(where, args, in)
	// Keep projected matches short and use only returned fields for matching.
	// SELECT parameters precede the site/time predicates in the final SQL.
	var prefix []any
	for _, f := range []struct{ expr, value string }{
		{aiPage("s.initial_url"), in.EntryURL},
		{aiPage("s.exit_url"), in.ExitURL},
	} {
		if f.value != "" {
			where += " AND instr(lower(" + f.expr + "),lower(?))>0"
			args = append(args, f.value)
		}
	}
	if in.URL != "" {
		selectSQL += ",(SELECT url FROM (SELECT " + aiPage("s.initial_url") + " AS url UNION ALL SELECT " + aiPage("s.exit_url") + " UNION ALL SELECT " + aiPage("p.url") + " FROM pages p WHERE p.session_id=s.id) WHERE instr(lower(url),lower(?))>0 LIMIT 1) AS matched_url"
		where += " AND matched_url IS NOT NULL"
		prefix = append(prefix, in.URL)
	}
	if in.Action != "" {
		selectSQL += ", (SELECT " + aiActionSQL + " FROM custom_events e WHERE e.session_id=s.id AND instr(lower(" + aiActionSQL + "),lower(?))>0 LIMIT 1) AS matched_action"
		where += " AND matched_action IS NOT NULL"
		prefix = append(prefix, in.Action)
	}
	if logs && (in.ErrorsOnly || in.Severity != "" || in.LogSearch != "") {
		selectSQL += ", (SELECT l.severity||' '||substr(l.message,1,256) FROM logs l WHERE " + aiLogSession
		if in.ErrorsOnly {
			selectSQL += " AND l.severity='error'"
		} else if in.Severity != "" {
			selectSQL += " AND l.severity=?"
			prefix = append(prefix, in.Severity)
		}
		if in.LogSearch != "" {
			selectSQL += " AND instr(lower(substr(l.message,1,256)),lower(?))>0"
			prefix = append(prefix, in.LogSearch)
		}
		selectSQL += " ORDER BY l.timestamp_ms DESC,l.id DESC LIMIT 1) AS matched_log"
		where += " AND matched_log IS NOT NULL"
	}
	terms := strings.Fields(strings.ToLower(in.Search))
	if len(terms) > 0 {
		// The dashboard index includes private fields and ungranted log data.
		// It may narrow candidates, but never determines a match on its own.
		if canUseSessionSearchTerms(terms) {
			state, err := scanSearchIndexState(tx.QueryRowContext(ctx, searchIndexStateSelect))
			if err == nil && state.state == "ready" && !state.overflowed {
				where += ` AND EXISTS(SELECT 1 FROM session_search WHERE session_search MATCH ?
 AND rowid BETWEEN (s.rowid << 24) AND ((s.rowid << 24) | 0xFFFFFF))`
				args = append(args, quoteFTSTerm(terms[0]))
			}
		}
		evidence := aiEvidence(logs)
		for i, term := range terms {
			alias := "match_" + strconv.Itoa(i+1)
			selectSQL += ", " + evidence + " AS " + alias
			where += " AND " + alias + " IS NOT NULL"
			prefix = append(prefix, term)
		}
	}
	return selectSQL + where + " ORDER BY s.started_at DESC,s.id DESC", append(prefix, args...)
}

// Shared by per-session and aggregated reads. No identity or log predicates
// are available to analytics-only grants.
func aiSessionDimensions(where string, args []any, in AIRead) (string, []any) {
	for _, f := range []struct{ column, value string }{{"browser", in.Browser}, {"os", in.OS}, {"country", in.Country}, {"device", in.Device}} {
		if f.value != "" {
			where += " AND s." + f.column + "=? COLLATE NOCASE"
			args = append(args, f.value)
		}
	}
	if in.MinDuration > 0 {
		where += " AND " + sessionDurationExprQualified + ">=?"
		args = append(args, in.MinDuration)
	}
	if in.MaxDuration > 0 {
		where += " AND " + sessionDurationExprQualified + "<=?"
		args = append(args, in.MaxDuration)
	}
	if in.MinPages > 0 {
		where += " AND s.page_count>=?"
		args = append(args, in.MinPages)
	}
	if in.MaxPages > 0 {
		where += " AND s.page_count<=?"
		args = append(args, in.MaxPages)
	}
	return where, args
}

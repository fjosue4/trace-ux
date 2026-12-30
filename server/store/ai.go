package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"
)

// AIRead uses only fixed projections. Avoid the dashboard's full DTOs, which
// can include site keys, contact details, replay payloads and log extras.
type AIRead struct {
	Replay      *AIReplayCoverage `json:"-"`
	Identity    string            `json:"identity"`
	ClientID    string            `json:"client_id"`
	RemoteID    string            `json:"remote_id"`
	Referrer    string            `json:"referrer"`
	UTMSource   string            `json:"utm_source"`
	UTMMedium   string            `json:"utm_medium"`
	UTMCampaign string            `json:"utm_campaign"`
	Active      *bool             `json:"active"`
	Click       string            `json:"click"`
	Popup       string            `json:"popup"`
	Element     string            `json:"element"`
	Site        int64             `json:"site_id"`
	Session     string            `json:"session_id"`
	User        string            `json:"user_id"`
	Search      string            `json:"search"`
	Browser     string            `json:"browser"`
	OS          string            `json:"os"`
	Device      string            `json:"device"`
	Country     string            `json:"country"`
	MinDuration int64             `json:"min_duration_ms"`
	MaxDuration int64             `json:"max_duration_ms"`
	MinPages    int64             `json:"min_pages"`
	MaxPages    int64             `json:"max_pages"`
	URL         string            `json:"url"`
	EntryURL    string            `json:"entry_url"`
	ExitURL     string            `json:"exit_url"`
	Action      string            `json:"action"`
	LogSearch   string            `json:"log_search"`
	Kind        string            `json:"kind"`
	Source      string            `json:"source"`
	Service     string            `json:"service"`
	LogID       int64             `json:"log_id"`
	ServiceID   int64             `json:"service_id"`
	Environment string            `json:"environment"`
	Version     string            `json:"version"`
	MinCount    int64             `json:"min_count"`
	MinErrors   int64             `json:"min_errors"`
	MinLatency  int64             `json:"min_latency_ms"`
	Status      string            `json:"status"`
	Author      string            `json:"author"`
	Survey      string            `json:"survey_id"`
	Campaign    int64             `json:"campaign_id"`
	Rating      *int64            `json:"rating"`
	ErrorsOnly  bool              `json:"errors_only"`
	Severity    string            `json:"severity"`
	Report      int64             `json:"report_id"`
	Ticket      int64             `json:"ticket_id"`
	From        int64             `json:"from"`
	To          int64             `json:"to"`
	Limit       int               `json:"limit"`
	Offset      int               `json:"offset"`
}

func (s *Store) AIQuery(ctx context.Context, grant, hash, tool string, in AIRead) ([]map[string]any, error) {
	tx, err := s.readDB.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	// Resolve membership and data in one snapshot. A deleted site/user ID
	// reused by SQLite can never restore a cascaded grant or membership.
	var owner int64
	var scopes string
	err = tx.QueryRowContext(ctx, `SELECT user_id,scopes FROM ai_grants WHERE id=? AND access_hash=? AND access_until>unixepoch() AND expires>unixepoch()
 AND (?='list_sites' OR EXISTS(SELECT 1 FROM ai_sites WHERE grant_id=? AND site_id=?))`, grant, hash, tool, grant, in.Site).Scan(&owner, &scopes)
	if err != nil {
		return nil, err
	}

	var q string
	args := []any{in.Site}
	allowed := strings.Fields(scopes)
	sessions, logs := slices.Contains(allowed, "sessions"), slices.Contains(allowed, "logs")
	// All expressions below are server constants. Only bound values come from MCP.
	equal := func(column, value string) {
		if value != "" {
			q += " AND " + column + "=?"
			args = append(args, value)
		}
	}
	search := func(column string) {
		if in.Search != "" {
			q += " AND instr(lower(" + column + "),lower(?))>0"
			args = append(args, in.Search)
		}
	}
	window := func(column string, scale int64) {
		if in.To != 0 {
			q += " AND " + column + ">=? AND " + column + "<?"
			args = append(args, in.From*scale, in.To*scale)
		}
	}
	if in.Session != "" && !sessions && (tool == "search_tickets" || tool == "get_feedback") {
		return nil, errors.New("session access required")
	}
	// Ticket and feedback session references can outlive their recordings.
	// Only expose links for same-site sessions with an active sessions grant.
	sessionColumn := func(alias string) string {
		if !sessions {
			return ""
		}
		return ",(SELECT s.id FROM sessions s WHERE s.id=" + alias + ".session_id AND s.site_id=" + alias + ".site_id) AS session_id"
	}
	filterSession := func(alias string) {
		if in.Session != "" {
			equal(alias+".session_id", in.Session)
			q += " AND EXISTS(SELECT 1 FROM sessions s WHERE s.id=" + alias + ".session_id AND s.site_id=" + alias + ".site_id)"
		}
	}
	if sessions && (tool == "search_sessions" || tool == "get_session" || tool == "get_session_clicks" || tool == "get_session_popups" || tool == "get_session_timeline") {
		if err := s.aiReplayCoverage(ctx, tx, in); err != nil {
			return nil, err
		}
	}
	switch tool {
	case "list_sites":
		q = `SELECT s.id AS site_id,s.name FROM ai_sites a JOIN sites s ON s.id=a.site_id WHERE a.grant_id=?`
		args = []any{grant}
		search("s.name")
		q += " ORDER BY s.id"
	case "search_sessions", "get_session":
		if !sessions || (!logs && (in.ErrorsOnly || in.LogSearch != "" || in.Severity != "")) {
			return nil, errors.New("missing session or log permission")
		}
		q, args = aiSessionQuery(ctx, tx, in, logs, slices.Contains(allowed, "tickets"), slices.Contains(allowed, "feedback"))
	case "get_session_timeline", "get_session_clicks", "get_session_popups":
		if !sessions || in.Session == "" {
			return nil, errors.New("session access required")
		}
		if (in.Kind == "log" && !logs) || (in.Kind == "ticket" && !slices.Contains(allowed, "tickets")) || (in.Kind == "feedback" && !slices.Contains(allowed, "feedback")) {
			return nil, errors.New("missing activity permission")
		}
		q, args = aiActivityQuery(tool, in, allowed)
	case "list_log_services":
		if !logs {
			return nil, errors.New("log access required")
		}
		q = `SELECT id AS service_id,name AS service FROM services WHERE site_id=?`
		search("name")
		q += " ORDER BY name COLLATE NOCASE,id"
	case "get_log":
		if !logs || in.LogID <= 0 {
			return nil, errors.New("log access required")
		}
		q, args = aiLogQuery(tool, AIRead{Site: in.Site, LogID: in.LogID})
		// This is a single row. The requested window applies to its diagnostics.
		in.Offset = 0
	case "search_logs", "get_session_logs", "get_frequent_errors":
		if !logs {
			return nil, errors.New("log access required")
		}
		q, args = aiLogQuery(tool, in)
	case "get_performance":
		q = `SELECT ` + aiPage("endpoint") + ` AS endpoint,service,environment,sum(request_count) AS requests,
 sum(error_count) AS errors,round(1.0*sum(duration_sum_ms)/nullif(sum(request_count),0),2) AS mean_ms,
 max(max_duration_ms) AS max_ms FROM performance_metrics WHERE site_id=?`
		window("bucket_start", 1)
		equal("service COLLATE NOCASE", in.Service)
		equal("environment COLLATE NOCASE", in.Environment)
		equal("version", in.Version)
		search(aiPage("endpoint"))
		q += " GROUP BY endpoint,service,environment HAVING requests>=? AND errors>=? AND max_ms>=? ORDER BY requests DESC,endpoint,service,environment"
		args = append(args, in.MinCount, in.MinErrors, in.MinLatency)
	case "search_tickets":
		q = `SELECT t.id AS ticket_id,substr(t.subject,1,256) AS subject,t.status,t.archived_at,t.updated_at,t.message_count` + sessionColumn("t") + ` FROM tickets t WHERE t.site_id=?`
		window("t.updated_at", 1)
		search("t.subject")
		if in.Status == "archived" {
			q += " AND t.archived_at>0"
		} else if in.Status != "" {
			q += " AND t.archived_at=0"
			equal("t.status", in.Status)
		}
		filterSession("t")
		q += " ORDER BY t.updated_at DESC,t.id DESC"
	case "get_ticket":
		q = `SELECT m.created_at,m.author,substr(m.body,1,1024) AS body` + sessionColumn("t") + ` FROM ticket_messages m JOIN tickets t ON t.id=m.ticket_id
 WHERE t.site_id=? AND t.id=?`
		args = append(args, in.Ticket)
		equal("m.author", in.Author)
		window("m.created_at", 1)
		search("substr(m.body,1,1024)")
		q += " ORDER BY m.created_at,m.id"
	case "get_feedback":
		q = `SELECT f.id,f.survey_id,f.campaign_id,f.rating,substr(f.comment,1,1024) AS comment,f.created_at` + sessionColumn("f") + ` FROM feedback f WHERE f.site_id=?`
		window("f.created_at", 1)
		search("substr(f.comment,1,1024)")
		equal("f.survey_id", in.Survey)
		filterSession("f")
		if in.Campaign > 0 {
			q += " AND f.campaign_id=?"
			args = append(args, in.Campaign)
		}
		if in.Rating != nil {
			q += " AND f.rating=?"
			args = append(args, *in.Rating)
		}
		q += " ORDER BY f.created_at DESC,f.id DESC"
	case "list_reports":
		q = `SELECT r.id,r.name,r.source,r.updated_at FROM analyze_reports r WHERE r.site_id=? AND ` + analyzeReadable
		args = append(args, owner)
		search("r.name")
		equal("r.source", in.Source)
		q += " ORDER BY r.updated_at DESC,r.id DESC"
	case "get_report_results":
		var raw string
		err = tx.QueryRowContext(ctx, `SELECT r.definition FROM analyze_reports r WHERE r.id=? AND r.site_id=? AND `+analyzeReadable, in.Report, in.Site, owner).Scan(&raw)
		if err != nil {
			return nil, err
		}
		var def AnalyzeDefinition
		if json.Unmarshal([]byte(raw), &def) != nil || def.SiteID == nil || *def.SiteID != in.Site {
			return nil, errors.New("invalid report site")
		}
		const dayMs = 86400000
		switch def.Source {
		case AnalyzeSourceEvent:
			q, args = analyzeEventsSQL(def, in.From*1000, in.To*1000, dayMs)
		case AnalyzeSourceLog:
			q, args = analyzeLogsSQL(def, in.From*1000, in.To*1000, dayMs)
		default:
			return nil, errors.New("invalid report source")
		}
		q = `WITH counts(day,n) AS (` + q + `) SELECT strftime('%Y-%m-%d',day*86400,'unixepoch') AS day_utc,n AS occurrences FROM counts WHERE n>=? ORDER BY day DESC`
		args = append(args, in.MinCount)
	case "get_analytics":
		q = `SELECT strftime('%Y-%m-%d',s.started_at,'unixepoch') AS day_utc,count(*) AS sessions,sum(s.page_count) AS pages
 FROM sessions s WHERE s.site_id=? AND s.started_at>=? AND s.started_at<? AND ` + sessionListableQualified
		args = append(args, in.From, in.To)
		q, args = aiSessionDimensions(q, args, in)
		q += " GROUP BY 1 ORDER BY 1 DESC"
	default:
		return nil, errors.New("unknown tool")
	}
	rows, err := tx.QueryContext(ctx, q+" LIMIT ? OFFSET ?", append(args, in.Limit, in.Offset)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	columns, err := rows.Columns()
	if err != nil {
		return nil, err
	}
	out := []map[string]any{}
	for rows.Next() {
		values := make([]any, len(columns))
		for i := range values {
			values[i] = new(any)
		}
		if err := rows.Scan(values...); err != nil {
			return nil, err
		}
		row := map[string]any{}
		for i, col := range columns {
			row[col] = *values[i].(*any)
		}
		out = append(out, row)
	}
	return out, rows.Err()
}

// Audit only tool names, site IDs and timestamps. Never persist prompts or
// query parameters. Retain a bounded history per connection.
func (s *Store) AuditAI(ctx context.Context, grant, hash, tool string, site int64) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, `INSERT INTO ai_calls(grant_id,tool,site_id,called)
 SELECT id,?,?,? FROM ai_grants WHERE id=? AND access_hash=? AND access_until>unixepoch() AND expires>unixepoch()`, tool, site, time.Now().Unix(), grant, hash)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return sql.ErrNoRows
	}
	_, err = tx.ExecContext(ctx, `DELETE FROM ai_calls WHERE grant_id=? AND id <= (SELECT id FROM ai_calls WHERE grant_id=? ORDER BY id DESC LIMIT 1 OFFSET 100)`, grant, grant)
	if err != nil {
		return err
	}
	return tx.Commit()
}

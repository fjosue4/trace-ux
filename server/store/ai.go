package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"
)

// AIRead uses only fixed projections. Avoid the dashboard's full DTOs, which
// can include site keys, contact details, replay payloads and log extras.
type AIRead struct {
	Site     int64  `json:"site_id"`
	Session  string `json:"session_id"`
	User     string `json:"user_id"`
	Search   string `json:"search"`
	Severity string `json:"severity"`
	Report   int64  `json:"report_id"`
	Ticket   int64  `json:"ticket_id"`
	From     int64  `json:"from"`
	To       int64  `json:"to"`
	Limit    int    `json:"limit"`
	Offset   int    `json:"offset"`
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
	err = tx.QueryRowContext(ctx, `SELECT user_id FROM ai_grants WHERE id=? AND access_hash=? AND access_until>unixepoch() AND expires>unixepoch()
 AND (?='list_sites' OR EXISTS(SELECT 1 FROM ai_sites WHERE grant_id=? AND site_id=?))`, grant, hash, tool, grant, in.Site).Scan(&owner)
	if err != nil {
		return nil, err
	}

	var q string
	args := []any{in.Site}
	switch tool {
	case "list_sites":
		q = `SELECT s.id AS site_id,s.name FROM ai_sites a JOIN sites s ON s.id=a.site_id WHERE a.grant_id=? ORDER BY s.id`
		args = []any{grant}
	case "search_sessions", "get_session":
		q = `SELECT s.id AS session_id,s.started_at,s.last_seen,` + sessionDurationExprQualified + ` AS duration_ms,
 s.browser,s.os,s.device,s.country,s.page_count,substr(s.initial_url,1,512) AS page FROM sessions s WHERE s.site_id=?`
		if tool == "get_session" {
			q += " AND s.id=?"
			args = append(args, in.Session)
		} else {
			q += " AND " + sessionListableQualified + " AND s.started_at>=? AND s.started_at<?"
			args = append(args, in.From, in.To)
			if in.User != "" {
				q += " AND s.user_id=?"
				args = append(args, in.User)
			}
			q += " ORDER BY s.started_at DESC,s.id DESC"
		}
	case "get_session_timeline":
		q = `SELECT p.entered_at*1000 AS timestamp_ms,'page' AS kind,substr(p.url,1,512) AS page,'' AS action
 FROM pages p JOIN sessions s ON s.id=p.session_id WHERE s.site_id=? AND s.id=?
 UNION ALL SELECT e.ts,'action','',substr(e.name,1,256) FROM custom_events e JOIN sessions s ON s.id=e.session_id
 WHERE s.site_id=? AND s.id=? ORDER BY timestamp_ms`
		args = append(args, in.Session, in.Site, in.Session)
	case "search_logs", "get_session_logs", "get_frequent_errors":
		q = `SELECT id,timestamp_ms,severity,session_id,substr(message,1,1024) AS message FROM logs WHERE site_id=?`
		if tool == "get_frequent_errors" {
			q = `SELECT substr(message,1,256) AS message_prefix,count(*) AS occurrences,max(timestamp_ms) AS latest_ms FROM logs WHERE site_id=? AND severity='error'`
		}
		if tool == "get_session_logs" {
			q += " AND session_id=?"
			args = append(args, in.Session)
		} else {
			q += " AND timestamp_ms>=? AND timestamp_ms<?"
			args = append(args, in.From*1000, in.To*1000)
		}
		if in.Severity != "" {
			q += " AND severity=?"
			args = append(args, in.Severity)
		}
		if in.Search != "" {
			q += " AND instr(lower(message),lower(?))>0"
			args = append(args, in.Search)
		}
		if tool == "get_frequent_errors" {
			q += " GROUP BY 1 ORDER BY occurrences DESC,latest_ms DESC,message_prefix"
		} else {
			q += " ORDER BY timestamp_ms DESC,id DESC"
		}
	case "get_performance":
		q = `SELECT substr(endpoint,1,512) AS endpoint,service,environment,sum(request_count) AS requests,
 sum(error_count) AS errors,round(1.0*sum(duration_sum_ms)/nullif(sum(request_count),0),2) AS mean_ms,
 max(max_duration_ms) AS max_ms FROM performance_metrics WHERE site_id=? AND bucket_start>=? AND bucket_start<?
 GROUP BY endpoint,service,environment ORDER BY requests DESC,endpoint,service,environment`
		args = append(args, in.From, in.To)
	case "search_tickets":
		q = `SELECT id AS ticket_id,substr(subject,1,256) AS subject,status,updated_at,message_count FROM tickets
 WHERE site_id=? AND updated_at>=? AND updated_at<? AND instr(lower(subject),lower(?))>0 ORDER BY updated_at DESC,id DESC`
		args = append(args, in.From, in.To, in.Search)
	case "get_ticket":
		q = `SELECT m.created_at,m.author,substr(m.body,1,1024) AS body FROM ticket_messages m JOIN tickets t ON t.id=m.ticket_id
 WHERE t.site_id=? AND t.id=? ORDER BY m.created_at,m.id`
		args = append(args, in.Ticket)
	case "get_feedback":
		q = `SELECT rating,substr(comment,1,1024) AS comment,created_at FROM feedback WHERE site_id=? AND created_at>=? AND created_at<? ORDER BY created_at DESC,id DESC`
		args = append(args, in.From, in.To)
	case "list_reports":
		q = `SELECT r.id,r.name,r.source,r.updated_at FROM analyze_reports r WHERE r.site_id=? AND ` + analyzeReadable + ` ORDER BY r.updated_at DESC,r.id DESC`
		args = append(args, owner)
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
		q = `WITH counts(day,n) AS (` + q + `) SELECT strftime('%Y-%m-%d',day*86400,'unixepoch') AS day_utc,n AS occurrences FROM counts ORDER BY day DESC`
	case "get_analytics":
		q = `SELECT strftime('%Y-%m-%d',s.started_at,'unixepoch') AS day_utc,count(*) AS sessions,sum(s.page_count) AS pages
 FROM sessions s WHERE s.site_id=? AND s.started_at>=? AND s.started_at<? AND ` + sessionListableQualified + ` GROUP BY 1 ORDER BY 1 DESC`
		args = append(args, in.From, in.To)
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

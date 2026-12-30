package store

import (
	"context"
	"database/sql"
	"slices"
)

// Counts apply to the selected site and session-start window, before text
// filters. Unprocessed recordings must not be mistaken for negative matches.
type AIReplayCoverage struct {
	Ready       int64 `json:"ready"`
	Pending     int64 `json:"pending"`
	Partial     int64 `json:"partial"`
	Failed      int64 `json:"failed"`
	Unavailable int64 `json:"no_recording"`
}

const aiReplayStatus = `COALESCE((SELECT status FROM ai_replay_state rs WHERE rs.session_id=s.id),
 CASE WHEN EXISTS(SELECT 1 FROM chunks c WHERE c.session_id=s.id) THEN 'pending' ELSE 'unavailable' END)`

func (s *Store) aiReplayCoverage(ctx context.Context, tx *sql.Tx, in AIRead) error {
	if in.Replay == nil {
		return nil
	}
	c := in.Replay
	*c = AIReplayCoverage{}
	q := "SELECT " + aiReplayStatus + " AS coverage,count(*) FROM sessions s WHERE s.site_id=?"
	args := []any{in.Site}
	if in.Session != "" {
		q += " AND s.id=?"
		args = append(args, in.Session)
	} else {
		q += " AND s.started_at>=? AND s.started_at<? AND " + sessionListableQualified
		args = append(args, in.From, in.To)
	}
	rows, err := tx.QueryContext(ctx, q+" GROUP BY coverage", args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var status string
		var count int64
		if err := rows.Scan(&status, &count); err != nil {
			return err
		}
		switch status {
		case "ready":
			c.Ready = count
		case "partial":
			c.Partial = count
		case "failed":
			c.Failed = count
		case "unavailable":
			c.Unavailable = count
		default:
			c.Pending += count
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if c.Pending > 0 {
		s.QueueAIReplay(in.Site, in.Session, in.From, in.To)
	}
	return nil
}

// Resolve SPA navigation from recorded page visits. rrweb Meta alone may
// retain an old URL when pushState changed the route without a reload.
func aiActivityQuery(tool string, in AIRead, scopes []string) (string, []any) {
	// Keep each source site-scoped. Only authorized tables participate in
	// filtering, ordering and pagination, even for a free-text search.
	q := `WITH target AS (SELECT id,site_id,initial_url,started_at FROM sessions WHERE site_id=? AND id=?),
 events(timestamp_ms,kind,event_index,label,element,node_id,x,y,url,action,raw_details) AS (
 SELECT r.timestamp_ms,r.kind,r.ordinal,r.label,r.element,r.node_id,
 CASE WHEN r.kind='click' THEN r.x END,CASE WHEN r.kind='click' THEN r.y END,r.url,'',NULL
 FROM target s JOIN ai_replay_events r ON r.session_id=s.id`
	if tool == "get_session_timeline" {
		q += ` UNION ALL SELECT p.entered_at*1000,'page',p.idx,'','',NULL,NULL,NULL,p.url,'',NULL
 FROM target s JOIN pages p ON p.session_id=s.id
 UNION ALL SELECT e.ts,'action',e.rowid,'','',NULL,NULL,NULL,'',substr(trim(e.name||' '||e.track_id),1,256),nullif(e.details,'')
 FROM target s JOIN custom_events e ON e.session_id=s.id`
		if slices.Contains(scopes, "logs") {
			q += ` UNION ALL SELECT l.timestamp_ms,'log',l.id,l.severity,'',NULL,NULL,NULL,l.url,substr(l.message,1,512),NULL
 FROM target s JOIN logs l ON l.session_id=s.id AND l.site_id=s.site_id`
		}
		if slices.Contains(scopes, "tickets") {
			q += ` UNION ALL SELECT t.created_at*1000,'ticket',t.id,t.status,'',NULL,NULL,NULL,t.page_url,substr(t.subject,1,256),NULL
 FROM target s JOIN tickets t ON t.session_id=s.id AND t.site_id=s.site_id`
		}
		if slices.Contains(scopes, "feedback") {
			q += ` UNION ALL SELECT f.created_at*1000,'feedback',f.id,f.rating,'',NULL,NULL,NULL,'',substr(f.comment,1,512),NULL
 FROM target s JOIN feedback f ON f.session_id=s.id AND f.site_id=s.site_id`
		}
	}
	q += `), activity AS (SELECT s.id AS session_id,e.timestamp_ms,e.kind,e.event_index,
 e.timestamp_ms-s.started_at*1000 AS elapsed_ms,e.label,e.element,e.node_id,e.x,e.y,e.action,e.raw_details,
 ` + aiPage("coalesce(nullif(p.url,''),nullif(e.url,''),s.initial_url)") + ` AS page,
 substr(p.title,1,256) AS page_title,
 CASE WHEN e.kind='page' AND p.left_at>=p.entered_at THEN (p.left_at-p.entered_at)*1000 END AS dwell_ms
 FROM target s CROSS JOIN events e LEFT JOIN pages p ON p.session_id=s.id AND p.idx=CASE WHEN e.kind='page' THEN e.event_index
 ELSE (SELECT pp.idx FROM pages pp WHERE pp.session_id=s.id AND pp.entered_at<=e.timestamp_ms/1000 ORDER BY pp.idx DESC LIMIT 1) END)
 SELECT * FROM activity WHERE 1=1`
	args := []any{in.Site, in.Session}
	switch tool {
	case "get_session_clicks":
		q += " AND kind='click'"
	case "get_session_popups":
		q += " AND kind IN ('popup','popup_visible')"
	default:
		if in.Kind != "" {
			q += " AND kind=?"
			args = append(args, in.Kind)
		}
	}
	if in.To != 0 {
		q += " AND timestamp_ms>=? AND timestamp_ms<?"
		args = append(args, in.From*1000, in.To*1000)
	}
	if in.Search != "" {
		expr := "label"
		if tool == "get_session_timeline" {
			expr = "coalesce(page,'')||' '||coalesce(page_title,'')||' '||action||' '||label"
		}
		q += " AND instr(lower(" + expr + "),lower(?))>0"
		args = append(args, in.Search)
	}
	if in.URL != "" {
		q += " AND instr(lower(page),lower(?))>0"
		args = append(args, in.URL)
	}
	if in.Element != "" {
		q += " AND element=? COLLATE NOCASE"
		args = append(args, in.Element)
	}
	return q + " ORDER BY timestamp_ms,kind,event_index", args
}

package store

// Apply the same predicates before pagination or error aggregation. Restrict
// both sides of the join to the granted site, including service discovery.
func aiLogQuery(tool string, in AIRead) (string, []any) {
	page := aiPage("l.url")
	q := `SELECT l.id,l.timestamp_ms,l.severity,l.session_id,sv.id AS service_id,sv.name AS service,l.environment,
 CASE WHEN l.service_id IS NULL THEN 'browser' ELSE 'service' END AS source,` + page + ` AS url`
	if tool == "get_log" {
		q += ",l.created_at,l.extra AS raw_extra,l.message AS raw_message"
	} else {
		q += ",substr(l.message,1,1024) AS message,l.extra<>'' AS has_extra"
	}
	if tool == "get_frequent_errors" {
		q = `SELECT substr(l.message,1,256) AS message_prefix,count(*) AS occurrences,max(l.timestamp_ms) AS latest_ms`
	}
	q += ` FROM logs l LEFT JOIN services sv ON sv.id=l.service_id AND sv.site_id=l.site_id
 WHERE l.site_id=? AND (l.service_id IS NULL OR sv.id IS NOT NULL)
 AND (l.session_id IS NULL OR EXISTS(SELECT 1 FROM sessions s WHERE s.id=l.session_id AND s.site_id=l.site_id))`
	args := []any{in.Site}
	if tool == "get_log" {
		return q + " AND l.id=?", append(args, in.LogID)
	}
	if in.To != 0 {
		q += " AND l.timestamp_ms>=? AND l.timestamp_ms<?"
		args = append(args, in.From*1000, in.To*1000)
	}
	if in.ServiceID != 0 {
		q += " AND l.service_id=?"
		args = append(args, in.ServiceID)
	}
	switch in.Source {
	case "browser":
		q += " AND l.service_id IS NULL"
	case "service":
		q += " AND l.service_id IS NOT NULL"
	}
	for _, f := range []struct{ condition, value string }{
		{"sv.name=? COLLATE NOCASE", in.Service},
		{"l.environment=? COLLATE NOCASE", in.Environment},
		{"l.session_id=?", in.Session},
		{"l.severity=?", in.Severity},
		{"instr(lower(l.message),lower(?))>0", in.Search},
		{"instr(lower(" + page + "),lower(?))>0", in.URL},
	} {
		if f.value != "" {
			q += " AND " + f.condition
			args = append(args, f.value)
		}
	}
	if tool == "get_frequent_errors" {
		q += " AND l.severity='error' GROUP BY 1 HAVING count(*)>=? ORDER BY occurrences DESC,latest_ms DESC,message_prefix"
		args = append(args, in.MinCount)
	} else {
		q += " ORDER BY l.timestamp_ms DESC,l.id DESC"
	}
	return q, args
}

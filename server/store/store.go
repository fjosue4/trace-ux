package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"sync"
	"sync/atomic"
	"time"

	_ "modernc.org/sqlite"
)

// Store wraps the SQLite database. All timestamps are unix seconds.
type Store struct {
	DB *sql.DB
	// readDB serves read-only queries on the hot request paths: the tracker's
	// site lookup, dashboard auth and the Logs page. DB is a single connection
	// shared with every ingest write, so anything that holds it (a long write,
	// a slow statement) would otherwise stall those reads behind it. WAL lets
	// these readers run while a write is in progress.
	readDB *sql.DB

	replayMu     sync.Mutex
	replayWorker *aiReplayWorker

	searchMu    sync.Mutex
	searchWake  chan struct{}
	searchStop  chan struct{}
	searchDone  chan struct{}
	searchBatch int
	lastIngest  atomic.Int64

	searchBytesMu sync.Mutex
	searchBytesAt time.Time
	searchBytes   int64

	connWatchCancel context.CancelFunc
	connWatchDone   chan struct{}
}

// errBadJSON mirrors the dashboard API's own "invalid JSON body" sentinel
// (main package, api.go) for store-side input validation that predates the
// store/main package split. The two are independent values with the same
// message; nothing compares them for identity across the package boundary.
var errBadJSON = errors.New("invalid JSON body")

func OpenStore(path string) (*Store, error) {
	// auto_vacuum(incremental) is load-bearing for disk-pressure pruning: without
	// it, deleting recordings moves their pages to the freelist and the FILE never
	// shrinks, so the filesystem gets nothing back (see spacesweep.go).
	//
	// SQLite only honours this on a database with no tables yet -- on an existing
	// file the pragma is silently ignored and the only way to change it is a full
	// VACUUM. New installs therefore get it for free; migrate() warns about the
	// older ones rather than pretending.
	dsn := path + "?_pragma=journal_mode(WAL)&_pragma=busy_timeout(10000)&_pragma=foreign_keys(1)&_pragma=synchronous(NORMAL)&_pragma=auto_vacuum(incremental)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	// SQLite driver serializes writes anyway; a small pool avoids
	// SQLITE_BUSY churn between the API and the retention job.
	db.SetMaxOpenConns(1)
	s := &Store{DB: db}
	if err := s.migrate(); err != nil {
		db.Close()
		return nil, err
	}
	readDB, err := sql.Open("sqlite", path+"?_pragma=busy_timeout(10000)&_pragma=query_only(1)")
	if err != nil {
		db.Close()
		return nil, err
	}
	readDB.SetMaxOpenConns(4)
	readDB.SetMaxIdleConns(4)
	if err := readDB.Ping(); err != nil {
		readDB.Close()
		db.Close()
		return nil, fmt.Errorf("open read pool: %w", err)
	}
	s.readDB = readDB
	if err := secureStoreFiles(path); err != nil {
		readDB.Close()
		db.Close()
		return nil, err
	}
	s.startSearchIndexWorker()
	s.startWriteConnWatch(writeConnProbeEvery, writeConnSlowAfter)
	return s, nil
}

func secureStoreFiles(path string) error {
	for _, file := range []string{path, path + "-wal", path + "-shm"} {
		if err := os.Chmod(file, 0o600); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("secure database file %s: %w", file, err)
		}
	}
	return nil
}

func (s *Store) Close() error {
	s.ConfigureAIReplay("", nil)
	s.stopWriteConnWatch()
	if s.searchStop != nil {
		close(s.searchStop)
		<-s.searchDone
	}
	readErr := s.readDB.Close()
	writeErr := s.DB.Close()
	if writeErr != nil {
		return writeErr
	}
	return readErr
}

var migrations = []string{
	`
	CREATE TABLE IF NOT EXISTS sites (
		id         INTEGER PRIMARY KEY,
		name       TEXT    NOT NULL,
		site_key   TEXT    NOT NULL UNIQUE,
		created_at INTEGER NOT NULL
	);

	CREATE TABLE IF NOT EXISTS sessions (
		id           TEXT    PRIMARY KEY,
		site_id      INTEGER NOT NULL REFERENCES sites(id) ON DELETE CASCADE,
		started_at   INTEGER NOT NULL,
		last_seen    INTEGER NOT NULL,
		duration_ms  INTEGER NOT NULL DEFAULT 0,
		page_count   INTEGER NOT NULL DEFAULT 0,
		event_count  INTEGER NOT NULL DEFAULT 0,
		initial_url  TEXT    NOT NULL DEFAULT '',
		exit_url     TEXT    NOT NULL DEFAULT '',
		referrer     TEXT    NOT NULL DEFAULT '',
		utm_source   TEXT    NOT NULL DEFAULT '',
		utm_medium   TEXT    NOT NULL DEFAULT '',
		utm_campaign TEXT    NOT NULL DEFAULT '',
		browser      TEXT    NOT NULL DEFAULT '',
		os           TEXT    NOT NULL DEFAULT '',
		device       TEXT    NOT NULL DEFAULT '',
		viewport_w   INTEGER NOT NULL DEFAULT 0,
		viewport_h   INTEGER NOT NULL DEFAULT 0,
		screen_w     INTEGER NOT NULL DEFAULT 0,
		screen_h     INTEGER NOT NULL DEFAULT 0,
		ip_hash      TEXT    NOT NULL DEFAULT '',
		country      TEXT    NOT NULL DEFAULT '',
		user_agent   TEXT    NOT NULL DEFAULT ''
	);
	CREATE INDEX IF NOT EXISTS idx_sessions_site_started ON sessions(site_id, started_at DESC);

	CREATE TABLE IF NOT EXISTS chunks (
		session_id TEXT    NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
		seq        INTEGER NOT NULL,
		events     INTEGER NOT NULL DEFAULT 0,
		data       BLOB    NOT NULL,
		created_at INTEGER NOT NULL,
		PRIMARY KEY (session_id, seq)
	);

	CREATE TABLE IF NOT EXISTS pages (
		session_id TEXT    NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
		idx        INTEGER NOT NULL,
		url        TEXT    NOT NULL,
		title      TEXT    NOT NULL DEFAULT '',
		entered_at INTEGER NOT NULL,
		left_at    INTEGER NOT NULL DEFAULT 0,
		PRIMARY KEY (session_id, idx)
	);
	`,
	// v2: dashboard users with roles + revocable login sessions.
	`
	CREATE TABLE IF NOT EXISTS users (
		id            INTEGER PRIMARY KEY,
		username      TEXT    NOT NULL UNIQUE COLLATE NOCASE,
		password_hash TEXT    NOT NULL,
		role          TEXT    NOT NULL DEFAULT 'viewer' CHECK (role IN ('admin', 'viewer')),
		created_at    INTEGER NOT NULL
	);

	CREATE TABLE IF NOT EXISTS auth_sessions (
		token_hash TEXT    PRIMARY KEY,
		user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
		created_at INTEGER NOT NULL,
		expires_at INTEGER NOT NULL
	);
	CREATE INDEX IF NOT EXISTS idx_auth_sessions_user    ON auth_sessions(user_id);
	CREATE INDEX IF NOT EXISTS idx_auth_sessions_expiry  ON auth_sessions(expires_at);
	CREATE INDEX IF NOT EXISTS idx_pages_url             ON pages(url);
	`,
	// v3: visitor identity + tracked custom events ("trace-ux-track-id" clicks).
	`
	ALTER TABLE sessions ADD COLUMN user_id   TEXT NOT NULL DEFAULT '';
	ALTER TABLE sessions ADD COLUMN client_id TEXT NOT NULL DEFAULT '';
	ALTER TABLE sessions ADD COLUMN remote_id TEXT NOT NULL DEFAULT '';

	CREATE TABLE IF NOT EXISTS custom_events (
		session_id TEXT    NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
		ts         INTEGER NOT NULL,
		name       TEXT    NOT NULL,
		track_id   TEXT    NOT NULL DEFAULT '',
		PRIMARY KEY (session_id, ts, name, track_id)
	);
	CREATE INDEX IF NOT EXISTS idx_custom_events_session ON custom_events(session_id, ts);
	`,
	// v4: in-app visitor feedback and survey responses.
	`
	CREATE TABLE IF NOT EXISTS feedback (
		id         INTEGER PRIMARY KEY,
		site_id    INTEGER NOT NULL REFERENCES sites(id) ON DELETE CASCADE,
		session_id TEXT    NOT NULL DEFAULT '',
		survey_id  TEXT    NOT NULL DEFAULT 'default',
		rating     INTEGER NOT NULL,
		comment    TEXT    NOT NULL DEFAULT '',
		created_at INTEGER NOT NULL
	);
	CREATE INDEX IF NOT EXISTS idx_feedback_site   ON feedback(site_id, created_at DESC);
	CREATE INDEX IF NOT EXISTS idx_feedback_survey ON feedback(site_id, survey_id);
	`,
	// v5: custom survey answers — a JSON array of {id, label, value} per response.
	`
	ALTER TABLE feedback ADD COLUMN answers TEXT NOT NULL DEFAULT '';
	`,
	// v6: per-site configuration managed from the dashboard — recording on/off
	// and the feedback/survey widget setup (JSON).
	`
	ALTER TABLE sites ADD COLUMN recording_enabled INTEGER NOT NULL DEFAULT 1;
	ALTER TABLE sites ADD COLUMN config TEXT NOT NULL DEFAULT '';
	`,
	// v7: the site's own URL — the CORS allowlist for the public tracker
	// endpoints is derived from it, so cross-origin recording only works for
	// sites an admin actually added.
	`
	ALTER TABLE sites ADD COLUMN url TEXT NOT NULL DEFAULT '';
	`,
	// v8: short-lived, site-scoped demo replay capabilities.
	`
	CREATE TABLE IF NOT EXISTS demo_replay_tokens (
		token_hash TEXT PRIMARY KEY,
		site_id INTEGER NOT NULL REFERENCES sites(id) ON DELETE CASCADE,
		session_id TEXT NOT NULL,
		created_at INTEGER NOT NULL,
		expires_at INTEGER NOT NULL
	);
	CREATE INDEX IF NOT EXISTS idx_demo_replay_tokens_expiry ON demo_replay_tokens(expires_at);
	`,
	// v9: logs captured by the tracker and linked to recordings.
	`
	CREATE TABLE IF NOT EXISTS logs (
		id           INTEGER PRIMARY KEY,
		session_id   TEXT    NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
		client_seq   INTEGER NOT NULL,
		timestamp_ms INTEGER NOT NULL,
		severity     TEXT    NOT NULL CHECK (severity IN ('debug', 'info', 'warn', 'error')),
		message      TEXT    NOT NULL,
		url          TEXT    NOT NULL DEFAULT '',
		created_at   INTEGER NOT NULL,
		UNIQUE (session_id, client_seq)
	);
	CREATE INDEX IF NOT EXISTS idx_logs_session_time ON logs(session_id, timestamp_ms);
	CREATE INDEX IF NOT EXISTS idx_logs_severity_time ON logs(severity, created_at DESC);
	`,
	// v10: backend endpoint latency metrics. Rows hold one minute of histogram
	// data per site, endpoint and deployment identity instead of one row per
	// request, keeping the small SQLite store bounded and queryable.
	`
	CREATE TABLE IF NOT EXISTS performance_keys (
		id           INTEGER PRIMARY KEY,
		site_id      INTEGER NOT NULL UNIQUE REFERENCES sites(id) ON DELETE CASCADE,
		key_hash     TEXT    NOT NULL UNIQUE,
		key_prefix   TEXT    NOT NULL,
		created_at   INTEGER NOT NULL,
		last_used_at INTEGER NOT NULL DEFAULT 0
	);
	CREATE INDEX IF NOT EXISTS idx_performance_keys_site ON performance_keys(site_id);

	CREATE TABLE IF NOT EXISTS performance_metrics (
		id               INTEGER PRIMARY KEY,
		site_id          INTEGER NOT NULL REFERENCES sites(id) ON DELETE CASCADE,
		bucket_start     INTEGER NOT NULL,
		environment      TEXT    NOT NULL DEFAULT '',
		service          TEXT    NOT NULL DEFAULT '',
		version          TEXT    NOT NULL DEFAULT '',
		endpoint         TEXT    NOT NULL DEFAULT '',
		request_count    INTEGER NOT NULL DEFAULT 0,
		error_count      INTEGER NOT NULL DEFAULT 0,
		duration_sum_ms  INTEGER NOT NULL DEFAULT 0,
		max_duration_ms  INTEGER NOT NULL DEFAULT 0,
		bucket_counts    TEXT    NOT NULL DEFAULT '[0,0,0,0,0,0,0,0,0,0,0,0]',
		UNIQUE (site_id, bucket_start, environment, service, version, endpoint)
	);
	CREATE INDEX IF NOT EXISTS idx_performance_metrics_site_time
		ON performance_metrics(site_id, bucket_start DESC);
	CREATE INDEX IF NOT EXISTS idx_performance_metrics_dimensions
		ON performance_metrics(site_id, environment, service, version, endpoint);
	`,
	// v11: allow more than one backend key per site and keep a safe display hint
	// for each key. Existing keys are preserved; their suffix is unknown because
	// v10 deliberately stored only a hash and prefix.
	`
	CREATE TABLE performance_keys_v11 (
		id           INTEGER PRIMARY KEY,
		site_id      INTEGER NOT NULL REFERENCES sites(id) ON DELETE CASCADE,
		key_hash     TEXT    NOT NULL UNIQUE,
		key_prefix   TEXT    NOT NULL,
		key_suffix   TEXT    NOT NULL DEFAULT '',
		created_at   INTEGER NOT NULL,
		last_used_at INTEGER NOT NULL DEFAULT 0
	);
	INSERT INTO performance_keys_v11 (id, site_id, key_hash, key_prefix, key_suffix, created_at, last_used_at)
		SELECT id, site_id, key_hash, key_prefix, '', created_at, last_used_at
		FROM performance_keys;
	DROP TABLE performance_keys;
	ALTER TABLE performance_keys_v11 RENAME TO performance_keys;
	CREATE INDEX IF NOT EXISTS idx_performance_keys_site ON performance_keys(site_id);
	`,
	// v12: site-scoped announcements and anonymous visitor engagement.
	`
	CREATE TABLE IF NOT EXISTS announcements (
		id INTEGER PRIMARY KEY,
		site_id INTEGER NOT NULL REFERENCES sites(id) ON DELETE CASCADE,
		title TEXT NOT NULL,
		summary TEXT NOT NULL DEFAULT '',
		body TEXT NOT NULL DEFAULT '',
		release_label TEXT NOT NULL DEFAULT '',
		link_url TEXT NOT NULL DEFAULT '',
		status TEXT NOT NULL DEFAULT 'draft' CHECK (status IN ('draft','published','archived')),
		published_at INTEGER NOT NULL DEFAULT 0,
		created_at INTEGER NOT NULL,
		updated_at INTEGER NOT NULL
	);
	CREATE INDEX IF NOT EXISTS idx_announcements_site_status ON announcements(site_id, status, published_at DESC);
	CREATE TABLE IF NOT EXISTS announcement_reactions (
		announcement_id INTEGER NOT NULL REFERENCES announcements(id) ON DELETE CASCADE,
		visitor_key TEXT NOT NULL,
		created_at INTEGER NOT NULL,
		PRIMARY KEY (announcement_id, visitor_key)
	);
	CREATE TABLE IF NOT EXISTS announcement_comments (
		id INTEGER PRIMARY KEY,
		announcement_id INTEGER NOT NULL REFERENCES announcements(id) ON DELETE CASCADE,
		visitor_key TEXT NOT NULL,
		body TEXT NOT NULL,
		status TEXT NOT NULL DEFAULT 'visible' CHECK (status IN ('visible','hidden')),
		created_at INTEGER NOT NULL
	);
	CREATE INDEX IF NOT EXISTS idx_announcement_comments ON announcement_comments(announcement_id, created_at DESC);
	CREATE TABLE IF NOT EXISTS announcement_reads (
		announcement_id INTEGER NOT NULL REFERENCES announcements(id) ON DELETE CASCADE,
		visitor_key TEXT NOT NULL,
		read_at INTEGER NOT NULL,
		PRIMARY KEY (announcement_id, visitor_key)
	);
	`,
	// v13: optional custom launcher icon for the unified widget. Kept in its
	// own table so the blob never rides along with the per-request site reads.
	`
	CREATE TABLE IF NOT EXISTS site_widget_icons (
		site_id    INTEGER PRIMARY KEY REFERENCES sites(id) ON DELETE CASCADE,
		mime       TEXT    NOT NULL,
		bytes      BLOB    NOT NULL,
		etag       TEXT    NOT NULL,
		width      INTEGER NOT NULL DEFAULT 0,
		height     INTEGER NOT NULL DEFAULT 0,
		updated_at INTEGER NOT NULL
	);
	`,
	// v14: visitor-facing support tickets and their threaded messages.
	`
	CREATE TABLE IF NOT EXISTS tickets (
		id INTEGER PRIMARY KEY,
		site_id INTEGER NOT NULL REFERENCES sites(id) ON DELETE CASCADE,
		visitor_key TEXT NOT NULL,
		user_id TEXT NOT NULL DEFAULT '',
		email TEXT NOT NULL DEFAULT '',
		name TEXT NOT NULL DEFAULT '',
		subject TEXT NOT NULL,
		status TEXT NOT NULL DEFAULT 'open'
			CHECK (status IN ('open','in_progress','under_review','closed')),
		session_id TEXT NOT NULL DEFAULT '',
		page_url TEXT NOT NULL DEFAULT '',
		message_count INTEGER NOT NULL DEFAULT 0,
		last_message_at INTEGER NOT NULL DEFAULT 0,
		last_message_author TEXT NOT NULL DEFAULT 'visitor'
			CHECK (last_message_author IN ('visitor','staff')),
		created_at INTEGER NOT NULL,
		updated_at INTEGER NOT NULL
	);
	CREATE INDEX IF NOT EXISTS idx_tickets_site_status ON tickets(site_id, status, last_message_at DESC);
	CREATE INDEX IF NOT EXISTS idx_tickets_visitor ON tickets(site_id, visitor_key, last_message_at DESC);

	CREATE TABLE IF NOT EXISTS ticket_messages (
		id INTEGER PRIMARY KEY,
		ticket_id INTEGER NOT NULL REFERENCES tickets(id) ON DELETE CASCADE,
		author TEXT NOT NULL CHECK (author IN ('visitor','staff')),
		user_id INTEGER NOT NULL DEFAULT 0,
		author_name TEXT NOT NULL DEFAULT '',
		body TEXT NOT NULL,
		created_at INTEGER NOT NULL
	);
	CREATE INDEX IF NOT EXISTS idx_ticket_messages ON ticket_messages(ticket_id, created_at);
	`,
	// v15: attribute engagement to a visitor. Likes, comments and feedback all
	// carried an anonymous localStorage key at most; user_id is whatever the
	// host page passed to identify(), so a signed-in visitor is recognisable
	// while an anonymous one still works exactly as before. feedback gains the
	// visitor key so a staff-opened ticket can reach that visitor's widget.
	`
	ALTER TABLE announcement_reactions ADD COLUMN user_id TEXT NOT NULL DEFAULT '';
	ALTER TABLE announcement_comments  ADD COLUMN user_id TEXT NOT NULL DEFAULT '';
	ALTER TABLE feedback ADD COLUMN visitor_key TEXT NOT NULL DEFAULT '';
	ALTER TABLE feedback ADD COLUMN user_id     TEXT NOT NULL DEFAULT '';
	CREATE INDEX IF NOT EXISTS idx_feedback_visitor ON feedback(site_id, visitor_key);
	`,
	// v16: store each stylesheet once instead of once per snapshot. See
	// cssdedupe.go for why this is a link table and not a reference count.
	`
	CREATE TABLE IF NOT EXISTS css_assets (
		hash       TEXT PRIMARY KEY,
		data       BLOB    NOT NULL,
		bytes      INTEGER NOT NULL,
		created_at INTEGER NOT NULL
	);
	CREATE TABLE IF NOT EXISTS session_css (
		session_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
		hash       TEXT NOT NULL,
		PRIMARY KEY (session_id, hash)
	);
	CREATE INDEX IF NOT EXISTS idx_session_css_hash ON session_css(hash);
	`,
	// v17: archive support tickets without removing their conversation. The
	// archive timestamp is separate from the workflow status so unarchiving can
	// restore the ticket to the state it had before it was archived.
	`
	ALTER TABLE tickets ADD COLUMN archived_at INTEGER NOT NULL DEFAULT 0;
	CREATE INDEX IF NOT EXISTS idx_tickets_site_archived ON tickets(site_id, archived_at, last_message_at DESC);
	`,
	// v18: instance-wide Slack integration. A single row (id=1) holds routing
	// mode, per-notification enabled flags and the log matcher; webhook URLs
	// are stored as opaque ciphertext blobs the store never decrypts (see
	// slack_crypto.go). Disabled and empty by default, so existing installs
	// are unaffected until an admin configures it from the dashboard.
	`
	CREATE TABLE IF NOT EXISTS slack_integration (
		id                   INTEGER PRIMARY KEY CHECK (id = 1),
		routing_mode         TEXT    NOT NULL DEFAULT 'single' CHECK (routing_mode IN ('single','per_notification')),
		common_ciphertext    BLOB    NOT NULL DEFAULT x'',
		common_fingerprint   TEXT    NOT NULL DEFAULT '',
		common_hint          TEXT    NOT NULL DEFAULT '',
		tickets_enabled      INTEGER NOT NULL DEFAULT 0,
		tickets_ciphertext   BLOB    NOT NULL DEFAULT x'',
		tickets_fingerprint  TEXT    NOT NULL DEFAULT '',
		tickets_hint         TEXT    NOT NULL DEFAULT '',
		logs_enabled         INTEGER NOT NULL DEFAULT 0,
		logs_ciphertext      BLOB    NOT NULL DEFAULT x'',
		logs_fingerprint     TEXT    NOT NULL DEFAULT '',
		logs_hint            TEXT    NOT NULL DEFAULT '',
		logs_match_mode      TEXT    NOT NULL DEFAULT 'contains' CHECK (logs_match_mode IN ('contains','exact')),
		logs_match_value     TEXT    NOT NULL DEFAULT '',
		system_enabled       INTEGER NOT NULL DEFAULT 0,
		system_ciphertext    BLOB    NOT NULL DEFAULT x'',
		system_fingerprint   TEXT    NOT NULL DEFAULT '',
		system_hint          TEXT    NOT NULL DEFAULT '',
		updated_at           INTEGER NOT NULL DEFAULT 0
	);
	INSERT OR IGNORE INTO slack_integration (id) VALUES (1);
	`,
	// v19: a fourth Slack notification kind for custom events the host page
	// explicitly flags with notify: true (window.TraceUX.track(...) or a
	// trace-ux-track-notify click), independent of the browser-log matcher.
	`
	ALTER TABLE slack_integration ADD COLUMN custom_enabled     INTEGER NOT NULL DEFAULT 0;
	ALTER TABLE slack_integration ADD COLUMN custom_ciphertext  BLOB    NOT NULL DEFAULT x'';
	ALTER TABLE slack_integration ADD COLUMN custom_fingerprint TEXT    NOT NULL DEFAULT '';
	ALTER TABLE slack_integration ADD COLUMN custom_hint        TEXT    NOT NULL DEFAULT '';
	`,
	// v20: tickets/logs/custom-event Slack notifications become per-site --
	// each site picks its own webhook(s), since those events all belong to one
	// site. System health has no site to attach to (it's about the TraceUX
	// server itself) and stays instance-wide, so slack_integration is trimmed
	// down to just that single toggle+webhook rather than deleted.
	`
	CREATE TABLE IF NOT EXISTS site_slack_integration (
		site_id             INTEGER PRIMARY KEY REFERENCES sites(id) ON DELETE CASCADE,
		routing_mode        TEXT    NOT NULL DEFAULT 'single' CHECK (routing_mode IN ('single','per_notification')),
		common_ciphertext   BLOB    NOT NULL DEFAULT x'',
		common_fingerprint  TEXT    NOT NULL DEFAULT '',
		common_hint         TEXT    NOT NULL DEFAULT '',
		tickets_enabled     INTEGER NOT NULL DEFAULT 0,
		tickets_ciphertext  BLOB    NOT NULL DEFAULT x'',
		tickets_fingerprint TEXT    NOT NULL DEFAULT '',
		tickets_hint        TEXT    NOT NULL DEFAULT '',
		logs_enabled        INTEGER NOT NULL DEFAULT 0,
		logs_ciphertext     BLOB    NOT NULL DEFAULT x'',
		logs_fingerprint    TEXT    NOT NULL DEFAULT '',
		logs_hint           TEXT    NOT NULL DEFAULT '',
		logs_match_mode     TEXT    NOT NULL DEFAULT 'contains' CHECK (logs_match_mode IN ('contains','exact')),
		logs_match_value    TEXT    NOT NULL DEFAULT '',
		custom_enabled      INTEGER NOT NULL DEFAULT 0,
		custom_ciphertext   BLOB    NOT NULL DEFAULT x'',
		custom_fingerprint  TEXT    NOT NULL DEFAULT '',
		custom_hint         TEXT    NOT NULL DEFAULT '',
		updated_at          INTEGER NOT NULL DEFAULT 0
	);
	-- Preserve the pre-v20 instance-wide notification configuration for every
	-- existing site. The rows are independent after this copy: changing one
	-- site's webhook never changes another site's row. New sites get the
	-- disabled defaults above when they first open their Integrations tab.
	INSERT INTO site_slack_integration (
		site_id, routing_mode,
		common_ciphertext, common_fingerprint, common_hint,
		tickets_enabled, tickets_ciphertext, tickets_fingerprint, tickets_hint,
		logs_enabled, logs_ciphertext, logs_fingerprint, logs_hint,
		logs_match_mode, logs_match_value,
		custom_enabled, custom_ciphertext, custom_fingerprint, custom_hint,
		updated_at
	)
	SELECT s.id, legacy.routing_mode,
		legacy.common_ciphertext, legacy.common_fingerprint, legacy.common_hint,
		legacy.tickets_enabled, legacy.tickets_ciphertext, legacy.tickets_fingerprint, legacy.tickets_hint,
		legacy.logs_enabled, legacy.logs_ciphertext, legacy.logs_fingerprint, legacy.logs_hint,
		legacy.logs_match_mode, legacy.logs_match_value,
		legacy.custom_enabled, legacy.custom_ciphertext, legacy.custom_fingerprint, legacy.custom_hint,
		legacy.updated_at
	FROM sites s
	CROSS JOIN slack_integration legacy
	WHERE legacy.id = 1;

	CREATE TABLE slack_integration_v20 (
		id                 INTEGER PRIMARY KEY CHECK (id = 1),
		system_enabled     INTEGER NOT NULL DEFAULT 0,
		system_ciphertext  BLOB    NOT NULL DEFAULT x'',
		system_fingerprint TEXT    NOT NULL DEFAULT '',
		system_hint        TEXT    NOT NULL DEFAULT '',
		updated_at         INTEGER NOT NULL DEFAULT 0
	);
	INSERT INTO slack_integration_v20 (id, system_enabled, system_ciphertext, system_fingerprint, system_hint, updated_at)
		SELECT id, system_enabled, system_ciphertext, system_fingerprint, system_hint, updated_at FROM slack_integration;
	DROP TABLE slack_integration;
	ALTER TABLE slack_integration_v20 RENAME TO slack_integration;
	`,
	// v21: announcements may carry non-visual key/value metadata to the npm
	// integration's onAnnouncement callback. It is deliberately separate from
	// the visitor-facing copy, but it is still browser-visible metadata.
	`
	ALTER TABLE announcements ADD COLUMN internal_headers TEXT NOT NULL DEFAULT '{}';
	`,
	// v22: persist structured details attached to tracked custom events. Notify
	// remains an ingest-only delivery flag; details are part of the event shown
	// by the session API and used when building Slack notifications.
	`
	ALTER TABLE custom_events ADD COLUMN details TEXT NOT NULL DEFAULT '';
	`,
	// v23: store the Slack app signing secret alongside the instance-wide
	// system-health integration. It is encrypted like webhook secrets and only
	// its masked hint is returned to the dashboard.
	`
	ALTER TABLE slack_integration ADD COLUMN signing_ciphertext BLOB NOT NULL DEFAULT x'';
	ALTER TABLE slack_integration ADD COLUMN signing_fingerprint TEXT NOT NULL DEFAULT '';
	ALTER TABLE slack_integration ADD COLUMN signing_hint TEXT NOT NULL DEFAULT '';
	`,
	// v24: site-scoped backend services and one unified log stream. Browser
	// logs keep their recording link; service logs instead carry a service and
	// environment. The explicit site_id lets both kinds share filtering,
	// retention, search and presentation without inventing recording sessions.
	`
	CREATE TABLE IF NOT EXISTS services (
		id                 INTEGER PRIMARY KEY,
		site_id            INTEGER NOT NULL REFERENCES sites(id) ON DELETE CASCADE,
		name               TEXT    NOT NULL,
		key_hash           TEXT    NOT NULL UNIQUE,
		key_prefix         TEXT    NOT NULL,
		key_suffix         TEXT    NOT NULL,
		inherit_severities INTEGER NOT NULL DEFAULT 1,
		severities         TEXT    NOT NULL DEFAULT '["error"]',
		created_at         INTEGER NOT NULL,
		last_used_at       INTEGER NOT NULL DEFAULT 0,
		revoked_at         INTEGER NOT NULL DEFAULT 0,
		UNIQUE (site_id, name)
	);
	CREATE INDEX IF NOT EXISTS idx_services_site ON services(site_id, created_at DESC);

	CREATE TABLE logs_v24 (
		id           INTEGER PRIMARY KEY,
		site_id      INTEGER NOT NULL REFERENCES sites(id) ON DELETE CASCADE,
		session_id   TEXT REFERENCES sessions(id) ON DELETE CASCADE,
		service_id   INTEGER REFERENCES services(id) ON DELETE SET NULL,
		client_seq   INTEGER,
		timestamp_ms INTEGER NOT NULL,
		severity     TEXT    NOT NULL CHECK (severity IN ('debug', 'info', 'warn', 'error')),
		message      TEXT    NOT NULL,
		extra        TEXT    NOT NULL DEFAULT '',
		environment  TEXT    NOT NULL DEFAULT '',
		url          TEXT    NOT NULL DEFAULT '',
		created_at   INTEGER NOT NULL,
		CHECK (session_id IS NOT NULL OR service_id IS NOT NULL)
	);
	INSERT INTO logs_v24 (id, site_id, session_id, client_seq, timestamp_ms, severity, message, url, created_at)
		SELECT l.id, se.site_id, l.session_id, l.client_seq, l.timestamp_ms, l.severity, l.message, l.url, l.created_at
		FROM logs l JOIN sessions se ON se.id = l.session_id;
	DROP TABLE logs;
	ALTER TABLE logs_v24 RENAME TO logs;
	CREATE UNIQUE INDEX idx_logs_session_seq ON logs(session_id, client_seq) WHERE session_id IS NOT NULL;
	CREATE INDEX idx_logs_session_time ON logs(session_id, timestamp_ms);
	CREATE INDEX idx_logs_site_time ON logs(site_id, timestamp_ms DESC);
	CREATE INDEX idx_logs_service_env_time ON logs(service_id, environment, timestamp_ms DESC);
	CREATE INDEX idx_logs_severity_time ON logs(severity, created_at DESC);
	`,
	// v25: Slack log alerts match a list of rules instead of one pattern. The
	// existing single pattern becomes the first rule; a blank one meant "every
	// log" and stays an empty list, which still means that. logs_match_mode
	// and logs_match_value keep mirroring the first rule for older builds.
	`
	ALTER TABLE site_slack_integration ADD COLUMN logs_match_rules TEXT NOT NULL DEFAULT '[]';
	UPDATE site_slack_integration
		SET logs_match_rules = json_array(json_object('mode', logs_match_mode, 'value', logs_match_value))
		WHERE logs_match_value != '';
	`,
	// v26: attribute reads to a visitor the same way likes and comments are,
	// so the dashboard can list who saw an announcement, not only how many.
	`
	ALTER TABLE announcement_reads ADD COLUMN user_id TEXT NOT NULL DEFAULT '';
	`,
	// v27: saved Analyze reports. Only the definition is stored; results are
	// recalculated on demand. source and site_id duplicate the JSON definition
	// so the library can filter cheaply and a deleted site takes its reports
	// with it (site_id NULL means All sites). A deleted user takes theirs too.
	`
	CREATE TABLE IF NOT EXISTS analyze_reports (
		id              INTEGER PRIMARY KEY,
		owner_user_id   INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
		name            TEXT    NOT NULL,
		description     TEXT    NOT NULL DEFAULT '',
		visibility      TEXT    NOT NULL CHECK (visibility IN ('team', 'private')),
		source          TEXT    NOT NULL CHECK (source IN ('event', 'log')),
		site_id         INTEGER REFERENCES sites(id) ON DELETE CASCADE,
		definition      TEXT    NOT NULL,
		created_at      INTEGER NOT NULL,
		updated_at      INTEGER NOT NULL
	);
	CREATE INDEX IF NOT EXISTS idx_analyze_reports_owner_updated
		ON analyze_reports(owner_user_id, updated_at DESC);
	CREATE INDEX IF NOT EXISTS idx_analyze_reports_visibility_updated
		ON analyze_reports(visibility, updated_at DESC);
	CREATE INDEX IF NOT EXISTS idx_analyze_reports_site_updated
		ON analyze_reports(site_id, updated_at DESC);
	CREATE INDEX IF NOT EXISTS idx_custom_events_report
		ON custom_events(name, track_id, ts, session_id);
	`,
	// v28: desired/runtime state for the optional FTS5 session search index.
	// The large virtual table and its synchronization triggers are created by
	// the background worker, never by this startup migration.
	`
	CREATE TABLE IF NOT EXISTS session_search_state (
		id                    INTEGER PRIMARY KEY CHECK (id = 1),
		enabled               INTEGER NOT NULL DEFAULT 0,
		state                 TEXT    NOT NULL DEFAULT 'off'
			CHECK (state IN ('off', 'building', 'ready', 'dropping')),
		reason                TEXT    NOT NULL DEFAULT '',
		cutoff_pages          INTEGER NOT NULL DEFAULT 0,
		cutoff_events         INTEGER NOT NULL DEFAULT 0,
		cutoff_logs           INTEGER NOT NULL DEFAULT 0,
		cutoff_session_rowid  INTEGER NOT NULL DEFAULT 0,
		next_session_rowid    INTEGER NOT NULL DEFAULT 0,
		sessions_done         INTEGER NOT NULL DEFAULT 0,
		sessions_total        INTEGER NOT NULL DEFAULT 0,
		overflowed            INTEGER NOT NULL DEFAULT 0,
		overflow_session_rowid INTEGER NOT NULL DEFAULT 0,
		drop_bytes_start      INTEGER NOT NULL DEFAULT 0,
		started_at            INTEGER NOT NULL DEFAULT 0,
		reason_at             INTEGER NOT NULL DEFAULT 0,
		error                 TEXT    NOT NULL DEFAULT ''
	);
	INSERT OR IGNORE INTO session_search_state (id) VALUES (1);
	`,
	// v29: site-scoped feedback campaigns and delivery lifecycle. Campaign
	// definitions live in rows rather than the site config JSON so contextual
	// SDK prompts can be addressed by a stable key and recurrence can be
	// enforced atomically across tabs and devices.
	`
	CREATE TABLE IF NOT EXISTS feedback_campaigns (
		id            INTEGER PRIMARY KEY,
		site_id       INTEGER NOT NULL REFERENCES sites(id) ON DELETE CASCADE,
		campaign_key  TEXT    NOT NULL,
		name          TEXT    NOT NULL,
		question      TEXT    NOT NULL,
		answer_type   TEXT    NOT NULL CHECK (answer_type IN ('sentiment','stars','scale_10')),
		allow_comment INTEGER NOT NULL DEFAULT 1,
		recurrence    TEXT    NOT NULL DEFAULT 'every_occurrence'
			CHECK (recurrence IN ('every_occurrence','daily','weekly')),
		placement     TEXT    NOT NULL DEFAULT 'explicit' CHECK (placement IN ('widget','explicit')),
		enabled       INTEGER NOT NULL DEFAULT 1,
		is_default    INTEGER NOT NULL DEFAULT 0,
		created_at    INTEGER NOT NULL,
		updated_at    INTEGER NOT NULL,
		UNIQUE (site_id, campaign_key)
	);
	CREATE UNIQUE INDEX idx_feedback_campaign_default
		ON feedback_campaigns(site_id) WHERE is_default = 1;
	CREATE INDEX idx_feedback_campaign_site ON feedback_campaigns(site_id, created_at);

	CREATE TABLE IF NOT EXISTS feedback_deliveries (
		id            INTEGER PRIMARY KEY,
		site_id       INTEGER NOT NULL REFERENCES sites(id) ON DELETE CASCADE,
		campaign_id   INTEGER NOT NULL REFERENCES feedback_campaigns(id) ON DELETE CASCADE,
		token_hash    TEXT    NOT NULL UNIQUE,
		session_id    TEXT    NOT NULL DEFAULT '',
		visitor_key   TEXT    NOT NULL DEFAULT '',
		user_id       TEXT    NOT NULL DEFAULT '',
		occurrence_id TEXT    NOT NULL DEFAULT '',
		status        TEXT    NOT NULL DEFAULT 'reserved'
			CHECK (status IN ('reserved','shown','answered','dismissed','skipped','expired')),
		campaign_snapshot TEXT NOT NULL,
		shown_at      INTEGER NOT NULL DEFAULT 0,
		completed_at  INTEGER NOT NULL DEFAULT 0,
		created_at    INTEGER NOT NULL
	);
	CREATE INDEX idx_feedback_delivery_user
		ON feedback_deliveries(campaign_id, user_id, shown_at DESC);
	CREATE INDEX idx_feedback_delivery_visitor
		ON feedback_deliveries(campaign_id, visitor_key, shown_at DESC);
	CREATE UNIQUE INDEX idx_feedback_delivery_occurrence_user
		ON feedback_deliveries(campaign_id, user_id, occurrence_id)
		WHERE user_id != '' AND occurrence_id != '';
	CREATE UNIQUE INDEX idx_feedback_delivery_occurrence_visitor
		ON feedback_deliveries(campaign_id, visitor_key, occurrence_id)
		WHERE user_id = '' AND visitor_key != '' AND occurrence_id != '';

	ALTER TABLE feedback ADD COLUMN campaign_id INTEGER REFERENCES feedback_campaigns(id) ON DELETE SET NULL;
	ALTER TABLE feedback ADD COLUMN delivery_id INTEGER REFERENCES feedback_deliveries(id) ON DELETE SET NULL;
	ALTER TABLE feedback ADD COLUMN campaign_snapshot TEXT NOT NULL DEFAULT '';
	CREATE INDEX idx_feedback_campaign ON feedback(campaign_id, created_at DESC);

	INSERT INTO feedback_campaigns (
		site_id, campaign_key, name, question, answer_type, allow_comment,
		recurrence, placement, enabled, is_default, created_at, updated_at
	)
	SELECT id, 'default', 'General feedback',
		COALESCE(NULLIF(json_extract(NULLIF(config, ''), '$.survey_title'), ''), 'How was your experience?'),
		CASE json_extract(NULLIF(config, ''), '$.survey_type')
			WHEN 'nps' THEN 'scale_10'
			ELSE 'stars'
		END,
		1, 'every_occurrence', 'widget',
		COALESCE(json_extract(NULLIF(config, ''), '$.feedback_enabled'), 1),
		1, created_at, created_at
	FROM sites;
	`,
	// v30: session cards count the same action sources as the replay sidebar.
	// These partial indexes keep the per-session ticket/feedback counts cheap.
	`
	CREATE INDEX IF NOT EXISTS idx_tickets_session
		ON tickets(session_id) WHERE session_id IS NOT NULL AND session_id != '';
	CREATE INDEX IF NOT EXISTS idx_feedback_session
		ON feedback(session_id) WHERE session_id IS NOT NULL AND session_id != '';
	`,
	// v31: recordings are marked viewed per dashboard user. Keeping this on the
	// server makes the state consistent across browsers without making one
	// teammate's viewing history affect another's.
	`
	CREATE TABLE IF NOT EXISTS session_views (
		user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
		session_id TEXT    NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
		viewed_at  INTEGER NOT NULL,
		PRIMARY KEY (user_id, session_id)
	);
	CREATE INDEX IF NOT EXISTS idx_session_views_session
		ON session_views(session_id);
	`,
	// v32: images uploaded into announcement bodies. Addressed by a random key
	// rather than the row id so a draft's images cannot be enumerated, and
	// kept apart from announcements because one image may be reused across
	// several posts; unreferenced rows are collected by
	// DeleteOrphanAnnouncementImages. small/medium are downscaled copies made
	// at upload (NULL when the original is already that narrow, or a GIF).
	`
	CREATE TABLE IF NOT EXISTS announcement_images (
		id         INTEGER PRIMARY KEY,
		key        TEXT    NOT NULL UNIQUE,
		site_id    INTEGER NOT NULL REFERENCES sites(id) ON DELETE CASCADE,
		mime       TEXT    NOT NULL,
		bytes      BLOB    NOT NULL,
		small      BLOB,
		medium     BLOB,
		width      INTEGER NOT NULL,
		height     INTEGER NOT NULL,
		created_at INTEGER NOT NULL
	);
	CREATE INDEX IF NOT EXISTS idx_announcement_images_site
		ON announcement_images(site_id, created_at);
	`,
	// v33: a service key may opt in to browser logs (CORS on /api/logs/ingest).
	// Every existing key stays server-only until an admin turns it on.
	`
	ALTER TABLE services ADD COLUMN browser_logs INTEGER NOT NULL DEFAULT 0;
	ALTER TABLE services ADD COLUMN browser_origins TEXT NOT NULL DEFAULT '[]';
	`,
	// v34: when and from where each dashboard user was last active, for the
	// admin Team list. One row per device and country; never what they viewed.
	// Separate from auth_sessions so signing out does not erase it.
	`
	CREATE TABLE IF NOT EXISTS user_activity (
		user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
		browser    TEXT    NOT NULL,
		os         TEXT    NOT NULL,
		device     TEXT    NOT NULL,
		country    TEXT    NOT NULL DEFAULT '',
		first_seen INTEGER NOT NULL,
		last_seen  INTEGER NOT NULL,
		PRIMARY KEY (user_id, browser, os, device, country)
	);
	`,
	// v35: connection secrets never double as dashboard sessions.
	`
    CREATE TABLE ai_grants (
        id TEXT PRIMARY KEY,
        user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
        name TEXT NOT NULL, scopes TEXT NOT NULL,
        issuer TEXT NOT NULL, client TEXT NOT NULL,
        redirect TEXT NOT NULL, challenge TEXT NOT NULL,
        code_hash TEXT UNIQUE, access_hash TEXT UNIQUE, refresh_hash TEXT UNIQUE,
        created INTEGER NOT NULL, expires INTEGER NOT NULL, access_until INTEGER NOT NULL
    );
    CREATE INDEX ai_owner ON ai_grants(user_id);
    CREATE TABLE ai_spent_refresh (
        hash TEXT PRIMARY KEY,
        grant_id TEXT NOT NULL REFERENCES ai_grants(id) ON DELETE CASCADE
    );
    CREATE INDEX ai_spent_owner ON ai_spent_refresh(grant_id);
    CREATE TABLE ai_sites (
        grant_id TEXT NOT NULL REFERENCES ai_grants(id) ON DELETE CASCADE,
        site_id INTEGER NOT NULL REFERENCES sites(id) ON DELETE CASCADE,
        PRIMARY KEY(grant_id,site_id)
    );
    CREATE TABLE ai_calls (
        id INTEGER PRIMARY KEY,
        grant_id TEXT NOT NULL REFERENCES ai_grants(id) ON DELETE CASCADE,
        tool TEXT NOT NULL, site_id INTEGER NOT NULL, called INTEGER NOT NULL
    );
    CREATE INDEX ai_history ON ai_calls(grant_id,id DESC);
    CREATE TRIGGER ai_identity_change AFTER UPDATE OF password_hash, role ON users
    BEGIN DELETE FROM ai_grants WHERE user_id=OLD.id; END;
    `,
	// v36: no row preserves the pre-upgrade environment default. An empty
	// origin explicitly pauses access, including after a restart.
	`
	CREATE TABLE IF NOT EXISTS ai_settings (
		id INTEGER PRIMARY KEY CHECK (id=1),
		origin TEXT NOT NULL
	);
	`,
	// v37: derived click and popup evidence. No recording is opened during
	// migration. Invalidating a session also invalidates an in-flight build.
	`
	CREATE TABLE IF NOT EXISTS ai_replay_state (
		session_id TEXT PRIMARY KEY REFERENCES sessions(id) ON DELETE CASCADE,
		status TEXT NOT NULL,
		generation TEXT NOT NULL
	);
	CREATE TABLE IF NOT EXISTS ai_replay_events (
		session_id TEXT NOT NULL REFERENCES ai_replay_state(session_id) ON DELETE CASCADE,
		ordinal INTEGER NOT NULL,
		timestamp_ms INTEGER NOT NULL,
		kind TEXT NOT NULL,
		url TEXT NOT NULL,
		element TEXT NOT NULL,
		label TEXT NOT NULL,
		x INTEGER NOT NULL,
		y INTEGER NOT NULL,
		node_id INTEGER NOT NULL,
		PRIMARY KEY (session_id,ordinal)
	) WITHOUT ROWID;
	CREATE TRIGGER IF NOT EXISTS ai_replay_chunk_add AFTER INSERT ON chunks
	BEGIN DELETE FROM ai_replay_state WHERE session_id=NEW.session_id; END;
	CREATE TRIGGER IF NOT EXISTS ai_replay_chunk_change AFTER UPDATE OF data,seq,session_id ON chunks
	BEGIN DELETE FROM ai_replay_state WHERE session_id IN (OLD.session_id,NEW.session_id); END;
	CREATE TRIGGER IF NOT EXISTS ai_replay_chunk_remove AFTER DELETE ON chunks
	BEGIN DELETE FROM ai_replay_state WHERE session_id=OLD.session_id; END;
	`,
}

const sessionSearchMigrationVersion = 28

func (s *Store) migrate() error {
	if _, err := s.DB.Exec(`CREATE TABLE IF NOT EXISTS schema_version (version INTEGER NOT NULL)`); err != nil {
		return err
	}
	var version int
	row := s.DB.QueryRow(`SELECT COALESCE(MAX(version), 0) FROM schema_version`)
	if err := row.Scan(&version); err != nil {
		return err
	}
	versionBeforeMigration := version
	for v := version; v < len(migrations); v++ {
		if _, err := s.DB.Exec(migrations[v]); err != nil {
			return fmt.Errorf("migration %d: %w", v+1, err)
		}
		if _, err := s.DB.Exec(`INSERT INTO schema_version (version) VALUES (?)`, v+1); err != nil {
			return err
		}
	}
	// The index is a good default for a brand-new installation, but an upgrade
	// must not unexpectedly consume disk or background I/O. The migration itself
	// defaults to off so an interrupted upgrade also fails safe; only a database
	// created from version zero is opted in before the worker starts. Databases
	// that already had v28 keep the operator's saved preference on later upgrades.
	if versionBeforeMigration < sessionSearchMigrationVersion {
		enabled := versionBeforeMigration == 0
		if _, err := s.DB.Exec(`UPDATE session_search_state SET enabled = ? WHERE id = 1`, enabled); err != nil {
			return fmt.Errorf("set initial session search preference: %w", err)
		}
	}
	return nil
}

// Counts returns the top-line row counts shown on the system health endpoint.
func (s *Store) Counts() (sites, sessions, feedback int64, err error) {
	err = s.DB.QueryRow(`SELECT
		(SELECT COUNT(*) FROM sites),
		(SELECT COUNT(*) FROM sessions),
		(SELECT COUNT(*) FROM feedback)`).Scan(&sites, &sessions, &feedback)
	return
}

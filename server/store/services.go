package store

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/url"
	"strings"
	"time"
)

const (
	MaxServiceNameLength = 100
	// MaxServiceBrowserOrigins caps the explicit browser allow-list per service.
	MaxServiceBrowserOrigins = 20
	maxBrowserOriginLength   = 255
)

type Service struct {
	ID                int64    `json:"id"`
	SiteID            int64    `json:"site_id"`
	Name              string   `json:"name"`
	KeyHint           string   `json:"key_hint"`
	InheritSeverities bool     `json:"inherit_severities"`
	Severities        []string `json:"severities"`
	// BrowserLogs lets web pages send logs with this key (CORS). Off by default:
	// keys are server credentials unless an admin opts the service in.
	BrowserLogs bool `json:"browser_logs"`
	// BrowserOrigins lists the origins allowed to send browser logs. Empty
	// means the site's registered URL origin.
	BrowserOrigins []string `json:"browser_origins"`
	CreatedAt      int64    `json:"created_at"`
	LastUsedAt     int64    `json:"last_used_at"`
	RevokedAt      int64    `json:"revoked_at"`
}

func newServiceKey() string { return "tux_svc_" + newKey(24) }

func hashServiceKey(key string) string {
	sum := sha256.Sum256([]byte(key))
	return hex.EncodeToString(sum[:])
}

func serviceKeyHint(prefix, suffix string) string {
	if len(prefix) > 8 {
		prefix = prefix[:8]
	}
	if len(suffix) > 4 {
		suffix = suffix[len(suffix)-4:]
	}
	return prefix + "…" + suffix
}

func normalizeServiceName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" || len([]rune(name)) > MaxServiceNameLength {
		return "", errors.New("service name must be 1-100 characters")
	}
	return name, nil
}

// normalizeLogSeverities validates a severity selection (known levels, no
// repeats) and returns it in canonical order. Shared by service log levels
// and Slack log match rules.
func normalizeLogSeverities(values []string) ([]string, error) {
	if !ValidLogSeverities(values) {
		return nil, errors.New("invalid severities")
	}
	selected := make(map[string]bool, len(values))
	for _, value := range values {
		selected[value] = true
	}
	ordered := make([]string, 0, len(values))
	for _, severity := range allLogSeverities {
		if selected[severity] {
			ordered = append(ordered, severity)
		}
	}
	return ordered, nil
}

// ServiceBrowserLogs is the browser-log opt-in for one service key.
type ServiceBrowserLogs struct {
	Enabled bool
	Origins []string
}

// browserOrigin reduces an http(s) URL or origin to its canonical
// "scheme://host[:port]" form, or "" when it is not one.
func browserOrigin(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return ""
	}
	return strings.ToLower(u.Scheme + "://" + u.Host)
}

// normalizeBrowserOrigins validates an origin allow-list: each entry must be
// an http(s) origin with no path, query or fragment. Returns canonical,
// de-duplicated origins in input order.
func normalizeBrowserOrigins(values []string) ([]string, error) {
	origins := make([]string, 0, len(values))
	seen := make(map[string]bool, len(values))
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}
		u, err := url.Parse(value)
		if err != nil || len(value) > maxBrowserOriginLength || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") ||
			(u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" || u.User != nil {
			return nil, errors.New("invalid browser origin " + value + ": use scheme and host only, e.g. https://app.example.com")
		}
		origin := browserOrigin(value)
		if !seen[origin] {
			seen[origin] = true
			origins = append(origins, origin)
		}
	}
	if len(origins) > MaxServiceBrowserOrigins {
		return nil, errors.New("invalid browser origins: at most 20 allowed")
	}
	return origins, nil
}

func scanService(row interface{ Scan(...any) error }) (Service, error) {
	var service Service
	var prefix, suffix, rawSeverities, rawOrigins string
	var inherit, browserLogs int
	err := row.Scan(&service.ID, &service.SiteID, &service.Name, &prefix, &suffix,
		&inherit, &rawSeverities, &browserLogs, &rawOrigins, &service.CreatedAt, &service.LastUsedAt, &service.RevokedAt)
	if err != nil {
		return service, err
	}
	service.KeyHint = serviceKeyHint(prefix, suffix)
	service.InheritSeverities = inherit != 0
	if err := json.Unmarshal([]byte(rawSeverities), &service.Severities); err != nil {
		service.Severities = []string{LogSeverityError}
	}
	service.BrowserLogs = browserLogs != 0
	if err := json.Unmarshal([]byte(rawOrigins), &service.BrowserOrigins); err != nil || service.BrowserOrigins == nil {
		service.BrowserOrigins = []string{}
	}
	return service, nil
}

const serviceColumns = `id, site_id, name, key_prefix, key_suffix, inherit_severities,
	severities, browser_logs, browser_origins, created_at, last_used_at, revoked_at`

func (s *Store) ListServices(siteID int64) ([]Service, error) {
	rows, err := s.DB.Query(`SELECT `+serviceColumns+` FROM services WHERE site_id = ? ORDER BY created_at DESC, id DESC`, siteID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	services := []Service{}
	for rows.Next() {
		service, err := scanService(rows)
		if err != nil {
			return nil, err
		}
		services = append(services, service)
	}
	return services, rows.Err()
}

// CreateService creates a server-only service: browser logs stay off.
func (s *Store) CreateService(siteID int64, name string) (Service, string, error) {
	return s.CreateServiceWithBrowserLogs(siteID, name, ServiceBrowserLogs{})
}

// CreateServiceWithBrowserLogs creates a service whose key may also be
// browser-ready from the start.
func (s *Store) CreateServiceWithBrowserLogs(siteID int64, name string, browser ServiceBrowserLogs) (Service, string, error) {
	name, err := normalizeServiceName(name)
	if err != nil {
		return Service{}, "", err
	}
	origins, err := normalizeBrowserOrigins(browser.Origins)
	if err != nil {
		return Service{}, "", err
	}
	rawOrigins, _ := json.Marshal(origins)
	key := newServiceKey()
	now := time.Now().Unix()
	var exists int
	if err := s.DB.QueryRow(`SELECT 1 FROM sites WHERE id = ?`, siteID).Scan(&exists); err != nil {
		return Service{}, "", err
	}
	severities, _ := json.Marshal([]string{LogSeverityError})
	res, err := s.DB.Exec(`INSERT INTO services
		(site_id, name, key_hash, key_prefix, key_suffix, inherit_severities, severities, browser_logs, browser_origins, created_at)
		VALUES (?, ?, ?, ?, ?, 1, ?, ?, ?, ?)`, siteID, name, hashServiceKey(key), key[:8], key[len(key)-4:], string(severities),
		boolToInt(browser.Enabled), string(rawOrigins), now)
	if err != nil {
		return Service{}, "", err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return Service{}, "", err
	}
	service, err := scanService(s.DB.QueryRow(`SELECT `+serviceColumns+` FROM services WHERE id = ?`, id))
	return service, key, err
}

// UpdateService saves a service's settings. A nil browser leaves the
// browser-log opt-in untouched, so older dashboards cannot reset it.
func (s *Store) UpdateService(siteID, serviceID int64, name string, inherit bool, severities []string, browser *ServiceBrowserLogs) (Service, error) {
	var err error
	name, err = normalizeServiceName(name)
	if err != nil {
		return Service{}, err
	}
	severities, err = normalizeLogSeverities(severities)
	if err != nil {
		return Service{}, err
	}
	raw, _ := json.Marshal(severities)
	var res sql.Result
	if browser == nil {
		res, err = s.DB.Exec(`UPDATE services SET name = ?, inherit_severities = ?, severities = ?
		WHERE id = ? AND site_id = ?`, name, inherit, string(raw), serviceID, siteID)
	} else {
		origins, originErr := normalizeBrowserOrigins(browser.Origins)
		if originErr != nil {
			return Service{}, originErr
		}
		rawOrigins, _ := json.Marshal(origins)
		res, err = s.DB.Exec(`UPDATE services SET name = ?, inherit_severities = ?, severities = ?, browser_logs = ?, browser_origins = ?
		WHERE id = ? AND site_id = ?`, name, inherit, string(raw), boolToInt(browser.Enabled), string(rawOrigins), serviceID, siteID)
	}
	if err != nil {
		return Service{}, err
	}
	if count, _ := res.RowsAffected(); count == 0 {
		return Service{}, sql.ErrNoRows
	}
	return scanService(s.DB.QueryRow(`SELECT `+serviceColumns+` FROM services WHERE id = ?`, serviceID))
}

func (s *Store) GetService(siteID, serviceID int64) (Service, error) {
	return scanService(s.DB.QueryRow(`SELECT `+serviceColumns+` FROM services WHERE id = ? AND site_id = ?`, serviceID, siteID))
}

func (s *Store) RotateServiceKey(siteID, serviceID int64) (Service, string, error) {
	key := newServiceKey()
	res, err := s.DB.Exec(`UPDATE services SET key_hash = ?, key_prefix = ?, key_suffix = ?, revoked_at = 0, last_used_at = 0
		WHERE id = ? AND site_id = ?`, hashServiceKey(key), key[:8], key[len(key)-4:], serviceID, siteID)
	if err != nil {
		return Service{}, "", err
	}
	if count, _ := res.RowsAffected(); count == 0 {
		return Service{}, "", sql.ErrNoRows
	}
	service, err := scanService(s.DB.QueryRow(`SELECT `+serviceColumns+` FROM services WHERE id = ?`, serviceID))
	return service, key, err
}

func (s *Store) RevokeServiceKey(siteID, serviceID int64) error {
	res, err := s.DB.Exec(`UPDATE services SET revoked_at = ? WHERE id = ? AND site_id = ? AND revoked_at = 0`, time.Now().Unix(), serviceID, siteID)
	if err != nil {
		return err
	}
	if count, _ := res.RowsAffected(); count == 0 {
		return sql.ErrNoRows
	}
	return nil
}

// ServiceForKey authenticates one active service key and returns the site's
// current log severities so inheritance always reflects the latest settings.
func (s *Store) ServiceForKey(key string) (Service, []string, bool, error) {
	key = strings.TrimSpace(key)
	if key == "" {
		return Service{}, nil, false, nil
	}
	service, err := scanService(s.DB.QueryRow(`SELECT `+serviceColumns+` FROM services
		WHERE key_hash = ? AND revoked_at = 0`, hashServiceKey(key)))
	if err == sql.ErrNoRows {
		return Service{}, nil, false, nil
	}
	if err != nil {
		return Service{}, nil, false, err
	}
	var config string
	if err := s.DB.QueryRow(`SELECT config FROM sites WHERE id = ?`, service.SiteID).Scan(&config); err != nil {
		return Service{}, nil, false, err
	}
	allowed := service.Severities
	if service.InheritSeverities {
		allowed = ParseSiteSettings(config).Logs.Severities
	}
	if _, err := s.DB.Exec(`UPDATE services SET last_used_at = ? WHERE id = ?`, time.Now().Unix(), service.ID); err != nil {
		return Service{}, nil, false, err
	}
	return service, allowed, true, nil
}

// ServiceAllowsBrowserOrigin reports whether a page at origin may send logs
// with this service's key: the service must be opted in, and the origin must
// be on its allow-list (or, with an empty list, match the site's URL).
func (s *Store) ServiceAllowsBrowserOrigin(service Service, origin string) (bool, error) {
	origin = browserOrigin(origin)
	if !service.BrowserLogs || service.RevokedAt != 0 || origin == "" {
		return false, nil
	}
	if len(service.BrowserOrigins) > 0 {
		for _, allowed := range service.BrowserOrigins {
			if allowed == origin {
				return true, nil
			}
		}
		return false, nil
	}
	var siteURL string
	if err := s.DB.QueryRow(`SELECT url FROM sites WHERE id = ?`, service.SiteID).Scan(&siteURL); err != nil {
		if err == sql.ErrNoRows {
			return false, nil
		}
		return false, err
	}
	return browserOrigin(siteURL) == origin, nil
}

// BrowserLogOriginAllowed answers a CORS preflight, which carries no key: it
// is true when any active, opted-in service accepts browser logs from origin.
// The key itself is checked again on the real request.
func (s *Store) BrowserLogOriginAllowed(origin string) (bool, error) {
	if browserOrigin(origin) == "" {
		return false, nil
	}
	rows, err := s.DB.Query(`SELECT ` + serviceColumns + ` FROM services WHERE browser_logs = 1 AND revoked_at = 0`)
	if err != nil {
		return false, err
	}
	var services []Service
	for rows.Next() {
		service, err := scanService(rows)
		if err != nil {
			rows.Close()
			return false, err
		}
		services = append(services, service)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return false, err
	}
	for _, service := range services {
		allowed, err := s.ServiceAllowsBrowserOrigin(service, origin)
		if err != nil {
			return false, err
		}
		if allowed {
			return true, nil
		}
	}
	return false, nil
}

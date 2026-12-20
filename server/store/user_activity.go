package store

import "time"

// UserDevice is one browser/device/country combination a dashboard user has
// signed in from. Deliberately coarse: no pages, no raw IP and no user-agent
// string, matching what TraceUX stores about recorded visitors.
type UserDevice struct {
	Browser   string `json:"browser"`
	OS        string `json:"os"`
	Device    string `json:"device"`
	Country   string `json:"country"`
	FirstSeen int64  `json:"first_seen"`
	LastSeen  int64  `json:"last_seen"`
}

// UserWithActivity is a team member as admins see them: the account plus when
// and from where it was last used. LastSeen is 0 for an account with no
// recorded activity; Devices is ordered most recent first.
type UserWithActivity struct {
	User
	LastSeen int64        `json:"last_seen"`
	Devices  []UserDevice `json:"devices"`
}

// RecordUserActivity notes that a user was active from a device at the given
// time. One row per combination, so the table stays small however often the
// dashboard is used.
func (s *Store) RecordUserActivity(userID int64, browser, osName, device, country string, at time.Time) error {
	_, err := s.DB.Exec(`INSERT INTO user_activity (user_id, browser, os, device, country, first_seen, last_seen)
		VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (user_id, browser, os, device, country)
		DO UPDATE SET last_seen = MAX(last_seen, excluded.last_seen)`,
		userID, browser, osName, device, country, at.Unix(), at.Unix())
	return err
}

// ListUsersWithActivity returns every user with the devices they have used.
func (s *Store) ListUsersWithActivity() ([]UserWithActivity, error) {
	users, err := s.ListUsers()
	if err != nil {
		return nil, err
	}
	out := make([]UserWithActivity, len(users))
	byID := make(map[int64]*UserWithActivity, len(users))
	for i, u := range users {
		out[i] = UserWithActivity{User: u, Devices: []UserDevice{}}
		byID[u.ID] = &out[i]
	}

	rows, err := s.readDB.Query(`SELECT user_id, browser, os, device, country, first_seen, last_seen
		FROM user_activity ORDER BY last_seen DESC, first_seen DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var userID int64
		var d UserDevice
		if err := rows.Scan(&userID, &d.Browser, &d.OS, &d.Device, &d.Country, &d.FirstSeen, &d.LastSeen); err != nil {
			return nil, err
		}
		u := byID[userID]
		if u == nil {
			continue
		}
		u.Devices = append(u.Devices, d)
		u.LastSeen = max(u.LastSeen, d.LastSeen)
	}
	return out, rows.Err()
}

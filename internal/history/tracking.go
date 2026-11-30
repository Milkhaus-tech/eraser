package history

import (
	"database/sql"
	"fmt"
	"strings"
	"time"
)

// This file holds the state that has to survive between monthly runs so nothing is
// silently forgotten: where each people-search site stands, which broker addresses
// bounce, and which report items have been shown before.

func (s *Store) migrateTracking() error {
	_, err := s.db.Exec(`
	CREATE TABLE IF NOT EXISTS people_search_status (
		site_id TEXT PRIMARY KEY,
		site_name TEXT NOT NULL,
		state TEXT NOT NULL,
		listing_url TEXT,
		reason TEXT,
		checked_at DATETIME,
		listed_at DATETIME,
		requested_at DATETIME,
		removed_at DATETIME,
		updated_at DATETIME
	);

	CREATE TABLE IF NOT EXISTS people_search_events (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		site_id TEXT NOT NULL,
		event TEXT NOT NULL,
		detail TEXT,
		created_at DATETIME NOT NULL
	);
	CREATE INDEX IF NOT EXISTS idx_pse_site ON people_search_events(site_id);

	CREATE TABLE IF NOT EXISTS bounced_addresses (
		address TEXT PRIMARY KEY,
		broker_id TEXT,
		first_seen DATETIME NOT NULL,
		last_seen DATETIME NOT NULL,
		count INTEGER NOT NULL DEFAULT 1
	);

	CREATE TABLE IF NOT EXISTS report_items (
		item_key TEXT PRIMARY KEY,
		first_reported DATETIME NOT NULL,
		last_reported DATETIME NOT NULL,
		resolved_at DATETIME
	);
	`)
	if err != nil {
		return fmt.Errorf("failed to migrate tracking tables: %w", err)
	}
	return nil
}

// SiteStatus is where one people-search site stands.
type SiteStatus struct {
	SiteID      string
	SiteName    string
	State       string
	ListingURL  string
	Reason      string
	CheckedAt   time.Time
	ListedAt    time.Time
	RequestedAt time.Time
	RemovedAt   time.Time
	UpdatedAt   time.Time
}

// GetSiteStatuses returns every site's status, keyed by site id.
func (s *Store) GetSiteStatuses() (map[string]SiteStatus, error) {
	rows, err := s.db.Query(`SELECT site_id, site_name, state, COALESCE(listing_url,''), COALESCE(reason,''),
		checked_at, listed_at, requested_at, removed_at, updated_at FROM people_search_status`)
	if err != nil {
		return nil, fmt.Errorf("failed to read people-search status: %w", err)
	}
	defer rows.Close()
	out := make(map[string]SiteStatus)
	for rows.Next() {
		var st SiteStatus
		var checked, listed, requested, removed, updated sql.NullString
		if err := rows.Scan(&st.SiteID, &st.SiteName, &st.State, &st.ListingURL, &st.Reason,
			&checked, &listed, &requested, &removed, &updated); err != nil {
			return nil, fmt.Errorf("failed to scan people-search status: %w", err)
		}
		st.CheckedAt, st.ListedAt = parseStoredTime(checked.String), parseStoredTime(listed.String)
		st.RequestedAt, st.RemovedAt = parseStoredTime(requested.String), parseStoredTime(removed.String)
		st.UpdatedAt = parseStoredTime(updated.String)
		out[st.SiteID] = st
	}
	return out, rows.Err()
}

// GetSiteStatus returns one site's status, or nil if it has none yet.
func (s *Store) GetSiteStatus(siteID string) (*SiteStatus, error) {
	all, err := s.GetSiteStatuses()
	if err != nil {
		return nil, err
	}
	if st, ok := all[siteID]; ok {
		return &st, nil
	}
	return nil, nil
}

// PutSiteStatus saves a site's status and logs the change as an event.
func (s *Store) PutSiteStatus(st SiteStatus, event, detail string) error {
	now := time.Now().UTC()
	st.UpdatedAt = now
	tx, err := s.db.Begin()
	if err != nil {
		return fmt.Errorf("failed to begin status update: %w", err)
	}
	defer tx.Rollback()
	_, err = tx.Exec(`INSERT INTO people_search_status
		(site_id, site_name, state, listing_url, reason, checked_at, listed_at, requested_at, removed_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(site_id) DO UPDATE SET site_name=excluded.site_name, state=excluded.state,
			listing_url=excluded.listing_url, reason=excluded.reason, checked_at=excluded.checked_at,
			listed_at=excluded.listed_at, requested_at=excluded.requested_at,
			removed_at=excluded.removed_at, updated_at=excluded.updated_at`,
		st.SiteID, st.SiteName, st.State, st.ListingURL, st.Reason,
		nullTime(st.CheckedAt), nullTime(st.ListedAt), nullTime(st.RequestedAt), nullTime(st.RemovedAt), now)
	if err != nil {
		return fmt.Errorf("failed to save people-search status: %w", err)
	}
	if event != "" {
		if _, err := tx.Exec(`INSERT INTO people_search_events (site_id, event, detail, created_at) VALUES (?, ?, ?, ?)`,
			st.SiteID, event, detail, now); err != nil {
			return fmt.Errorf("failed to log people-search event: %w", err)
		}
	}
	return tx.Commit()
}

func nullTime(t time.Time) any {
	if t.IsZero() {
		return nil
	}
	return t.UTC()
}

// RecordBounce notes that mail to address was refused. Bounced addresses are skipped by
// the email run, so a dead mailbox no longer counts as a request that was sent.
func (s *Store) RecordBounce(address, brokerID string, seen time.Time) error {
	address = strings.ToLower(strings.TrimSpace(address))
	if address == "" {
		return nil
	}
	_, err := s.db.Exec(`INSERT INTO bounced_addresses (address, broker_id, first_seen, last_seen, count)
		VALUES (?, ?, ?, ?, 1)
		ON CONFLICT(address) DO UPDATE SET last_seen = MAX(last_seen, excluded.last_seen),
			count = count + 1, broker_id = COALESCE(NULLIF(excluded.broker_id, ''), broker_id)`,
		address, brokerID, seen.UTC(), seen.UTC())
	if err != nil {
		return fmt.Errorf("failed to record bounce: %w", err)
	}
	return nil
}

// BouncedAddresses returns every address that has bounced, lower-cased.
func (s *Store) BouncedAddresses() (map[string]bool, error) {
	rows, err := s.db.Query(`SELECT address FROM bounced_addresses`)
	if err != nil {
		return nil, fmt.Errorf("failed to read bounced addresses: %w", err)
	}
	defer rows.Close()
	out := make(map[string]bool)
	for rows.Next() {
		var a string
		if err := rows.Scan(&a); err != nil {
			return nil, err
		}
		out[a] = true
	}
	return out, rows.Err()
}

// ClearBounce forgets a bounce, e.g. after the broker list gets a corrected address.
func (s *Store) ClearBounce(address string) error {
	_, err := s.db.Exec(`DELETE FROM bounced_addresses WHERE address = ?`, strings.ToLower(strings.TrimSpace(address)))
	return err
}

// NoteReported records that the report showed these items now, and returns which of them
// had never been shown before. Items stay in the report every month until resolved.
func (s *Store) NoteReported(keys []string, now time.Time) (fresh map[string]bool, err error) {
	fresh = make(map[string]bool)
	tx, err := s.db.Begin()
	if err != nil {
		return nil, fmt.Errorf("failed to begin report update: %w", err)
	}
	defer tx.Rollback()
	for _, k := range keys {
		var dummy string
		err := tx.QueryRow(`SELECT item_key FROM report_items WHERE item_key = ? AND resolved_at IS NULL`, k).Scan(&dummy)
		if err == sql.ErrNoRows {
			fresh[k] = true
		} else if err != nil {
			return nil, fmt.Errorf("failed to read report item: %w", err)
		}
		if _, err := tx.Exec(`INSERT INTO report_items (item_key, first_reported, last_reported) VALUES (?, ?, ?)
			ON CONFLICT(item_key) DO UPDATE SET last_reported = excluded.last_reported,
				first_reported = CASE WHEN resolved_at IS NULL THEN first_reported ELSE excluded.first_reported END,
				resolved_at = NULL`, k, now.UTC(), now.UTC()); err != nil {
			return nil, fmt.Errorf("failed to note report item: %w", err)
		}
	}
	// Anything shown before but not now has been dealt with; if it ever comes back it is
	// news again.
	current := make(map[string]bool, len(keys))
	for _, k := range keys {
		current[k] = true
	}
	rows, err := tx.Query(`SELECT item_key FROM report_items WHERE resolved_at IS NULL`)
	if err != nil {
		return nil, fmt.Errorf("failed to read report items: %w", err)
	}
	var gone []string
	for rows.Next() {
		var k string
		if err := rows.Scan(&k); err != nil {
			rows.Close()
			return nil, err
		}
		if !current[k] {
			gone = append(gone, k)
		}
	}
	rows.Close()
	for _, k := range gone {
		if _, err := tx.Exec(`UPDATE report_items SET resolved_at = ? WHERE item_key = ?`, now.UTC(), k); err != nil {
			return nil, fmt.Errorf("failed to close report item: %w", err)
		}
	}
	return fresh, tx.Commit()
}

// PeekFresh reports which keys have never been shown, without recording anything.
func (s *Store) PeekFresh(keys []string) (map[string]bool, error) {
	fresh := make(map[string]bool)
	for _, k := range keys {
		var dummy string
		err := s.db.QueryRow(`SELECT item_key FROM report_items WHERE item_key = ? AND resolved_at IS NULL`, k).Scan(&dummy)
		if err == sql.ErrNoRows {
			fresh[k] = true
		} else if err != nil {
			return nil, err
		}
	}
	return fresh, nil
}

// ResolveBrokerResponse marks a failed or skipped automated action as dealt with, so it
// leaves the report. Used when the person finishes it by hand.
func (s *Store) ResolveBrokerResponse(id int64) error {
	res, err := s.db.Exec(`UPDATE broker_responses SET action_status = 'resolved', action_at = ?
		WHERE id = ? AND COALESCE(action_status,'pending') IN ('failed', 'skipped', 'reported')`, time.Now(), id)
	if err != nil {
		return fmt.Errorf("failed to resolve item: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("no open item with id %d", id)
	}
	return nil
}

// GetOpenFailedActions returns failed or skipped automated actions that nobody has dealt
// with yet, including ones already shown in an earlier report. An item closes when the
// person resolves it or a later reply from the same broker reports success.
func (s *Store) GetOpenFailedActions(limit int) ([]BrokerResponse, error) {
	all, err := s.getActionResponsesByStatuses("", []string{"failed", "skipped", "reported"}, limit)
	if err != nil {
		return nil, err
	}
	rows, err := s.db.Query(`SELECT broker_id, MAX(created_at) FROM broker_responses
		WHERE response_type = 'success' OR action_status = 'succeeded' GROUP BY broker_id`)
	if err != nil {
		return nil, fmt.Errorf("failed to read later successes: %w", err)
	}
	defer rows.Close()
	succeeded := make(map[string]time.Time)
	for rows.Next() {
		var id string
		var at sql.NullString
		if err := rows.Scan(&id, &at); err != nil {
			return nil, err
		}
		succeeded[id] = parseStoredTime(at.String)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	var open []BrokerResponse
	for _, r := range all {
		if t, ok := succeeded[r.BrokerID]; ok && !t.IsZero() && t.After(r.CreatedAt) {
			continue
		}
		open = append(open, r)
	}
	return open, nil
}

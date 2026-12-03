// SPDX-License-Identifier: AGPL-3.0-or-later

package store

import "context"

// MXDP people and events in update order, for the outreach module (外联): it reads a site's
// synced product users as a data source, page by page from a position (the last row's
// updated_at and id), and so sees new and changed rows without reading everything again.

// MXDPPeopleAfter answers up to limit of the site's people updated after (updatedAt, id), in
// (updated_at, id) order, deleted ones included.
func (s *Store) MXDPPeopleAfter(ctx context.Context, siteID, updatedAt int64, id string, limit int) ([]MXDPPerson, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT id, updated_at, created_at, day, display_name, locale, deleted, reason, data FROM mxdp_people "+
		"WHERE site_id = ? AND (updated_at > ? OR (updated_at = ? AND id > ?)) ORDER BY updated_at, id LIMIT ?", siteID, updatedAt, updatedAt, id, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []MXDPPerson
	for rows.Next() {
		var p MXDPPerson
		var deleted int
		if err := rows.Scan(&p.ID, &p.UpdatedAt, &p.CreatedAt, &p.Day, &p.DisplayName, &p.Locale, &deleted, &p.Reason, &p.Data); err != nil {
			return nil, err
		}
		p.Deleted = deleted == 1
		out = append(out, p)
	}
	return out, rows.Err()
}

// MXDPEventsAfter answers up to limit of the site's events updated after (updatedAt, id), in
// (updated_at, id) order.
func (s *Store) MXDPEventsAfter(ctx context.Context, siteID, updatedAt int64, id string, limit int) ([]MXDPEvent, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT id, person_id, type, occurred_at, updated_at, day, title, data FROM mxdp_events "+
		"WHERE site_id = ? AND (updated_at > ? OR (updated_at = ? AND id > ?)) ORDER BY updated_at, id LIMIT ?", siteID, updatedAt, updatedAt, id, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []MXDPEvent
	for rows.Next() {
		var e MXDPEvent
		if err := rows.Scan(&e.ID, &e.PersonID, &e.Type, &e.OccurredAt, &e.UpdatedAt, &e.Day, &e.Title, &e.Data); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

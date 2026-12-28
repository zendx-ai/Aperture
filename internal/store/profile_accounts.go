package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"aperture/internal/domain"
)

const ProfileAccountDocument = "profile-accounts"

// WalkProfileAccounts reads a consistent snapshot of the linked profiles.
// Unlabelled profiles require no extra reads, even in a large inventory.
func (s *Store) WalkProfileAccounts(ctx context.Context, visit func(domain.Profile, string) error) error {
	rows, err := s.reads.QueryContext(ctx, `
		SELECT p.data, COALESCE(a.secret,'')
		FROM documents a JOIN documents p ON p.kind='profile' AND p.id=a.id
		WHERE a.kind=?`, ProfileAccountDocument)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var data, sealed string
		if err := rows.Scan(&data, &sealed); err != nil {
			return err
		}
		var profile domain.Profile
		if err := json.Unmarshal([]byte(data), &profile); err != nil {
			return err
		}
		if err := visit(profile, sealed); err != nil {
			return err
		}
	}
	return rows.Err()
}

// LastVerifiedExit follows existing session retention, including profile purge.
// A saved proxy keeps its ID across endpoint and credential changes. Only
// accept the revision actually verified at the start of this profile's session.
func (s *Store) LastVerifiedExit(ctx context.Context, profileID, proxyID string) (*domain.LaunchExit, error) {
	var raw string
	err := s.reads.QueryRowContext(ctx, `
		SELECT json_extract(s.data,'$.launchExit') FROM sessions s
		JOIN documents p ON p.kind='proxy' AND p.id=json_extract(s.data,'$.proxyId')
		WHERE s.profile_id=? AND p.id=?
			AND json_extract(s.data,'$.proxyRevision')=json_extract(p.data,'$.revision')
			AND json_type(s.data,'$.launchExit')='object'
		ORDER BY s.rowid DESC LIMIT 1`, profileID, proxyID).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var exit domain.LaunchExit
	if err := json.Unmarshal([]byte(raw), &exit); err != nil {
		return nil, err
	}
	return &exit, nil
}

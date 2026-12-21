package store

import (
	"context"
	"encoding/json"

	"github.com/jackc/pgx/v5"
)

// GetSetting decodes an install-wide setting into v. A missing setting
// leaves v unchanged and returns nil.
func (s *Store) GetSetting(ctx context.Context, key string, v any) error {
	var raw []byte
	err := s.db.QueryRow(ctx, `SELECT value FROM settings WHERE key = $1`, key).Scan(&raw)
	if err == pgx.ErrNoRows {
		return nil
	} else if err != nil {
		return err
	}
	return json.Unmarshal(raw, v)
}

// PutSetting stores an install-wide setting.
func (s *Store) PutSetting(ctx context.Context, key string, v any) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(ctx, `INSERT INTO settings (key, value) VALUES ($1, $2)
		ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value, updated_at = now()`, key, raw)
	return err
}

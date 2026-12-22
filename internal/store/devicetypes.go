package store

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/K0I05/signalsmesh/internal/ingest"
	"github.com/K0I05/signalsmesh/internal/model"
)

const typeCols = `id::text, workspace_id::text, name, description, spec, created_at, updated_at`

func scanType(r pgx.Row) (model.DeviceType, error) {
	var t model.DeviceType
	var spec []byte
	if err := r.Scan(&t.ID, &t.WorkspaceID, &t.Name, &t.Description, &spec, &t.CreatedAt, &t.UpdatedAt); err != nil {
		return t, mapErr(err)
	}
	return t, json.Unmarshal(spec, &t.Spec)
}

// CreateDeviceType inserts a device type.
func (s *Store) CreateDeviceType(ctx context.Context, t model.DeviceType) (model.DeviceType, error) {
	spec, _ := json.Marshal(t.Spec)
	return scanType(s.db.QueryRow(ctx, `
		INSERT INTO device_types (workspace_id, name, description, spec) VALUES ($1, $2, $3, $4)
		RETURNING `+typeCols, t.WorkspaceID, t.Name, t.Description, spec))
}

// UpdateDeviceType replaces a device type's name, description and spec.
func (s *Store) UpdateDeviceType(ctx context.Context, t model.DeviceType) (model.DeviceType, error) {
	spec, _ := json.Marshal(t.Spec)
	return scanType(s.db.QueryRow(ctx, `
		UPDATE device_types SET name = $2, description = $3, spec = $4, updated_at = now() WHERE id::text = $1
		RETURNING `+typeCols, t.ID, t.Name, t.Description, spec))
}

// GetDeviceType returns one device type.
func (s *Store) GetDeviceType(ctx context.Context, id string) (model.DeviceType, error) {
	return scanType(s.db.QueryRow(ctx, `SELECT `+typeCols+` FROM device_types WHERE id::text = $1`, id))
}

// DeviceTypes lists the device types of the given workspaces.
func (s *Store) DeviceTypes(ctx context.Context, workspaceIDs ...string) ([]model.DeviceType, error) {
	rows, err := s.db.Query(ctx, `SELECT `+typeCols+` FROM device_types WHERE workspace_id::text = ANY($1) ORDER BY name`, workspaceIDs)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (model.DeviceType, error) { return scanType(r) })
}

// DeleteDeviceType removes a type no device uses; ErrConflict otherwise.
func (s *Store) DeleteDeviceType(ctx context.Context, id string) error {
	tag, err := s.db.Exec(ctx, `DELETE FROM device_types WHERE id::text = $1`, id)
	if err != nil {
		var e = mapErr(err)
		if e == ErrNotFound { // foreign key: devices still use it
			return ErrConflict
		}
		return e
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// InvalidError reports data that breaks a rule, such as a strict device type.
type InvalidError struct{ Msg string }

func (e *InvalidError) Error() string { return e.Msg }

// Ingest checks samples against the device's type, if any, and stores them.
func (s *Store) Ingest(ctx context.Context, d model.Resource, ts time.Time, values map[string]any) error {
	return s.IngestMany(ctx, d, []ingest.Sample{{TS: ts, Values: values}})
}

// IngestMany checks every sample against the device's type, then stores
// them all in one round trip. Nothing is stored if any sample is invalid.
func (s *Store) IngestMany(ctx context.Context, d model.Resource, samples []ingest.Sample) error {
	if d.DeviceTypeID != nil {
		t, err := s.GetDeviceType(ctx, *d.DeviceTypeID)
		if err != nil {
			return err
		}
		for i, sm := range samples {
			if err := t.Spec.CheckValues(sm.Values); err != nil {
				if len(samples) > 1 {
					return &InvalidError{Msg: fmt.Sprintf("sample %d: %v", i+1, err)}
				}
				return &InvalidError{Msg: err.Error()}
			}
		}
	}
	// Device data counts toward the owner's daily quota; the write is
	// rolled back if it would pass it.
	top, limit, err := s.pointsLimit(ctx, d.OwnerWorkspace)
	if err != nil {
		return err
	}
	n := 0
	for _, sm := range samples {
		n += len(sm.Values)
	}
	batch := sampleBatch(ctx, d.ID, samples)
	err = pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		if err := tx.SendBatch(ctx, batch).Close(); err != nil {
			return err
		}
		return meterPoints(ctx, tx, top, limit, n)
	})
	if err == nil {
		s.touch(ChangeData, d.ID)
	}
	return err
}

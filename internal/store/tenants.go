package store

import (
	"context"
	"slices"

	"github.com/jackc/pgx/v5"

	"github.com/K0I05/signalsmesh/internal/building"
)

// Tenant is who rents a part of a building.
type Tenant struct {
	ID         string `json:"id"`
	BuildingID string `json:"-"`
	building.Tenant
	Workspace string `json:"workspace,omitempty"` // the name of theirs
}

const tenantCols = `SELECT t.id::text, t.resource_id::text, t.name, t.place, t.area, t.starts::text, coalesce(t.ends::text, ''), t.meters, coalesce(t.workspace_id::text, ''), coalesce(w.name, '')
	FROM building_tenants t LEFT JOIN workspaces w ON w.id = t.workspace_id `

func (s *Store) tenants(ctx context.Context, where string, args ...any) ([]Tenant, error) {
	rows, err := s.db.Query(ctx, tenantCols+where+` ORDER BY t.ends IS NOT NULL, t.name, t.starts, t.id`, args...)
	if err != nil {
		return nil, mapErr(err)
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Tenant, error) {
		var t Tenant
		return t, r.Scan(&t.ID, &t.BuildingID, &t.Name, &t.Place, &t.Area, &t.Starts, &t.Ends, &t.Meters, &t.WorkspaceID, &t.Workspace)
	})
}

// Tenants returns those of a building, also those of the past.
func (s *Store) Tenants(ctx context.Context, buildingID string) ([]Tenant, error) {
	return s.tenants(ctx, `WHERE t.resource_id = $1::uuid`, uid(buildingID))
}

// Tenancies returns what the people of some workspaces rent.
func (s *Store) Tenancies(ctx context.Context, workspaces []string) ([]Tenant, error) {
	return s.tenants(ctx, `WHERE t.workspace_id = ANY($1::uuid[])`, uids(workspaces))
}

// TenantOf returns one tenant.
func (s *Store) TenantOf(ctx context.Context, id string) (Tenant, error) {
	list, err := s.tenants(ctx, `WHERE t.id = $1::uuid`, uid(id))
	if err == nil && len(list) == 0 {
		err = ErrNotFound
	}
	if err != nil {
		return Tenant{}, err
	}
	return list[0], nil
}

// SaveTenant adds a tenant, or changes the one with the ID. check gets the
// other tenants of the building, and can refuse. The past is then worked out
// again; what other meters counted is forgotten.
func (s *Store) SaveTenant(ctx context.Context, buildingID, id string, t building.Tenant, check func(others []Tenant) error) (string, error) {
	err := s.InTx(ctx, func(tx *Store) error {
		if err := tx.lockTargets(ctx, []string{buildingID}, "FOR NO KEY UPDATE"); err != nil {
			return err
		}
		others, err := tx.Tenants(ctx, buildingID)
		if err != nil {
			return err
		}
		i := slices.IndexFunc(others, func(o Tenant) bool { return o.ID == id })
		var was *Tenant
		if i >= 0 {
			x := others[i]
			was, others = &x, slices.Delete(others, i, i+1)
		} else if id != "" {
			return ErrNotFound
		}
		if err := check(others); err != nil {
			return err
		}
		args := []any{uid(buildingID), t.Name, t.Place, t.Area, t.Starts, t.Ends, t.Meters, t.WorkspaceID}
		if was == nil {
			err = tx.db.QueryRow(ctx, `INSERT INTO building_tenants (resource_id, name, place, area, starts, ends, meters, workspace_id)
				VALUES ($1::uuid, $2, $3, $4, $5::text::date, nullif($6::text, '')::date, $7, nullif($8::text, '')::uuid) RETURNING id::text`, args...).Scan(&id)
		} else {
			_, err = tx.db.Exec(ctx, `UPDATE building_tenants SET name = $2, place = $3, area = $4, starts = $5::text::date, ends = nullif($6::text, '')::date, meters = $7,
				workspace_id = nullif($8::text, '')::uuid WHERE resource_id = $1::uuid AND id = $9::uuid`, append(args, uid(id))...)
		}
		if err != nil {
			return mapErr(err)
		}
		same := was != nil && slices.Equal(was.Meters, t.Meters)
		if same && was.Starts == t.Starts && was.Ends == t.Ends {
			return nil
		}
		// Nobody may see the days of the tenant before.
		if _, err := tx.db.Exec(ctx, `DELETE FROM tenant_days WHERE tenant_id = $1::uuid AND (NOT $2 OR day < $3::text::date OR day > nullif($4::text, '')::date)`, uid(id), same, t.Starts, t.Ends); err != nil {
			return mapErr(err)
		}
		_, err = tx.db.Exec(ctx, `UPDATE buildings SET due = 'epoch', filled = NULL WHERE resource_id = $1::uuid`, uid(buildingID))
		return mapErr(err)
	})
	return id, err
}

// DeleteTenant removes a tenant with its days.
func (s *Store) DeleteTenant(ctx context.Context, buildingID, id string) error {
	return s.oneFloor(ctx, `DELETE FROM building_tenants WHERE resource_id::text = $1 AND id::text = $2`, buildingID, id)
}

// setTenantDays keeps some days of the tenants of a building. Days on which
// one is no longer a tenant, because that was changed meanwhile, are left out.
func (s *Store) setTenantDays(ctx context.Context, buildingID string, tenants map[string][]building.DayUse) error {
	for id, days := range tenants {
		for _, d := range days {
			if _, err := s.db.Exec(ctx, `INSERT INTO tenant_days AS b (tenant_id, day, open, known, fuels, outside)
				SELECT t.id, $3::text::date, $4, $5, $6, $7 FROM building_tenants t WHERE t.id = $1::uuid AND t.resource_id = $2::uuid
					AND $3::text::date >= t.starts AND (t.ends IS NULL OR $3::text::date <= t.ends)
				ON CONFLICT (tenant_id, day) DO UPDATE SET open = EXCLUDED.open, known = EXCLUDED.known, fuels = EXCLUDED.fuels, outside = EXCLUDED.outside`,
				uid(id), uid(buildingID), d.Day, d.Open, d.Known, d.Fuels, d.Outside); err != nil {
				return mapErr(err)
			}
		}
	}
	return nil
}

// TenantHistory returns the days of tenants from one on, the oldest first.
func (s *Store) TenantHistory(ctx context.Context, ids []string, from string) (map[string][]building.DayUse, error) {
	rows, err := s.db.Query(ctx, `SELECT d.tenant_id::text, d.day::text, d.open, d.known, d.fuels, d.outside FROM tenant_days d JOIN building_tenants t ON t.id = d.tenant_id
		WHERE d.tenant_id = ANY($1::uuid[]) AND d.day >= $2::text::date AND d.day >= t.starts AND (t.ends IS NULL OR d.day <= t.ends) ORDER BY d.day`, uids(ids), from)
	if err != nil {
		return nil, mapErr(err)
	}
	defer rows.Close()
	out := map[string][]building.DayUse{}
	for rows.Next() {
		var id string
		var d building.DayUse
		if err := rows.Scan(&id, &d.Day, &d.Open, &d.Known, &d.Fuels, &d.Outside); err != nil {
			return nil, err
		}
		out[id] = append(out[id], d)
	}
	return out, rows.Err()
}

// NamesWithin returns the names of those of some resources that belong to a
// workspace or one inside it.
func (s *Store) NamesWithin(ctx context.Context, workspace string, ids []string) (map[string]string, error) {
	out := map[string]string{}
	if len(ids) == 0 {
		return out, nil
	}
	below, err := s.Descendants(ctx, workspace)
	if err != nil {
		return nil, err
	}
	all, err := s.Resources(ctx, ids)
	for id, d := range all {
		if slices.Contains(below, d.OwnerWorkspace) {
			out[id] = d.Name
		}
	}
	return out, err
}

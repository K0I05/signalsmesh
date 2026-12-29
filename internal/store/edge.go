package store

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/K0I05/signalsmesh/internal/model"
)

// EdgeNode is an edge node whose devices are set up in the app.
type EdgeNode struct {
	ID          string          `json:"id"`
	Name        string          `json:"name"`
	WorkspaceID string          `json:"workspaceId"`
	SeenAt      *time.Time      `json:"seenAt,omitempty"`
	Report      json.RawMessage `json:"report,omitempty"`
	Revision    string          `json:"revision"` // of what it should use
	Devices     int             `json:"devices"`
	FileRev     string          `json:"-"`
}

// EdgeDevice is a device that an edge node reads.
type EdgeDevice struct {
	ID          string          `json:"id"`
	DeviceName  string          `json:"deviceName"`
	WorkspaceID string          `json:"workspaceId"`
	NodeID      string          `json:"nodeId"`
	Section     string          `json:"section"`
	Name        string          `json:"name"`
	Spec        json.RawMessage `json:"spec,omitempty"`
	Sealed      string          `json:"-"`
	FileKey     string          `json:"-"`        // of the device of the configuration file it was taken over from
	FromFile    bool            `json:"fromFile"` // if there is one
	Enabled     bool            `json:"enabled"`
	UpdatedBy   string          `json:"updatedBy"`
	UpdatedAt   time.Time       `json:"updatedAt"`
}

// EdgeJob is something that an edge node is asked to do once.
type EdgeJob struct {
	ID        string          `json:"id"`
	NodeID    string          `json:"-"`
	Kind      string          `json:"kind"`
	Section   string          `json:"section,omitempty"`
	Spec      json.RawMessage `json:"-"`
	Sealed    string          `json:"-"`
	FileKey   string          `json:"-"`
	CreatedAt time.Time       `json:"createdAt"`
	Result    json.RawMessage `json:"result,omitempty"`
}

// EdgeJobFor is how long an edge node has for a job. After that nobody waits
// for it any more.
const EdgeJobFor = 90 * time.Second

// Everything that changes what an edge node reads changes this.
const edgeRevision = `(SELECT md5(coalesce(string_agg(d.resource_id::text || extract(epoch FROM d.updated_at)::text || d.enabled::text, ',' ORDER BY d.resource_id), 'none'))
	FROM edge_devices d WHERE d.node_id = n.resource_id)`

const edgeNodeCols = `n.resource_id::text, r.name, r.owner_workspace::text, n.seen_at, n.report, ` + edgeRevision + `,
	(SELECT count(*) FROM edge_devices d WHERE d.node_id = n.resource_id), n.file_revision`

func scanEdgeNode(r pgx.Row) (EdgeNode, error) {
	var n EdgeNode
	var report *[]byte
	err := r.Scan(&n.ID, &n.Name, &n.WorkspaceID, &n.SeenAt, &report, &n.Revision, &n.Devices, &n.FileRev)
	if report != nil {
		n.Report = *report
	}
	return n, mapErr(err)
}

// EdgeNodes lists those of some workspaces.
func (s *Store) EdgeNodes(ctx context.Context, workspaces []string) ([]EdgeNode, error) {
	rows, err := s.db.Query(ctx, `SELECT `+edgeNodeCols+` FROM edge_nodes n JOIN resources r ON r.id = n.resource_id
		WHERE r.owner_workspace = ANY($1::uuid[]) ORDER BY r.name, r.id`, uids(workspaces))
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (EdgeNode, error) { return scanEdgeNode(r) })
}

// GetEdgeNode returns one.
func (s *Store) GetEdgeNode(ctx context.Context, id string) (EdgeNode, error) {
	return scanEdgeNode(s.db.QueryRow(ctx, `SELECT `+edgeNodeCols+` FROM edge_nodes n JOIN resources r ON r.id = n.resource_id
		WHERE n.resource_id = $1::uuid`, uid(id)))
}

// AddEdgeNode lets the devices of an edge node, which is a device itself, be
// set up in the app.
func (s *Store) AddEdgeNode(ctx context.Context, deviceID string) error {
	_, err := s.db.Exec(ctx, `INSERT INTO edge_nodes (resource_id) VALUES ($1::uuid)`, uid(deviceID))
	return mapErr(err)
}

// EdgeNodeSeen notes that an edge node asked, and what it said if it did.
func (s *Store) EdgeNodeSeen(ctx context.Context, id string, at time.Time, report json.RawMessage) error {
	_, err := s.db.Exec(ctx, `UPDATE edge_nodes SET seen_at = $2, report = coalesce($3::jsonb, report)
		WHERE resource_id = $1::uuid AND ($3::jsonb IS NOT NULL OR seen_at IS NULL OR seen_at < $2::timestamptz - interval '10 seconds')`, uid(id), at, nullJSON(report))
	return err
}

func nullJSON(b json.RawMessage) *string {
	if len(b) == 0 {
		return nil
	}
	s := string(b)
	return &s
}

const edgeDeviceCols = `e.resource_id::text, r.name, r.owner_workspace::text, e.node_id::text, e.section, e.name, e.spec, e.sealed, e.enabled, e.updated_by, e.updated_at, e.file_key`

func scanEdgeDevice(r pgx.Row) (EdgeDevice, error) {
	var d EdgeDevice
	var spec []byte
	err := r.Scan(&d.ID, &d.DeviceName, &d.WorkspaceID, &d.NodeID, &d.Section, &d.Name, &spec, &d.Sealed, &d.Enabled, &d.UpdatedBy, &d.UpdatedAt, &d.FileKey)
	d.Spec, d.FromFile = spec, d.FileKey != ""
	return d, mapErr(err)
}

// EdgeDevices lists what an edge node reads.
func (s *Store) EdgeDevices(ctx context.Context, nodeID string) ([]EdgeDevice, error) {
	rows, err := s.db.Query(ctx, `SELECT `+edgeDeviceCols+` FROM edge_devices e JOIN resources r ON r.id = e.resource_id
		WHERE e.node_id = $1::uuid ORDER BY r.name, r.id`, uid(nodeID))
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (EdgeDevice, error) { return scanEdgeDevice(r) })
}

// GetEdgeDevice returns how a device is read by an edge node.
func (s *Store) GetEdgeDevice(ctx context.Context, id string) (EdgeDevice, error) {
	return scanEdgeDevice(s.db.QueryRow(ctx, `SELECT `+edgeDeviceCols+` FROM edge_devices e JOIN resources r ON r.id = e.resource_id
		WHERE e.resource_id = $1::uuid`, uid(id)))
}

// AddEdgeDevice has an edge node read a device. ErrConflict means that one
// does already, or that the name is taken there.
func (s *Store) AddEdgeDevice(ctx context.Context, d EdgeDevice) error {
	_, err := s.db.Exec(ctx, `INSERT INTO edge_devices (resource_id, node_id, section, name, spec, sealed, enabled, updated_by, updated_at, file_key)
		VALUES ($1::uuid, $2::uuid, $3, $4, $5::jsonb, $6, $7, $8, clock_timestamp(), $9)`, uid(d.ID), uid(d.NodeID), d.Section, d.Name, string(d.Spec), d.Sealed, d.Enabled, d.UpdatedBy, d.FileKey)
	return mapErr(err)
}

// UpdateEdgeDevice changes how it is read.
func (s *Store) UpdateEdgeDevice(ctx context.Context, d EdgeDevice) error {
	tag, err := s.db.Exec(ctx, `UPDATE edge_devices SET section = $2, spec = $3::jsonb, sealed = $4, enabled = $5, updated_by = $6, updated_at = clock_timestamp()
		WHERE resource_id = $1::uuid`, uid(d.ID), d.Section, string(d.Spec), d.Sealed, d.Enabled, d.UpdatedBy)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return mapErr(err)
}

// DeleteEdgeDevice ends that an edge node reads a device. The device and its
// history stay.
func (s *Store) DeleteEdgeDevice(ctx context.Context, id string) error {
	tag, err := s.db.Exec(ctx, `DELETE FROM edge_devices WHERE resource_id = $1::uuid`, uid(id))
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return mapErr(err)
}

// AddEdgeJob asks an edge node to do something. Old jobs go.
func (s *Store) AddEdgeJob(ctx context.Context, j *EdgeJob) error {
	if _, err := s.db.Exec(ctx, `DELETE FROM edge_jobs WHERE created_at < now() - interval '1 hour'`); err != nil {
		return err
	}
	err := s.db.QueryRow(ctx, `INSERT INTO edge_jobs (id, node_id, kind, section, spec, sealed, file_key) VALUES ($1::uuid, $2::uuid, $3, $4, $5::jsonb, $6, $7) RETURNING created_at`,
		uid(j.ID), uid(j.NodeID), j.Kind, j.Section, string(j.Spec), j.Sealed, j.FileKey).Scan(&j.CreatedAt)
	return mapErr(err)
}

const edgeJobCols = `id::text, node_id::text, kind, section, spec, sealed, created_at, result, file_key`

func scanEdgeJob(r pgx.Row) (EdgeJob, error) {
	var j EdgeJob
	var spec []byte
	var result *[]byte
	err := r.Scan(&j.ID, &j.NodeID, &j.Kind, &j.Section, &spec, &j.Sealed, &j.CreatedAt, &result, &j.FileKey)
	if j.Spec = spec; result != nil {
		j.Result = *result
	}
	return j, mapErr(err)
}

// EdgeJobs lists what waits for an edge node, oldest first.
func (s *Store) EdgeJobs(ctx context.Context, nodeID string) ([]EdgeJob, error) {
	rows, err := s.db.Query(ctx, `SELECT `+edgeJobCols+` FROM edge_jobs WHERE node_id = $1::uuid AND result IS NULL
		AND created_at > now() - make_interval(secs => $2) ORDER BY created_at LIMIT 20`, uid(nodeID), EdgeJobFor.Seconds())
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (EdgeJob, error) { return scanEdgeJob(r) })
}

// GetEdgeJob returns one of an edge node.
func (s *Store) GetEdgeJob(ctx context.Context, nodeID, id string) (EdgeJob, error) {
	return scanEdgeJob(s.db.QueryRow(ctx, `SELECT `+edgeJobCols+` FROM edge_jobs WHERE node_id = $1::uuid AND id = $2::uuid`, uid(nodeID), uid(id)))
}

// EndEdgeJob keeps what came of a job, once.
func (s *Store) EndEdgeJob(ctx context.Context, nodeID, id string, result json.RawMessage) error {
	_, err := s.db.Exec(ctx, `UPDATE edge_jobs SET result = $3::jsonb, sealed = '' WHERE node_id = $1::uuid AND id = $2::uuid AND result IS NULL`,
		uid(nodeID), uid(id), string(result))
	return mapErr(err)
}

// SignedInDevice resolves what a device signs in with over HTTP: its own
// token, or that of the edge node that reads it, with its ID behind a ~.
func (s *Store) SignedInDevice(ctx context.Context, token string) (model.Resource, error) {
	node, id, ok := strings.Cut(token, "~")
	if !ok {
		return s.DeviceByToken(ctx, token)
	}
	return scanResource(s.db.QueryRow(ctx, `
		SELECT r.id::text, r.kind, r.owner_workspace::text, r.name, r.labels, r.device_type_id::text, r.created_at
		FROM device_credentials c JOIN edge_devices e ON e.node_id = c.resource_id JOIN resources r ON r.id = e.resource_id
		WHERE c.token_hash = $1 AND e.resource_id = $2::uuid`, HashToken(node), uid(id)))
}

// EdgeFileDevice is a device of the configuration file of an edge node.
type EdgeFileDevice struct {
	Section string          `json:"section"`
	Name    string          `json:"name"`
	Key     string          `json:"key"` // the hash of its token, which nobody else gets
	Spec    json.RawMessage `json:"spec"`
	Reason  string          `json:"reason,omitempty"` // why the app can't take it over
	Rules   []string        `json:"rules,omitempty"`  // of the file that use it

	Device *model.Resource `json:"-"` // whose token that is
}

// SetEdgeFile keeps what the configuration file of an edge node has.
func (s *Store) SetEdgeFile(ctx context.Context, id, revision string, file json.RawMessage) error {
	_, err := s.db.Exec(ctx, `UPDATE edge_nodes SET file = $2::jsonb, file_revision = $3 WHERE resource_id = $1::uuid`, uid(id), string(file), revision)
	return mapErr(err)
}

// EdgeFile returns that, with the devices that the tokens in it belong to.
func (s *Store) EdgeFile(ctx context.Context, id string) ([]EdgeFileDevice, error) {
	var b *[]byte
	if err := s.db.QueryRow(ctx, `SELECT file FROM edge_nodes WHERE resource_id = $1::uuid`, uid(id)).Scan(&b); err != nil {
		return nil, mapErr(err)
	}
	var out []EdgeFileDevice
	if b == nil {
		return nil, nil
	} else if err := json.Unmarshal(*b, &out); err != nil {
		return nil, err
	}
	var hashes [][]byte
	for _, f := range out {
		if h, err := hex.DecodeString(f.Key); err == nil {
			hashes = append(hashes, h)
		}
	}
	devices, err := s.devicesByHash(ctx, hashes)
	if err != nil {
		return nil, err
	}
	for i := range out {
		if d, ok := devices[out[i].Key]; ok {
			out[i].Device = &d
		}
	}
	return out, nil
}

func (s *Store) devicesByHash(ctx context.Context, hashes [][]byte) (map[string]model.Resource, error) {
	rows, err := s.db.Query(ctx, `SELECT encode(c.token_hash, 'hex'), r.id::text, r.name, r.owner_workspace::text
		FROM device_credentials c JOIN resources r ON r.id = c.resource_id WHERE c.token_hash = ANY($1)`, hashes)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]model.Resource{}
	for rows.Next() {
		var key string
		d := model.Resource{Kind: model.KindDevice}
		if err := rows.Scan(&key, &d.ID, &d.Name, &d.OwnerWorkspace); err != nil {
			return nil, err
		}
		out[key] = d
	}
	return out, rows.Err()
}

// EdgeFileOf finds the edge node that has a device in its configuration file.
func (s *Store) EdgeFileOf(ctx context.Context, deviceID string) (node string, f EdgeFileDevice, err error) {
	var b []byte
	err = s.db.QueryRow(ctx, `SELECT n.resource_id::text, f FROM device_credentials c
		JOIN edge_nodes n ON n.file @> jsonb_build_array(jsonb_build_object('key', encode(c.token_hash, 'hex')))
		CROSS JOIN LATERAL jsonb_array_elements(n.file) f
		WHERE c.resource_id = $1::uuid AND f->>'key' = encode(c.token_hash, 'hex') ORDER BY n.seen_at DESC NULLS LAST LIMIT 1`, uid(deviceID)).Scan(&node, &b)
	if err != nil {
		return "", f, mapErr(err)
	}
	return node, f, json.Unmarshal(b, &f)
}

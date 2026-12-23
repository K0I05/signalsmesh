package api

import (
	"encoding/csv"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"

	"github.com/K0I05/signalsmesh/internal/model"
	"github.com/K0I05/signalsmesh/internal/store"
)

const maxBulk = 5000

// maxListed is the most devices one answer lists.
const maxListed = 5000

type bulkInput struct {
	// Which devices: those in Workspace (or every workspace you can edit)
	// matching Labels, narrowed to IDs when given. Shared devices are never
	// included: only their owner can change them.
	Workspace string            `json:"workspace,omitempty"`
	Labels    map[string]string `json:"labels,omitempty"`
	IDs       []string          `json:"ids,omitempty"`

	Action       string            `json:"action"` // label, set_type, delete
	AddLabels    map[string]string `json:"addLabels,omitempty"`
	RemoveLabels []string          `json:"removeLabels,omitempty"`
	DeviceTypeID *string           `json:"deviceTypeId,omitempty"` // "" or null clears
	DryRun       bool              `json:"dryRun,omitempty"`
}

type bulkItem struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// bulkDevices changes many devices at once. With dryRun it only lists them.
func (s *Server) bulkDevices(w http.ResponseWriter, r *http.Request, c *caller) {
	ctx := r.Context()
	var in bulkInput
	if !decode(w, r, &in) {
		return
	}
	if len(in.Labels) == 0 && len(in.IDs) == 0 {
		writeError(w, http.StatusBadRequest, "choose devices with labels or ids")
		return
	}
	if msg := validLabels(in.Labels); msg != "" {
		writeError(w, http.StatusBadRequest, msg)
		return
	}
	switch in.Action {
	case "label":
		if len(in.AddLabels) == 0 && len(in.RemoveLabels) == 0 {
			writeError(w, http.StatusBadRequest, "label needs addLabels or removeLabels")
			return
		}
		if msg := validLabels(in.AddLabels); msg != "" {
			writeError(w, http.StatusBadRequest, msg)
			return
		}
	case "set_type", "delete":
	default:
		writeError(w, http.StatusBadRequest, "action must be label, set_type or delete")
		return
	}
	wss, err := s.visibleWorkspaces(ctx, c, in.Workspace)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	wss = slices.DeleteFunc(wss, func(ws string) bool { return !c.can(ws, "editor") })
	if len(wss) == 0 {
		writeError(w, http.StatusForbidden, "you need the editor role on a workspace to change its devices")
		return
	}
	devs, err := s.db.ListDevices(ctx, store.DeviceFilter{Workspaces: wss, Labels: in.Labels})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if len(in.IDs) > 0 {
		devs = slices.DeleteFunc(devs, func(d model.Resource) bool { return !slices.Contains(in.IDs, d.ID) })
	}
	if len(devs) > maxBulk {
		writeError(w, http.StatusBadRequest, "more than 5000 devices match; narrow the selection")
		return
	}
	var typeID *string
	if in.Action == "set_type" && in.DeviceTypeID != nil && *in.DeviceTypeID != "" {
		typeID = in.DeviceTypeID
		for _, ws := range uniqueOwners(devs) {
			if msg, err := s.typeUsableBy(r, c, *typeID, ws); err != nil {
				s.fail(w, r, err)
				return
			} else if msg != "" {
				writeError(w, http.StatusBadRequest, msg)
				return
			}
		}
	}
	items := make([]bulkItem, len(devs))
	ids := make([]string, len(devs))
	for i, d := range devs {
		items[i], ids[i] = bulkItem{ID: d.ID, Name: d.Name}, d.ID
	}
	var changed int64
	if !in.DryRun && len(ids) > 0 {
		switch in.Action {
		case "label":
			changed, err = s.db.BulkLabel(ctx, ids, in.AddLabels, in.RemoveLabels)
		case "set_type":
			changed, err = s.db.BulkSetType(ctx, ids, typeID)
		case "delete":
			changed, err = s.db.BulkDelete(ctx, ids)
		}
		if err != nil {
			s.fail(w, r, err)
			return
		}
		for _, ws := range uniqueOwners(devs) {
			n := 0
			for _, d := range devs {
				if d.OwnerWorkspace == ws {
					n++
				}
			}
			s.audit(r, c, ws, "device.bulk_"+in.Action, "devices", nil, map[string]any{
				"count": n, "addLabels": in.AddLabels, "removeLabels": in.RemoveLabels, "deviceTypeId": typeID,
			})
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"dryRun": in.DryRun, "matched": len(devs), "changed": changed, "items": items})
}

func uniqueOwners(devs []model.Resource) []string {
	var out []string
	for _, d := range devs {
		if !slices.Contains(out, d.OwnerWorkspace) {
			out = append(out, d.OwnerWorkspace)
		}
	}
	return out
}

// importDevices creates devices from CSV: a "name" column, an optional
// "type" column (device type name), and "label:<key>" columns. It answers
// with each new device's access token, shown only this once.
func (s *Server) importDevices(w http.ResponseWriter, r *http.Request, c *caller) {
	ctx := r.Context()
	ws := r.URL.Query().Get("workspace")
	if !c.can(ws, "editor") {
		writeError(w, http.StatusForbidden, "you need the editor role on this workspace (?workspace=ID)")
		return
	}
	dry := r.URL.Query().Get("dryRun") == "true"
	cr := csv.NewReader(http.MaxBytesReader(w, r.Body, 4<<20))
	cr.TrimLeadingSpace = true
	header, err := cr.Read()
	if err != nil {
		writeError(w, http.StatusBadRequest, "CSV needs a header row with a name column")
		return
	}
	nameCol, typeCol := -1, -1
	labelCols := map[int]string{}
	for i, h := range header {
		h = strings.TrimSpace(strings.TrimPrefix(h, "\ufeff"))
		switch {
		case strings.EqualFold(h, "name"):
			nameCol = i
		case strings.EqualFold(h, "type"):
			typeCol = i
		case strings.HasPrefix(strings.ToLower(h), "label:"):
			key := h[len("label:"):]
			if !labelKeyRe(key) {
				writeError(w, http.StatusBadRequest, "bad label column "+h)
				return
			}
			labelCols[i] = key
		default:
			writeError(w, http.StatusBadRequest, "unknown column "+h+" (use name, type, label:<key>)")
			return
		}
	}
	if nameCol < 0 {
		writeError(w, http.StatusBadRequest, "CSV needs a name column")
		return
	}
	types := map[string]string{}
	if typeCol >= 0 {
		ts, err := s.db.DeviceTypes(ctx, c.chain(ws)...)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		for _, t := range ts {
			if _, dup := types[t.Name]; !dup {
				types[t.Name] = t.ID
			}
		}
	}
	existing, err := s.db.ResourcesIn(ctx, []string{ws}, model.KindDevice)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	taken := map[string]bool{}
	for _, d := range existing {
		taken[d.Name] = true
	}
	room, err := s.db.Remaining(ctx, ws, string(model.KindDevice))
	if err != nil {
		s.fail(w, r, err)
		return
	}

	type created struct {
		Line  int    `json:"line"`
		Name  string `json:"name"`
		ID    string `json:"id,omitempty"`
		Token string `json:"token,omitempty"`
	}
	type skipped struct {
		Line   int    `json:"line"`
		Name   string `json:"name"`
		Reason string `json:"reason"`
	}
	out := struct {
		DryRun  bool      `json:"dryRun"`
		Created []created `json:"created"`
		Skipped []skipped `json:"skipped"`
	}{DryRun: dry, Created: []created{}, Skipped: []skipped{}}
	for line := 2; ; line++ {
		rec, err := cr.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			writeError(w, http.StatusBadRequest, "CSV: "+err.Error())
			return
		}
		if len(out.Created)+len(out.Skipped) >= maxBulk {
			writeError(w, http.StatusBadRequest, "at most 5000 rows per import")
			return
		}
		name := strings.TrimSpace(rec[nameCol])
		skip := func(reason string) {
			out.Skipped = append(out.Skipped, skipped{Line: line, Name: name, Reason: reason})
		}
		if name == "" || len(name) > 200 {
			skip("name is required (max 200 characters)")
			continue
		}
		if taken[name] {
			skip("a device with this name already exists")
			continue
		}
		labels := map[string]string{}
		for i, k := range labelCols {
			if v := strings.TrimSpace(rec[i]); v != "" {
				labels[k] = v
			}
		}
		if msg := validLabels(labels); msg != "" {
			skip(msg)
			continue
		}
		var typeID *string
		if typeCol >= 0 {
			if tn := strings.TrimSpace(rec[typeCol]); tn != "" {
				id, ok := types[tn]
				if !ok {
					skip("no device type named " + tn)
					continue
				}
				typeID = &id
			}
		}
		if room == 0 {
			skip("device quota reached")
			continue
		}
		if room > 0 {
			room--
		}
		taken[name] = true
		if dry {
			out.Created = append(out.Created, created{Line: line, Name: name})
			continue
		}
		d, token, err := s.db.CreateDevice(ctx, model.Resource{OwnerWorkspace: ws, Name: name, Labels: labels, DeviceTypeID: typeID})
		if errors.Is(err, store.ErrConflict) {
			skip("a device with this name already exists")
			continue
		} else if err != nil {
			s.fail(w, r, err)
			return
		}
		out.Created = append(out.Created, created{Line: line, Name: name, ID: d.ID, Token: token})
	}
	if !dry && len(out.Created) > 0 {
		s.audit(r, c, ws, "device.import", "devices", nil, map[string]any{"created": len(out.Created), "skipped": len(out.Skipped)})
	}
	writeJSON(w, http.StatusOK, out)
}

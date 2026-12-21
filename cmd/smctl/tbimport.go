package main

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// The importer reads a ThingsBoard server through its public REST API
// (documented at thingsboard.io/docs/reference/rest-api) and writes to
// SignalsMesh through ours. It copies devices (profile and label become
// labels, the profile also becomes a device type), assets, short server
// server and shared attributes (into the attribute store; small server
// values also as attr.<key> labels) and, optionally, telemetry history.

type tbClient struct {
	base  string
	token string
	http  *http.Client
}

func (t *tbClient) do(method, path string, body any, out any) error {
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, t.base+path, rd)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if t.token != "" {
		req.Header.Set("X-Authorization", "Bearer "+t.token)
	}
	res, err := t.http.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	b, err := io.ReadAll(io.LimitReader(res.Body, 256<<20))
	if err != nil {
		return err
	}
	if res.StatusCode >= 300 {
		msg := strings.TrimSpace(string(b))
		var e struct {
			Message string `json:"message"`
		}
		if json.Unmarshal(b, &e) == nil && e.Message != "" {
			msg = e.Message
		}
		return &apiError{Status: res.StatusCode, Msg: "ThingsBoard: " + msg}
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal(b, out)
}

type tbEntity struct {
	ID struct {
		ID string `json:"id"`
	} `json:"id"`
	Name        string `json:"name"`
	Type        string `json:"type"`
	Label       string `json:"label"`
	ProfileName string `json:"deviceProfileName"`
	AssetProf   string `json:"assetProfileName"`
}

func (e tbEntity) profile() string {
	for _, p := range []string{e.ProfileName, e.AssetProf, e.Type} {
		if p != "" {
			return p
		}
	}
	return ""
}

// pages walks a paged list endpoint; fallback is used if the first is missing
// (older servers only have the plain lists).
func (t *tbClient) pages(path, fallback string) ([]tbEntity, error) {
	var all []tbEntity
	for page := 0; page < 10000; page++ {
		var out struct {
			Data    []tbEntity `json:"data"`
			HasNext bool       `json:"hasNext"`
		}
		err := t.do("GET", fmt.Sprintf("%s?pageSize=500&page=%d", path, page), nil, &out)
		var ae *apiError
		if page == 0 && fallback != "" && errors.As(err, &ae) && ae.Status == http.StatusNotFound {
			return t.pages(fallback, "")
		}
		if err != nil {
			return nil, err
		}
		all = append(all, out.Data...)
		if !out.HasNext {
			break
		}
	}
	return all, nil
}

type tbPoint struct {
	TS    int64 `json:"ts"`
	Value any   `json:"value"`
}

// history reads one key's points in [from, to), oldest first, in pages.
func (t *tbClient) history(id, key string, from, to int64, each func([]tbPoint) error) error {
	const limit = 10000
	for from < to {
		q := url.Values{
			"keys": {key}, "startTs": {strconv.FormatInt(from, 10)}, "endTs": {strconv.FormatInt(to, 10)},
			"limit": {strconv.Itoa(limit)}, "agg": {"NONE"}, "orderBy": {"ASC"}, "useStrictDataTypes": {"true"},
		}
		var out map[string][]tbPoint
		if err := t.do("GET", "/api/plugins/telemetry/DEVICE/"+id+"/values/timeseries?"+q.Encode(), nil, &out); err != nil {
			return err
		}
		pts := out[key]
		if len(pts) == 0 {
			return nil
		}
		sort.Slice(pts, func(i, j int) bool { return pts[i].TS < pts[j].TS })
		if err := each(pts); err != nil {
			return err
		}
		if len(pts) < limit {
			return nil
		}
		from = pts[len(pts)-1].TS + 1
	}
	return nil
}

// tbStatusAttrs are connection-status attributes ThingsBoard keeps itself;
// they describe the old server, not the device, so they are not copied.
var tbStatusAttrs = map[string]bool{
	"active": true, "lastActivityTime": true, "lastConnectTime": true,
	"lastDisconnectTime": true, "inactivityAlarmTime": true,
}

var smLabelKey = regexp.MustCompile(`^[A-Za-z0-9_.\-]{1,64}$`)
var smStream = regexp.MustCompile(`^[A-Za-z0-9_.\-]{1,64}$`)

// cleanKey turns a ThingsBoard key into a SignalsMesh stream or label key.
func cleanKey(k string) string {
	var b strings.Builder
	for _, r := range k {
		if r < 128 && (r == '_' || r == '.' || r == '-' || r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z') {
			b.WriteRune(r)
		} else {
			b.WriteRune('_')
		}
	}
	s := b.String()
	if len(s) > 64 {
		s = s[:64]
	}
	return s
}

// tbValue converts ThingsBoard's values (often strings) to numbers and booleans.
func tbValue(v any) any {
	s, ok := v.(string)
	if !ok {
		return v
	}
	if f, err := strconv.ParseFloat(s, 64); err == nil {
		return f
	}
	if b, err := strconv.ParseBool(s); err == nil {
		return b
	}
	return s
}

func runImportTB(c *client, args []string, stdout io.Writer) error {
	fs := newFlags("import-thingsboard")
	tbURL := fs.String("url", "", "ThingsBoard base URL, like https://tb.example.com")
	user := fs.String("username", os.Getenv("TB_USERNAME"), "tenant administrator user (or TB_USERNAME)")
	pass := fs.String("password", "", "password (or TB_PASSWORD)")
	tbToken := fs.String("tb-token", os.Getenv("TB_TOKEN"), "an existing ThingsBoard JWT instead of user and password")
	slug := fs.String("workspace", "", "SignalsMesh workspace slug to import into")
	historyFor := fs.Duration("history", 0, "also copy telemetry from this far back, like 720h (0 skips history)")
	dry := fs.Bool("dry-run", false, "show what would be imported without writing anything")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *pass == "" {
		*pass = os.Getenv("TB_PASSWORD")
	}
	if *tbURL == "" || *slug == "" || (*tbToken == "" && (*user == "" || *pass == "")) {
		return errors.New("import-thingsboard needs --url, --workspace and --username/--password (or --tb-token)")
	}
	tb := &tbClient{base: strings.TrimRight(*tbURL, "/"), token: *tbToken, http: c.http}
	if tb.token == "" {
		var login struct {
			Token string `json:"token"`
		}
		if err := tb.do("POST", "/api/auth/login", map[string]string{"username": *user, "password": *pass}, &login); err != nil {
			return err
		}
		tb.token = login.Token
	}
	ws, err := c.workspaceID(*slug)
	if err != nil {
		return err
	}

	devices, err := tb.pages("/api/tenant/deviceInfos", "/api/tenant/devices")
	if err != nil {
		return fmt.Errorf("listing devices: %w", err)
	}
	assets, err := tb.pages("/api/tenant/assetInfos", "/api/tenant/assets")
	if err != nil {
		return fmt.Errorf("listing assets: %w", err)
	}
	fmt.Fprintf(stdout, "ThingsBoard has %d devices and %d assets.\n", len(devices), len(assets))

	// Per device: telemetry keys (for device types) and short server attributes.
	keys := map[string][]string{}
	attrs := map[string]map[string]string{}
	// fullAttrs keeps server and shared attributes as they are, to copy
	// into the attribute store once devices exist.
	fullAttrs := map[string]map[string]map[string]any{}
	profileKeys := map[string]map[string]bool{}
	for _, d := range devices {
		var ks []string
		if err := tb.do("GET", "/api/plugins/telemetry/DEVICE/"+d.ID.ID+"/keys/timeseries", nil, &ks); err != nil {
			return fmt.Errorf("keys of %s: %w", d.Name, err)
		}
		keys[d.ID.ID] = ks
		p := d.profile()
		if profileKeys[p] == nil {
			profileKeys[p] = map[string]bool{}
		}
		for _, k := range ks {
			if smStream.MatchString(cleanKey(k)) {
				profileKeys[p][cleanKey(k)] = true
			}
		}
		var as []struct {
			Key   string `json:"key"`
			Value any    `json:"value"`
		}
		if err := tb.do("GET", "/api/plugins/telemetry/DEVICE/"+d.ID.ID+"/values/attributes/SERVER_SCOPE", nil, &as); err != nil {
			return fmt.Errorf("attributes of %s: %w", d.Name, err)
		}
		var shared []struct {
			Key   string `json:"key"`
			Value any    `json:"value"`
		}
		if err := tb.do("GET", "/api/plugins/telemetry/DEVICE/"+d.ID.ID+"/values/attributes/SHARED_SCOPE", nil, &shared); err != nil {
			return fmt.Errorf("shared attributes of %s: %w", d.Name, err)
		}
		fullAttrs[d.ID.ID] = map[string]map[string]any{"server": {}, "shared": {}}
		for _, a := range shared {
			if k := cleanKey(a.Key); smStream.MatchString(k) && a.Value != nil {
				fullAttrs[d.ID.ID]["shared"][k] = a.Value
			}
		}
		attrs[d.ID.ID] = map[string]string{}
		for _, a := range as {
			if tbStatusAttrs[a.Key] {
				continue
			}
			if k := cleanKey(a.Key); smStream.MatchString(k) && a.Value != nil {
				fullAttrs[d.ID.ID]["server"][k] = a.Value
			}
			v := fmt.Sprint(a.Value)
			if f, ok := a.Value.(float64); ok {
				v = strconv.FormatFloat(f, 'f', -1, 64)
			}
			if _, isMap := a.Value.(map[string]any); isMap || len(v) > 200 || len("attr."+cleanKey(a.Key)) > 64 {
				continue
			}
			attrs[d.ID.ID]["attr."+cleanKey(a.Key)] = v
		}
	}

	// Device types from profiles, with the streams seen on their devices.
	profiles := make([]string, 0, len(profileKeys))
	for p := range profileKeys {
		if p != "" {
			profiles = append(profiles, p)
		}
	}
	sort.Strings(profiles)
	if *dry {
		fmt.Fprintf(stdout, "Would create %d device type(s): %s\n", len(profiles), strings.Join(profiles, ", "))
	} else {
		for _, p := range profiles {
			var streams []map[string]string
			for k := range profileKeys[p] {
				streams = append(streams, map[string]string{"name": k, "type": "number"})
			}
			sort.Slice(streams, func(i, j int) bool { return streams[i]["name"] < streams[j]["name"] })
			body, _ := json.Marshal(map[string]any{"name": p, "description": "Imported from a ThingsBoard device profile", "spec": map[string]any{"streams": nonNilSlice(streams), "strict": false}})
			_, err := c.call("POST", "/api/v1/workspaces/"+ws+"/device-types", "", bytes.NewReader(body), "application/json")
			var ae *apiError
			if err != nil && !(errors.As(err, &ae) && ae.Status == http.StatusConflict) {
				return fmt.Errorf("device type %s: %w", p, err)
			}
		}
	}

	// Devices through the CSV import, which returns their tokens.
	labelKeys := map[string]bool{"tb.profile": true, "tb.label": true}
	for _, a := range attrs {
		for k := range a {
			labelKeys[k] = true
		}
	}
	cols := make([]string, 0, len(labelKeys))
	for k := range labelKeys {
		if smLabelKey.MatchString(k) {
			cols = append(cols, k)
		}
	}
	sort.Strings(cols)
	var buf bytes.Buffer
	w := csv.NewWriter(&buf)
	header := []string{"name", "type"}
	for _, k := range cols {
		header = append(header, "label:"+k)
	}
	_ = w.Write(header)
	byName := map[string]tbEntity{}
	for _, d := range devices {
		byName[d.Name] = d
		typ := d.profile()
		if *dry {
			typ = "" // types are not created in a dry run
		}
		row := []string{d.Name, typ}
		for _, k := range cols {
			v := attrs[d.ID.ID][k]
			switch k {
			case "tb.profile":
				v = d.profile()
			case "tb.label":
				v = d.Label
			}
			row = append(row, v)
		}
		_ = w.Write(row)
	}
	w.Flush()
	path := "/api/v1/devices/import?workspace=" + ws
	if *dry {
		path += "&dryRun=true"
	}
	b, err := c.call("POST", path, "", &buf, "text/csv")
	if err != nil {
		return fmt.Errorf("creating devices: %w", err)
	}
	var imp struct {
		Created []struct{ Name, Token string }
		Skipped []struct {
			Name, Reason string
		}
	}
	if err := json.Unmarshal(b, &imp); err != nil {
		return err
	}
	verb := "Created"
	if *dry {
		verb = "Would create"
	}
	fmt.Fprintf(stdout, "%s %d device(s); skipped %d.\n", verb, len(imp.Created), len(imp.Skipped))
	for _, s := range imp.Skipped {
		fmt.Fprintf(stdout, "  skipped %s: %s\n", s.Name, s.Reason)
	}

	// Attributes: server and shared ones go into the attribute store (small
	// server values also stay labels, for smart groups).
	copied := 0
	for _, cr := range imp.Created {
		if *dry {
			break
		}
		d := byName[cr.Name]
		b, err := c.call("GET", "/api/v1/device/whoami", "Device "+cr.Token, nil, "")
		if err != nil {
			return fmt.Errorf("device %s: %w", cr.Name, err)
		}
		var who struct{ ID string }
		if err := json.Unmarshal(b, &who); err != nil {
			return err
		}
		for _, scope := range []string{"server", "shared"} {
			vals := fullAttrs[d.ID.ID][scope]
			if len(vals) == 0 {
				continue
			}
			body, _ := json.Marshal(vals)
			if _, err := c.call("PUT", "/api/v1/resources/"+who.ID+"/attributes/"+scope, "", bytes.NewReader(body), "application/json"); err != nil {
				return fmt.Errorf("attributes of %s: %w", cr.Name, err)
			}
			copied += len(vals)
		}
	}
	if !*dry {
		fmt.Fprintf(stdout, "Copied %d attribute(s).\n", copied)
	}

	// Assets.
	made := 0
	for _, a := range assets {
		if *dry {
			made++
			continue
		}
		labels := map[string]string{}
		if p := a.profile(); p != "" {
			labels["tb.profile"] = p
		}
		body, _ := json.Marshal(map[string]any{"workspaceId": ws, "name": a.Name, "labels": labels})
		_, err := c.call("POST", "/api/v1/assets", "", bytes.NewReader(body), "application/json")
		var ae *apiError
		if errors.As(err, &ae) && ae.Status == http.StatusConflict {
			continue
		} else if err != nil {
			return fmt.Errorf("asset %s: %w", a.Name, err)
		}
		made++
	}
	fmt.Fprintf(stdout, "%s %d asset(s).\n", verb, made)

	if *historyFor <= 0 || *dry {
		if *historyFor > 0 {
			fmt.Fprintln(stdout, "History is copied only without --dry-run.")
		}
		return nil
	}
	to := time.Now().UnixMilli()
	from := time.Now().Add(-*historyFor).UnixMilli()
	total := 0
	for _, cr := range imp.Created {
		d := byName[cr.Name]
		n := 0
		for _, k := range keys[d.ID.ID] {
			stream := cleanKey(k)
			if !smStream.MatchString(stream) {
				continue
			}
			err := tb.history(d.ID.ID, k, from, to, func(pts []tbPoint) error {
				batch := make([]map[string]any, 0, len(pts))
				for _, p := range pts {
					batch = append(batch, map[string]any{"ts": p.TS, "values": map[string]any{stream: tbValue(p.Value)}})
				}
				body, _ := json.Marshal(batch)
				if _, err := c.call("POST", "/api/v1/ingest", "Device "+cr.Token, bytes.NewReader(body), "application/json"); err != nil {
					return err
				}
				n += len(pts)
				return nil
			})
			if err != nil {
				return fmt.Errorf("history of %s/%s: %w", d.Name, k, err)
			}
		}
		total += n
		fmt.Fprintf(stdout, "  %s: %d point(s)\n", d.Name, n)
	}
	fmt.Fprintf(stdout, "Copied %d point(s) of history. Devices that already existed were skipped; their new tokens are not needed.\n", total)
	fmt.Fprintln(stdout, "Point each device at SignalsMesh with its new token (see the Devices page, or rotate tokens there).")
	return nil
}

func nonNilSlice[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}

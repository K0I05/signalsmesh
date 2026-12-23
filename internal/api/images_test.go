package api

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"io"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"net/url"
	"testing"
	"time"
)

// photo is a JPEG in a shade, so pictures differ.
func photo(shade uint8) []byte {
	m := image.NewGray(image.Rect(0, 0, 640, 480))
	for i := range m.Pix {
		m.Pix[i] = shade
	}
	m.Set(0, 0, color.Gray{255 - shade})
	var b bytes.Buffer
	jpeg.Encode(&b, m, nil)
	return b.Bytes()
}

// send sends body as it is and returns the answer's status, headers and body.
func (c client) send(method, path, kind string, body []byte) (int, http.Header, []byte) {
	c.t.Helper()
	req, _ := http.NewRequest(method, c.base+path, bytes.NewReader(body))
	if c.auth != "" {
		req.Header.Set("Authorization", c.auth)
	}
	if kind != "" {
		req.Header.Set("Content-Type", kind)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return res.StatusCode, res.Header, b
}

// shoot has a device send a picture taken at ts.
func (e *env) shoot(token string, ts time.Time, shade uint8) {
	e.t.Helper()
	code, _, b := e.as("Device "+token).send("POST", "/api/v1/device/images?ts="+url.QueryEscape(ts.Format(time.RFC3339Nano)), "image/jpeg", photo(shade))
	if code != 201 {
		e.t.Fatalf("picture refused: %d %s", code, b)
	}
}

func TestCameraImages(t *testing.T) {
	e := newEnv(t, "api_images")
	ws := e.workspace("Site", "site")
	cam, token := e.device(ws, "gate", map[string]string{"kind": "camera"}, "")
	other, _ := e.device(ws, "shed", nil, "")
	now := time.Now().UTC()
	base := "/api/v1/devices/" + cam + "/images"

	// Every way a camera can send one.
	e.shoot(token, now.Add(-3*time.Hour), 10)
	e.shoot(token, now.Add(-2*time.Hour), 20)
	e.shoot(token, now.Add(-2*time.Hour), 20) // sent again: stored once
	req, _ := http.NewRequest("PUT", e.srv.URL+"/api/v1/device/images", bytes.NewReader(photo(30)))
	req.SetBasicAuth("camera", token)
	if res, err := http.DefaultClient.Do(req); err != nil || res.StatusCode != 201 {
		t.Fatalf("basic sign-in: %v %v", res, err)
	}
	var form bytes.Buffer
	mw := multipart.NewWriter(&form)
	mw.WriteField("camera", "gate")
	part, _ := mw.CreatePart(textproto.MIMEHeader{"Content-Disposition": {`form-data; name="f"; filename="a.jpg"`}, "Content-Type": {"image/jpeg"}})
	part.Write(photo(40))
	mw.Close()
	if code, _, b := e.as("Device "+token).send("POST", "/api/v1/device/images", mw.FormDataContentType(), form.Bytes()); code != 201 {
		t.Fatalf("form: %d %s", code, b)
	}

	// What is refused.
	dev := e.as("Device " + token)
	if code, h, _ := e.as("").send("POST", "/api/v1/device/images", "", photo(1)); code != 401 || h.Get("WWW-Authenticate") == "" {
		t.Errorf("no token: %d %v", code, h)
	}
	if code, _, _ := e.as("Device smd_wrong").send("POST", "/api/v1/device/images", "", photo(1)); code != 401 {
		t.Errorf("wrong token: %d", code)
	}
	if code, _, _ := dev.send("POST", "/api/v1/device/images", "image/jpeg", []byte("<svg/>")); code != 400 {
		t.Errorf("not a picture: %d", code)
	}
	if code, _, _ := dev.send("POST", "/api/v1/device/images", "image/jpeg", make([]byte, 11<<20)); code != 413 {
		t.Errorf("too large: %d", code)
	}
	if code, _, _ := dev.send("POST", "/api/v1/device/images?ts=2999-01-01T00:00:00Z", "", photo(1)); code != 400 {
		t.Errorf("future: %d", code)
	}

	// Pages, newest first.
	first := e.root.must(200, "GET", base+"?limit=3", nil)
	second := e.root.must(200, "GET", base+"?limit=3&after="+first["next"].(string), nil)
	all := append(items(first), items(second)...)
	if len(all) != 4 || second["next"] != "" {
		t.Fatalf("got %d pictures, next %v", len(all), second["next"])
	}
	for i := 1; i < len(all); i++ {
		if all[i]["ts"].(string) > all[i-1]["ts"].(string) {
			t.Error("not newest first")
		}
	}
	up := e.root.must(200, "GET", base+"?limit=2&order=oldest", nil)
	rest := items(e.root.must(200, "GET", base+"?limit=2&order=oldest&after="+up["next"].(string), nil))
	if items(up)[0]["id"] != all[3]["id"] || len(rest) != 2 || rest[1]["id"] != all[0]["id"] {
		t.Error("oldest first is not the reverse")
	}
	window := url.Values{"from": {now.Add(-150 * time.Minute).Format(time.RFC3339)}, "to": {now.Add(-time.Hour).Format(time.RFC3339)}}
	if got := items(e.root.must(200, "GET", base+"?"+window.Encode(), nil)); len(got) != 1 {
		t.Errorf("the window holds %d", len(got))
	}
	oldest := all[3]["id"].(string)

	code, h, b := e.root.send("GET", base+"/"+oldest+"/file", "", nil)
	if code != 200 || !bytes.Equal(b, photo(10)) || h.Get("Content-Type") != "image/jpeg" || h.Get("X-Content-Type-Options") != "nosniff" {
		t.Errorf("file: %d %v", code, h)
	}
	if code, _, b = e.root.send("GET", base+"/"+oldest+"/thumb", "", nil); code != 200 {
		t.Errorf("thumb: %d", code)
	} else if cfg, err := jpeg.DecodeConfig(bytes.NewReader(b)); err != nil || cfg.Width != 480 {
		t.Errorf("thumb: %+v %v", cfg, err)
	}
	// A picture is only found under its own device.
	e.root.must(404, "GET", "/api/v1/devices/"+other+"/images/"+oldest+"/file", nil)
	e.root.must(404, "GET", base+"/nonsense/file", nil)

	// The size is a reading, so rules can watch the camera.
	latest := e.root.must(200, "GET", "/api/v1/devices/"+cam+"/latest", nil)["streams"].(map[string]any)
	if v := latest["image"].(map[string]any)["value"].(float64); v <= 0 {
		t.Errorf("image stream is %v", v)
	}
	cams := items(e.root.must(200, "GET", "/api/v1/cameras", nil))
	if d := cams[0]["device"].(map[string]any); d["lastSeen"] == nil {
		t.Errorf("an owned camera should say when it last sent data: %v", d)
	}
	if len(cams) != 1 || cams[0]["latest"].(map[string]any)["id"] != all[0]["id"] {
		t.Errorf("cameras: %v", cams)
	}

	// Viewers look, editors change.
	viewer, editor := e.member(ws, "viewer"), e.member(ws, "editor")
	viewer.must(200, "GET", base, nil)
	viewer.must(403, "PATCH", base+"/"+oldest, map[string]any{"kept": true})
	viewer.must(403, "POST", base+"/delete", map[string]any{"ids": []string{oldest}})
	viewer.must(403, "PUT", base+"/settings", map[string]any{"keepDays": 1})
	if code, _, _ := viewer.send("POST", base, "", photo(1)); code != 403 {
		t.Errorf("a viewer uploaded: %d", code)
	}
	editor.must(200, "PATCH", base+"/"+oldest, map[string]any{"kept": true, "note": "first delivery"})
	if got := items(editor.must(200, "GET", base+"?kept=true", nil)); len(got) != 1 || got[0]["note"] != "first delivery" {
		t.Errorf("kept: %v", got)
	}

	// Age: the kept one stays, a camera set to 0 keeps everything.
	prune := func(at time.Time) {
		t.Helper()
		if _, err := e.db.PruneImages(t.Context(), at, 30); err != nil {
			t.Fatal(err)
		}
	}
	count := func() int { t.Helper(); return len(items(e.root.must(200, "GET", base, nil))) }
	editor.must(400, "PUT", base+"/settings", map[string]any{"keepDays": -1})
	editor.must(400, "PUT", base+"/settings", map[string]any{})
	editor.must(200, "PUT", base+"/settings", map[string]any{"keepDays": 0})
	prune(now.AddDate(1, 0, 0))
	if count() != 4 {
		t.Error("pictures kept for good were deleted")
	}
	use := editor.must(200, "PUT", base+"/settings", map[string]any{"keepDays": nil})
	if use["defaultKeepDays"] != 30.0 || use["count"] != 4.0 {
		t.Errorf("settings: %v", use)
	}
	prune(now.AddDate(0, 0, 29))
	if count() != 4 {
		t.Error("deleted too early")
	}
	prune(now.AddDate(0, 0, 30).Add(-time.Hour))
	if count() != 3 { // the one from 2 hours ago is too old
		t.Errorf("%d left", count())
	}
	prune(now.AddDate(0, 0, 31))
	if left := items(e.root.must(200, "GET", base, nil)); len(left) != 1 || left[0]["id"] != oldest {
		t.Errorf("left: %v", left)
	}
	if n := editor.must(200, "POST", base+"/delete", map[string]any{"ids": []string{oldest}})["deleted"]; n != 1.0 {
		t.Errorf("deleted %v", n)
	}
	var bytesLeft int
	if err := e.dbQueryRow(`SELECT count(*) FROM image_data`, &bytesLeft); err != nil || bytesLeft != 0 {
		t.Errorf("%d files left behind, %v", bytesLeft, err)
	}
	if cams = items(e.root.must(200, "GET", "/api/v1/cameras", nil)); len(cams) != 1 || cams[0]["latest"] != nil {
		t.Errorf("an empty camera: %v", cams)
	}
}

func TestImageQuotaAndStrictType(t *testing.T) {
	e := newEnv(t, "api_image_quota")
	ws := e.workspace("Site", "site")
	typ := e.root.must(201, "POST", "/api/v1/workspaces/"+ws+"/device-types", map[string]any{"name": "strict",
		"spec": map[string]any{"strict": true, "streams": []any{map[string]any{"name": "t", "type": "number"}}}})["id"].(string)
	_, token := e.device(ws, "cam", nil, typ)
	e.shoot(token, time.Now(), 10)
	e.root.must(200, "PUT", "/api/v1/workspaces/"+ws+"/quota", map[string]any{"maxImageMB": 0})
	if code, _, b := e.as("Device "+token).send("POST", "/api/v1/device/images", "", photo(20)); code != 429 {
		t.Errorf("over the quota: %d %s", code, b)
	}
	if used := e.root.must(200, "GET", "/api/v1/workspaces/"+ws+"/quota", nil)["used"].(map[string]any); used["imageMB"] != 1.0 {
		t.Errorf("used: %v", used)
	}
}

func TestImagesFollowShares(t *testing.T) {
	e := newEnv(t, "api_image_shares")
	ws, guestWS := e.workspace("Owner", "owner"), e.workspace("Guest", "guest")
	cam, token := e.device(ws, "gate", map[string]string{"kind": "camera"}, "")
	quiet, quietToken := e.device(ws, "vault", map[string]string{"kind": "camera"}, "")
	now := time.Now().UTC()
	e.shoot(token, now.Add(-48*time.Hour), 10)
	e.shoot(token, now, 20)
	e.shoot(quietToken, now, 30)
	guest := e.member(guestWS, "editor")
	base := "/api/v1/devices/" + cam + "/images"
	pics := items(e.root.must(200, "GET", base, nil))
	fresh, old := pics[0]["id"].(string), pics[1]["id"].(string)
	guest.must(404, "GET", base, nil)

	share := func(streams []string) string {
		return e.root.must(201, "POST", "/api/v1/grants", map[string]any{"ownerWorkspace": ws, "resourceId": cam, "granteeKind": "workspace",
			"granteeId": guestWS, "permissions": []string{"view", "read_data"}, "streams": streams, "dataFrom": now.Add(-time.Hour).Format(time.RFC3339)})["id"].(string)
	}
	g := share([]string{"temperature"})
	guest.must(403, "GET", base, nil)
	if got := items(guest.must(200, "GET", "/api/v1/cameras", nil)); len(got) != 0 {
		t.Errorf("a share without pictures lists %v", got)
	}
	e.root.must(200, "POST", "/api/v1/grants/"+g+"/revoke", nil)
	share([]string{"image"})
	if got := items(guest.must(200, "GET", base, nil)); len(got) != 1 || got[0]["id"] != fresh {
		t.Errorf("the guest sees %v", got)
	}
	if code, _, _ := guest.send("GET", base+"/"+old+"/file", "", nil); code != 404 {
		t.Errorf("a picture from before the share: %d", code)
	}
	guest.must(403, "POST", base+"/delete", map[string]any{"ids": []string{fresh}})
	if got := items(guest.must(200, "GET", "/api/v1/cameras", nil)); len(got) != 1 || got[0]["device"].(map[string]any)["access"] != "shared" || got[0]["device"].(map[string]any)["lastSeen"] != nil {
		t.Errorf("shared cameras: %v", got)
	}

	// A public dashboard opens the pictures of its camera tiles only, also
	// when another tile shows every reading of a camera.
	e.root.must(200, "PATCH", base+"/"+fresh, map[string]any{"note": "private"})
	dash := e.root.must(201, "POST", "/api/v1/dashboards", map[string]any{"workspaceId": ws, "name": "Gate", "spec": map[string]any{"widgets": []any{
		map[string]any{"id": "a", "type": "camera", "x": 0, "y": 0, "w": 4, "h": 4, "source": map[string]any{"deviceId": cam}},
		map[string]any{"id": "b", "type": "table", "x": 4, "y": 0, "w": 4, "h": 4, "source": map[string]any{"labels": map[string]string{"kind": "camera"}}},
	}}})["id"].(string)
	link := e.root.must(201, "POST", "/api/v1/grants", map[string]any{"ownerWorkspace": ws, "resourceId": dash, "granteeKind": "public",
		"permissions": []string{"view", "read_data"}})["linkToken"].(string)
	pub, shared := e.as(""), "/api/v1/shared/"+link
	got := items(pub.must(200, "GET", shared+"/cameras", nil))
	if len(got) != 1 || got[0]["device"].(map[string]any)["id"] != cam || got[0]["latest"].(map[string]any)["note"] != "" || got[0]["device"].(map[string]any)["ownerWorkspace"] != "" {
		t.Errorf("public cameras: %v", got)
	}
	code, h, _ := pub.send("GET", shared+"/devices/"+cam+"/images/"+fresh+"/thumb", "", nil)
	if code != 200 || h.Get("Cache-Control") != "no-store" {
		t.Errorf("public picture: %d %v", code, h)
	}
	pub.must(404, "GET", shared+"/devices/"+quiet+"/images", nil)
}

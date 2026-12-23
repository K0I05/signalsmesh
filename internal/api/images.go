package api

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/K0I05/signalsmesh/internal/access"
	"github.com/K0I05/signalsmesh/internal/images"
	"github.com/K0I05/signalsmesh/internal/model"
	"github.com/K0I05/signalsmesh/internal/store"
)

const maxImagePage = 200

// withCamera is withDevice for cameras that can only be given a user name
// and password: either may be the device token.
func (s *Server) withCamera(h func(http.ResponseWriter, *http.Request, model.Resource)) http.HandlerFunc {
	next := s.withDevice(h)
	return func(w http.ResponseWriter, r *http.Request) {
		user, pass, basic := r.BasicAuth()
		if basic {
			token := user
			if strings.HasPrefix(pass, "smd_") {
				token = pass
			}
			r.Header.Set("Authorization", "Device "+token)
		} else if r.Header.Get("Authorization") == "" {
			w.Header().Set("WWW-Authenticate", `Basic realm="camera"`) // many cameras wait to be asked
		}
		next(w, r)
	}
}

func (s *Server) deviceImage(w http.ResponseWriter, r *http.Request, d model.Resource) {
	if img, ok := s.receiveImage(w, r, d); ok {
		writeJSON(w, http.StatusCreated, img)
	}
}

// uploadImage adds a picture by hand.
func (s *Server) uploadImage(w http.ResponseWriter, r *http.Request, c *caller) {
	d, ok := s.loadDevice(w, r, c, access.PermManage)
	if !ok {
		return
	}
	if img, ok := s.receiveImage(w, r, d); ok {
		s.audit(r, c, d.OwnerWorkspace, "image.upload", "device:"+d.ID, nil, map[string]any{"image": img.ID})
		writeJSON(w, http.StatusCreated, img)
	}
}

func (s *Server) loadDevice(w http.ResponseWriter, r *http.Request, c *caller, perm access.Permission) (model.Resource, bool) {
	d, _, ok := s.loadResource(w, r, c, perm, "")
	if ok && d.Kind != model.KindDevice {
		writeError(w, http.StatusNotFound, "not found")
		ok = false
	}
	return d, ok
}

// receiveImage stores the picture in a request: the body itself, or the
// first file of a form. ?ts= says when it was taken.
func (s *Server) receiveImage(w http.ResponseWriter, r *http.Request, d model.Resource) (store.Image, bool) {
	refuse := func(code int, msg string) (store.Image, bool) {
		writeError(w, code, msg)
		return store.Image{}, false
	}
	now := s.now()
	ts := now
	if v := r.URL.Query().Get("ts"); v != "" {
		var err error
		if ms, e := strconv.ParseInt(v, 10, 64); e == nil {
			ts = time.UnixMilli(ms)
		} else if ts, err = time.Parse(time.RFC3339Nano, v); err != nil {
			return refuse(http.StatusBadRequest, "ts must be Unix milliseconds or RFC 3339")
		}
		if ts.Year() < 1970 || ts.After(now.Add(24*time.Hour)) {
			return refuse(http.StatusBadRequest, "ts is in the future or before 1970; check the camera's clock")
		}
	}
	r.Body = http.MaxBytesReader(w, r.Body, images.MaxBytes+64<<10)
	var src io.Reader = r.Body
	if kind, params, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err == nil && strings.HasPrefix(kind, "multipart/") {
		form := multipart.NewReader(r.Body, params["boundary"])
		for {
			part, err := form.NextPart()
			if err != nil {
				return refuse(http.StatusBadRequest, "the form has no file in it")
			}
			if part.FileName() != "" || strings.HasPrefix(part.Header.Get("Content-Type"), "image/") {
				src = part
				break
			}
		}
	}
	data, err := io.ReadAll(src)
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) || len(data) > images.MaxBytes {
		return refuse(http.StatusRequestEntityTooLarge, fmt.Sprintf("a picture is at most %d MiB", images.MaxBytes>>20))
	} else if err != nil {
		return refuse(http.StatusBadRequest, "the picture did not arrive whole")
	}
	pic, err := images.Parse(data)
	if err != nil {
		return refuse(http.StatusBadRequest, err.Error())
	}
	img, err := s.db.AddImage(r.Context(), d, ts, pic)
	var quota *store.QuotaError
	if errors.As(err, &quota) {
		return refuse(http.StatusTooManyRequests, quota.Msg)
	} else if err != nil {
		s.fail(w, r, err)
		return img, false
	}
	return img, true
}

// loadImages checks that the caller may look at a device's pictures, and
// from when. Being shown the image stream's numbers on a public dashboard
// does not open the pictures: that takes a camera tile.
func (s *Server) loadImages(w http.ResponseWriter, r *http.Request, c *caller) (model.Resource, time.Time, bool) {
	d, dec, ok := s.loadResource(w, r, c, access.PermReadData, images.Stream)
	if ok && !c.seesPictures(d.ID) {
		writeError(w, http.StatusNotFound, "not found")
		ok = false
	}
	return d, dec.DataFrom, ok
}

func (c *caller) seesPictures(deviceID string) bool {
	return c.board == nil || c.board.cameras[deviceID]
}

// imageView is a picture as c may see it: notes stay with people who signed in.
func (c *caller) imageView(i store.Image) store.Image {
	if c.link != nil {
		i.Note, i.Kept = "", false
	}
	return i
}

func (s *Server) listImages(w http.ResponseWriter, r *http.Request, c *caller) {
	d, since, ok := s.loadImages(w, r, c)
	if !ok {
		return
	}
	q := r.URL.Query()
	f := store.ImageFilter{DeviceID: d.ID, Limit: 50, KeptOnly: q.Get("kept") == "true" && c.link == nil,
		OldestFirst: q.Get("order") == "oldest"}
	for key, t := range map[string]*time.Time{"from": &f.From, "to": &f.To} {
		if v := q.Get(key); v != "" {
			var err error
			if *t, err = time.Parse(time.RFC3339, v); err != nil {
				writeError(w, http.StatusBadRequest, key+" must be RFC 3339")
				return
			}
		}
	}
	if f.From.Before(since) {
		f.From = since
	}
	if v := q.Get("limit"); v != "" {
		var err error
		if f.Limit, err = strconv.Atoi(v); err != nil || f.Limit < 1 || f.Limit > maxImagePage {
			writeError(w, http.StatusBadRequest, fmt.Sprintf("limit must be 1 to %d", maxImagePage))
			return
		}
	}
	if v := q.Get("after"); v != "" {
		b, _ := base64.RawURLEncoding.DecodeString(v)
		at, id, _ := strings.Cut(string(b), " ")
		var err error
		if f.AfterTS, err = time.Parse(time.RFC3339Nano, at); err != nil || !uuidRe.MatchString(id) {
			writeError(w, http.StatusBadRequest, "after is the next value of an earlier answer")
			return
		}
		f.AfterID = id
	}
	page := f.Limit
	f.Limit++ // one more tells whether there is a next page
	list, err := s.db.Images(r.Context(), f)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	next := ""
	if len(list) > page {
		list = list[:page]
		last := list[page-1]
		next = base64.RawURLEncoding.EncodeToString([]byte(last.TS.UTC().Format(time.RFC3339Nano) + " " + last.ID))
	}
	for i := range list {
		list[i] = c.imageView(list[i])
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": nonNil(list), "next": next})
}

func (s *Server) imageFile(w http.ResponseWriter, r *http.Request, c *caller) {
	s.serveImage(w, r, c, false)
}
func (s *Server) imageThumb(w http.ResponseWriter, r *http.Request, c *caller) {
	s.serveImage(w, r, c, true)
}

func (s *Server) serveImage(w http.ResponseWriter, r *http.Request, c *caller, thumb bool) {
	d, since, ok := s.loadImages(w, r, c)
	if !ok {
		return
	}
	img, err := s.db.GetImage(r.Context(), d.ID, r.PathValue("image"))
	if errors.Is(err, store.ErrNotFound) || (err == nil && img.TS.Before(since)) {
		writeError(w, http.StatusNotFound, "not found")
		return
	} else if err != nil {
		s.fail(w, r, err)
		return
	}
	data, err := s.db.ImageBytes(r.Context(), img.ID, thumb)
	if errors.Is(err, store.ErrNotFound) { // deleted just now
		writeError(w, http.StatusNotFound, "not found")
		return
	} else if err != nil {
		s.fail(w, r, err)
		return
	}
	kind, ext := img.ContentType, strings.TrimPrefix(img.ContentType, "image/")
	if thumb {
		kind, ext = "image/jpeg", "jpeg"
	}
	h := w.Header()
	h.Set("Content-Type", kind)
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Disposition", `inline; filename="`+img.TS.UTC().Format("2006-01-02T15-04-05Z")+"."+ext+`"`)
	if c.link == nil { // links may be revoked at any time, so nothing of theirs is stored
		h.Set("Cache-Control", "private, max-age=3600, immutable")
		h.Set("Vary", "Authorization")
	}
	http.ServeContent(w, r, "", img.TS, bytes.NewReader(data))
}

// updateImage keeps a picture for good, or not, and changes its note.
func (s *Server) updateImage(w http.ResponseWriter, r *http.Request, c *caller) {
	d, ok := s.loadDevice(w, r, c, access.PermManage)
	if !ok {
		return
	}
	var in struct {
		Kept *bool   `json:"kept"`
		Note *string `json:"note"`
	}
	if !decode(w, r, &in) {
		return
	}
	if in.Note != nil && len(*in.Note) > 1000 {
		writeError(w, http.StatusBadRequest, "a note is at most 1000 characters")
		return
	}
	img, err := s.db.UpdateImage(r.Context(), d.ID, r.PathValue("image"), in.Kept, in.Note)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not found")
		return
	} else if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, img)
}

// deleteImages removes the pictures listed in {"ids": [...]}.
func (s *Server) deleteImages(w http.ResponseWriter, r *http.Request, c *caller) {
	d, ok := s.loadDevice(w, r, c, access.PermManage)
	if !ok {
		return
	}
	var in struct {
		IDs []string `json:"ids"`
	}
	if !decode(w, r, &in) {
		return
	}
	if len(in.IDs) == 0 || len(in.IDs) > 1000 {
		writeError(w, http.StatusBadRequest, "ids lists 1 to 1000 pictures")
		return
	}
	n, err := s.db.DeleteImages(r.Context(), d.ID, in.IDs)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusBadRequest, "ids holds something that is not a picture's ID")
		return
	} else if err != nil {
		s.fail(w, r, err)
		return
	}
	if n > 0 {
		s.audit(r, c, d.OwnerWorkspace, "image.delete", "device:"+d.ID, nil, map[string]any{"deleted": n})
	}
	writeJSON(w, http.StatusOK, map[string]any{"deleted": n})
}

func (s *Server) imageSettings(w http.ResponseWriter, r *http.Request, c *caller) {
	if d, ok := s.loadDevice(w, r, c, access.PermManage); ok {
		s.writeCameraUse(w, r, d)
	}
}

func (s *Server) writeCameraUse(w http.ResponseWriter, r *http.Request, d model.Resource) {
	use, err := s.db.CameraUse(r.Context(), d.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		store.CameraUse
		DefaultKeepDays int `json:"defaultKeepDays"`
	}{use, s.eng.KeepImages})
}

// putImageSettings sets how long pictures are kept: {"keepDays": 90}, 0 for
// good, null for the server's default.
func (s *Server) putImageSettings(w http.ResponseWriter, r *http.Request, c *caller) {
	d, ok := s.loadDevice(w, r, c, access.PermManage)
	if !ok {
		return
	}
	var in struct {
		KeepDays json.RawMessage `json:"keepDays"`
	}
	if !decode(w, r, &in) {
		return
	}
	var days *int
	if err := json.Unmarshal(in.KeepDays, &days); err != nil || (days != nil && (*days < 0 || *days > 36500)) {
		writeError(w, http.StatusBadRequest, "keepDays is 0 to 36500, or null for the default")
		return
	}
	if err := s.db.SetKeepDays(r.Context(), d.ID, days); err != nil {
		s.fail(w, r, err)
		return
	}
	s.audit(r, c, d.OwnerWorkspace, "image.settings", "device:"+d.ID, nil, map[string]any{"keepDays": days})
	s.writeCameraUse(w, r, d)
}

// listCameras lists the devices that send pictures, each with its newest
// one: every one the caller sees, or those named by ?device= (repeatable).
func (s *Server) listCameras(w http.ResponseWriter, r *http.Request, c *caller) {
	ctx := r.Context()
	if c.link != nil && c.board == nil {
		writeError(w, http.StatusNotFound, "this link does not show a dashboard")
		return
	}
	var wss []string
	var err error
	if c.link == nil {
		if wss, err = s.visibleWorkspaces(ctx, c, ""); err != nil {
			s.fail(w, r, err)
			return
		}
	}
	shared, err := s.sharedWith(ctx, c, "", model.KindDevice)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	ids := make([]string, 0, len(shared))
	for id := range shared {
		ids = append(ids, id)
	}
	cams, err := s.db.Cameras(ctx, wss, ids)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	// As in listDevices: shares leave activity out, they may cover less.
	owned := []string{}
	for _, cam := range cams {
		if c.board == nil && c.visibleWorkspace(cam.Device.OwnerWorkspace) {
			owned = append(owned, cam.Device.ID)
		}
	}
	activity, err := s.db.ActivityOf(ctx, owned)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	only := map[string]bool{}
	for _, id := range r.URL.Query()["device"] {
		only[id] = true
	}
	type item struct {
		Device deviceView   `json:"device"`
		Latest *store.Image `json:"latest"`
	}
	out := []item{}
	gate := &streamGate{s: s, c: c, grants: map[string][]access.Grant{}}
	for _, cam := range cams {
		if (len(only) > 0 && !only[cam.Device.ID]) || !c.seesPictures(cam.Device.ID) {
			continue
		}
		at := s.now()
		if cam.Latest != nil {
			at = cam.Latest.TS
		}
		ok, err := gate.allowed(ctx, cam.Device, images.Stream, at)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		if !ok {
			continue
		}
		it := item{Device: deviceView{Resource: cam.Device, Access: "owner"}, Latest: cam.Latest}
		if c.board != nil {
			it.Device.Resource = model.Resource{ID: cam.Device.ID, Kind: cam.Device.Kind, Name: cam.Device.Name, Labels: c.board.labels(cam.Device)}
			it.Device.Access = "shared"
		} else if !c.visibleWorkspace(cam.Device.OwnerWorkspace) {
			it.Device.Access, it.Device.GrantID = "shared", shared[cam.Device.ID]
		} else if a, ok := activity[cam.Device.ID]; ok {
			it.Device.Activity = &a
		}
		if it.Latest != nil {
			v := c.imageView(*it.Latest)
			it.Latest = &v
		}
		out = append(out, it)
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": out})
}

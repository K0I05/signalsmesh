package api

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/K0I05/signalsmesh/internal/access"
	"github.com/K0I05/signalsmesh/internal/images"
	"github.com/K0I05/signalsmesh/internal/model"
	"github.com/K0I05/signalsmesh/internal/store"
	"github.com/K0I05/signalsmesh/internal/video"
)

// How long live video may take to start and to be written, and how often
// it is checked that the viewer may still watch.
var (
	videoStart   = 20 * time.Second
	videoNoEdge  = 6 * time.Second
	videoWrite   = 15 * time.Second
	videoRecheck = 30 * time.Second
)

// deviceEvents tells a device, over Server-Sent Events, when there is
// something for it: "commands" and "attributes" to fetch, and "video" when
// someone wants to see it live. It starts with "ready".
func (s *Server) deviceEvents(w http.ResponseWriter, r *http.Request, d model.Resource) {
	ctx := r.Context()
	wanted, stop := s.video.Follow(d.ID)
	defer stop()
	var changes <-chan store.Change
	var done <-chan struct{}
	if s.opts.Live != nil {
		sub := s.opts.Live.Subscribe([]string{d.ID})
		defer sub.Close()
		changes, done = sub.C, s.opts.Live.Done()
	}
	rc := http.NewResponseController(w)
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	send := func(text string) bool {
		_ = rc.SetWriteDeadline(time.Now().Add(videoWrite))
		_, err := io.WriteString(w, text)
		return err == nil && rc.Flush() == nil
	}
	event := func(name string) bool { return send("event: " + name + "\ndata: {}\n\n") }
	if !event("ready") {
		return
	}
	beat := time.NewTicker(LiveHeartbeat)
	defer beat.Stop()
	for ok := true; ok; {
		select {
		case <-ctx.Done():
			return
		case <-done:
			return
		case <-beat.C:
			// The token may have been replaced meanwhile.
			if again, err := s.db.SignedInDevice(ctx, strings.TrimPrefix(r.Header.Get("Authorization"), "Device ")); err != nil || again.ID != d.ID {
				return
			}
			ok = send(": keep-alive\n\n")
		case <-wanted:
			ok = event("video")
		case ch := <-changes:
			switch ch.Kind {
			case store.ChangeCommand:
				ok = event("commands")
			case store.ChangeAttributes:
				ok = event("attributes")
			}
		}
	}
}

// deviceVideo takes in live video. The answer says whether anybody watches.
func (s *Server) deviceVideo(w http.ResponseWriter, r *http.Request, d model.Resource) {
	q := r.URL.Query()
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, video.MaxMessage))
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		writeError(w, http.StatusRequestEntityTooLarge, fmt.Sprintf("a video message is at most %d MiB", video.MaxMessage>>20))
		return
	} else if err != nil {
		writeError(w, http.StatusBadRequest, "the video did not arrive whole")
		return
	}
	records, err := video.Parse(body)
	if err != nil || len(records) == 0 {
		writeError(w, http.StatusBadRequest, "not a video message")
		return
	}
	session, codecs := q.Get("session"), q.Get("codecs")
	if session == "" || len(session) > 64 || (records[0].Kind != video.Failure && !video.ValidCodecs(codecs)) {
		writeError(w, http.StatusBadRequest, "session, and codecs like avc1.64001f, are required")
		return
	}
	watching, err := s.video.Push(d.ID, session, codecs, records)
	if err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"watching": watching})
}

// watchVideo sends a camera's live video (fragmented MP4, no sound) for as
// long as the request is open. The camera's edge node only sends it while
// someone watches, so it takes a moment to start.
func (s *Server) watchVideo(w http.ResponseWriter, r *http.Request, c *caller) {
	d, _, ok := s.loadImages(w, r, c)
	if !ok {
		return
	}
	ctx := r.Context()
	v := s.video.Watch(d.ID)
	defer v.Close()
	begin := time.Now()
	tick := time.NewTicker(500 * time.Millisecond)
	defer tick.Stop()
	rc := http.NewResponseController(w)
	started, checked := false, time.Now()
	var done <-chan struct{}
	if s.opts.Live != nil {
		done = s.opts.Live.Done()
	}
	for {
		codecs, data, wait, err := v.Next()
		if err != nil {
			if !started {
				writeError(w, http.StatusBadGateway, err.Error())
			}
			return // the viewer asks again
		}
		if len(data) > 0 {
			if !started {
				started = true
				w.Header().Set("Content-Type", `video/mp4; codecs="`+codecs+`"`)
				w.Header().Set("Cache-Control", "no-store")
				w.Header().Set("X-Accel-Buffering", "no")
				w.WriteHeader(http.StatusOK)
			}
			for _, b := range data {
				_ = rc.SetWriteDeadline(time.Now().Add(videoWrite))
				if _, err := w.Write(b); err != nil {
					return
				}
			}
			if rc.Flush() != nil {
				return
			}
		}
		if time.Since(checked) > videoRecheck {
			if checked = time.Now(); !s.mayWatch(ctx, c.token, d.ID) {
				return
			}
		}
		if len(data) > 0 {
			continue
		}
		select {
		case <-ctx.Done():
			return
		case <-done:
			return
		case <-wait:
		case <-tick.C:
			if started {
				continue
			}
			if waited := time.Since(begin); waited > videoNoEdge && !v.Connected() {
				writeError(w, http.StatusServiceUnavailable, "the camera is not connected: live video needs an edge node (smedge) that is running and reaches it over ONVIF")
				return
			} else if waited > videoStart {
				writeError(w, http.StatusGatewayTimeout, "the camera sent no video in time")
				return
			}
		}
	}
}

// mayWatch checks again whether someone with a token may see a camera.
func (s *Server) mayWatch(ctx context.Context, token, deviceID string) bool {
	c, err := s.callerOf(ctx, token)
	if err != nil {
		return false
	}
	d, err := s.db.GetResource(ctx, deviceID)
	if err != nil {
		return false
	}
	dec, err := s.decide(ctx, c, d, access.PermReadData, images.Stream)
	return err == nil && dec.Allowed
}

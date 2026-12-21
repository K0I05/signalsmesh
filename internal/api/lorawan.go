package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/K0I05/signalsmesh/internal/access"
	"github.com/K0I05/signalsmesh/internal/lns"
	"github.com/K0I05/signalsmesh/internal/lorawan"
	"github.com/K0I05/signalsmesh/internal/model"
	"github.com/K0I05/signalsmesh/internal/store"
)

// LoRaWANInfo describes the running network server, for the web app.
type LoRaWANInfo struct {
	Region string `json:"region"`
	Addr   string `json:"addr"`
	// Station serves LoRa Basic Station gateways (under /lns) when set.
	Station http.Handler `json:"-"`
}

func (s *Server) lorawanInfo(w http.ResponseWriter, r *http.Request, c *caller) {
	if s.opts.LoRaWAN == nil {
		writeJSON(w, http.StatusOK, map[string]any{"enabled": false})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"enabled": true, "region": s.opts.LoRaWAN.Region, "addr": s.opts.LoRaWAN.Addr,
		"stationPath": "/lns"})
}

func (s *Server) getLoRaDevice(w http.ResponseWriter, r *http.Request, c *caller) {
	d, _, ok := s.loadResource(w, r, c, access.PermView, "")
	if !ok {
		return
	}
	ld, err := s.db.GetLoRaDevice(r.Context(), d.ID)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "this device has no LoRaWAN settings")
		return
	} else if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, loraView(ld))
}

func loraView(ld store.LoRaDevice) map[string]any {
	mode := "otaa"
	if ld.AppKey == "" {
		mode = "abp"
	}
	return map[string]any{"deviceId": ld.ResourceID, "mode": mode, "devEui": ld.DevEUI, "joinEui": ld.JoinEUI,
		"devAddr": ld.DevAddr, "joined": ld.DevAddr != "", "fcntUp": ld.FCntUp, "fcntDown": ld.FCntDown,
		"relaxFCnt": ld.RelaxFCnt, "codec": ld.Codec, "joinedAt": ld.JoinedAt, "lastSeen": ld.LastSeen,
		"lastRssi": ld.LastRSSI, "lastSnr": ld.LastSNR, "lastGateway": ld.LastGateway, "class": ld.Class,
		"adr": adrView(ld.MACState)}
}

// adrView shows the data rate and power ADR has set, if any.
func adrView(raw json.RawMessage) map[string]any {
	var st lorawan.ADRState
	if len(raw) == 0 || json.Unmarshal(raw, &st) != nil {
		return nil
	}
	return map[string]any{"dr": st.DR, "txPower": st.TxPower, "pending": st.Pending != nil, "history": len(st.SNR)}
}

// putLoRaDevice sets a device's LoRaWAN identity, keys and payload format.
// OTAA: devEui, joinEui, appKey (appKey may be left out to keep the
// current one). ABP: devEui, devAddr, nwkSKey, appSKey.
func (s *Server) putLoRaDevice(w http.ResponseWriter, r *http.Request, c *caller) {
	d, _, ok := s.loadResource(w, r, c, access.PermManage, "")
	if !ok {
		return
	}
	if d.Kind != model.KindDevice {
		writeError(w, http.StatusBadRequest, "only devices have LoRaWAN settings")
		return
	}
	if !s.opts.Sealer.Enabled() {
		writeError(w, http.StatusConflict, "set SIGNALSMESH_SECRET_KEY on the server to store LoRaWAN keys")
		return
	}
	var in struct {
		DevEUI    string         `json:"devEui"`
		JoinEUI   string         `json:"joinEui"`
		AppKey    string         `json:"appKey"`
		DevAddr   string         `json:"devAddr"`
		NwkSKey   string         `json:"nwkSKey"`
		AppSKey   string         `json:"appSKey"`
		RelaxFCnt bool           `json:"relaxFCnt"`
		Class     string         `json:"class"`
		Codec     *lorawan.Codec `json:"codec"`
	}
	if !decode(w, r, &in) {
		return
	}
	bad := func(msg string) { writeError(w, http.StatusBadRequest, msg) }
	devEUI, err := lorawan.ParseEUI(in.DevEUI)
	if err != nil {
		bad("devEui: " + err.Error())
		return
	}
	codec := lorawan.Codec{}
	if in.Codec != nil {
		codec = *in.Codec
	}
	if err := codec.Check(); err != nil {
		bad("codec: " + err.Error())
		return
	}
	cj, _ := json.Marshal(codec)
	prev, perr := s.db.GetLoRaDevice(r.Context(), d.ID)
	if perr != nil && !errors.Is(perr, store.ErrNotFound) {
		s.fail(w, r, perr)
		return
	}
	class := strings.ToUpper(in.Class)
	switch class {
	case "":
		class = "A"
	case "A", "C":
	default:
		bad("class is A or C")
		return
	}
	ld := store.LoRaDevice{ResourceID: d.ID, DevEUI: devEUI.String(), RelaxFCnt: in.RelaxFCnt, Codec: cj, Class: class}
	reset := false
	abp := in.DevAddr != "" || in.NwkSKey != "" || in.AppSKey != ""
	if abp {
		addr, err := lorawan.ParseDevAddr(in.DevAddr)
		if err != nil {
			bad("devAddr: " + err.Error())
			return
		}
		nwk, err1 := lorawan.ParseKey(in.NwkSKey)
		app, err2 := lorawan.ParseKey(in.AppSKey)
		if err1 != nil || err2 != nil {
			bad("ABP devices need nwkSKey and appSKey (32 hex digits each)")
			return
		}
		ld.DevAddr = addr.String()
		if ld.NwkSKey, err = lns.SealKey(s.opts.Sealer, d.ID, "nwk_s_key", nwk); err != nil {
			s.fail(w, r, err)
			return
		}
		if ld.AppSKey, err = lns.SealKey(s.opts.Sealer, d.ID, "app_s_key", app); err != nil {
			s.fail(w, r, err)
			return
		}
		// Sealed keys can't be compared, so saving ABP keys starts the
		// counters over; the device's counter then only has to go up.
		reset = true
	} else {
		if in.JoinEUI == "" {
			in.JoinEUI = "0000000000000000"
		}
		joinEUI, err := lorawan.ParseEUI(in.JoinEUI)
		if err != nil {
			bad("joinEui: " + err.Error())
			return
		}
		ld.JoinEUI = joinEUI.String()
		switch {
		case in.AppKey != "":
			k, err := lorawan.ParseKey(in.AppKey)
			if err != nil {
				bad("appKey: " + err.Error())
				return
			}
			if ld.AppKey, err = lns.SealKey(s.opts.Sealer, d.ID, "app_key", k); err != nil {
				s.fail(w, r, err)
				return
			}
			reset = true
		case perr == nil && prev.AppKey != "":
			ld.AppKey = prev.AppKey
			reset = prev.DevEUI != ld.DevEUI || prev.JoinEUI != ld.JoinEUI
		default:
			bad("OTAA devices need an appKey (32 hex digits); ABP devices need devAddr, nwkSKey and appSKey")
			return
		}
	}
	out, err := s.db.PutLoRaDevice(r.Context(), ld, reset)
	if errors.Is(err, store.ErrConflict) {
		writeError(w, http.StatusConflict, "another device already has DevEUI "+ld.DevEUI)
		return
	} else if err != nil {
		s.fail(w, r, err)
		return
	}
	s.audit(r, c, d.OwnerWorkspace, "lorawan.put", "device:"+d.ID, nil, map[string]any{"devEui": ld.DevEUI, "abp": abp})
	writeJSON(w, http.StatusOK, loraView(out))
}

func (s *Server) deleteLoRaDevice(w http.ResponseWriter, r *http.Request, c *caller) {
	d, _, ok := s.loadResource(w, r, c, access.PermManage, "")
	if !ok {
		return
	}
	if err := s.db.DeleteLoRaDevice(r.Context(), d.ID); errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "this device has no LoRaWAN settings")
		return
	} else if err != nil {
		s.fail(w, r, err)
		return
	}
	s.audit(r, c, d.OwnerWorkspace, "lorawan.delete", "device:"+d.ID, nil, nil)
	w.WriteHeader(http.StatusNoContent)
}

// rejoinLoRaDevice drops an OTAA device's session so it has to join again.
func (s *Server) rejoinLoRaDevice(w http.ResponseWriter, r *http.Request, c *caller) {
	d, _, ok := s.loadResource(w, r, c, access.PermManage, "")
	if !ok {
		return
	}
	if err := s.db.ResetLoRaSession(r.Context(), d.ID); err != nil {
		s.fail(w, r, err)
		return
	}
	ld, err := s.db.GetLoRaDevice(r.Context(), d.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, loraView(ld))
}

func (s *Server) listGateways(w http.ResponseWriter, r *http.Request, c *caller) {
	ws := r.PathValue("id")
	if !c.visibleWorkspace(ws) {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	gws, err := s.db.Gateways(r.Context(), c.chain(ws))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": nonNil(gws)})
}

func (s *Server) createGateway(w http.ResponseWriter, r *http.Request, c *caller) {
	ws := r.PathValue("id")
	if !c.can(ws, "admin") {
		writeError(w, http.StatusForbidden, "you need the admin role on this workspace")
		return
	}
	var in struct {
		EUI  string `json:"eui"`
		Name string `json:"name"`
	}
	if !decode(w, r, &in) {
		return
	}
	eui, err := lorawan.ParseEUI(in.EUI)
	if err != nil {
		writeError(w, http.StatusBadRequest, "eui: "+err.Error())
		return
	}
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" {
		in.Name = eui.String()
	}
	if len(in.Name) > 200 {
		writeError(w, http.StatusBadRequest, "name is at most 200 characters")
		return
	}
	g, err := s.db.CreateGateway(r.Context(), store.Gateway{EUI: eui.String(), WorkspaceID: ws, Name: in.Name})
	if errors.Is(err, store.ErrConflict) {
		writeError(w, http.StatusConflict, "that gateway is already registered")
		return
	} else if err != nil {
		s.fail(w, r, err)
		return
	}
	s.audit(r, c, ws, "gateway.create", "gateway:"+g.EUI, nil, nil)
	writeJSON(w, http.StatusCreated, g)
}

func (s *Server) deleteGateway(w http.ResponseWriter, r *http.Request, c *caller) {
	eui, err := lorawan.ParseEUI(r.PathValue("eui"))
	if err != nil {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	g, err := s.db.GetGateway(r.Context(), eui.String())
	if errors.Is(err, store.ErrNotFound) || (err == nil && !c.visibleWorkspace(g.WorkspaceID)) {
		writeError(w, http.StatusNotFound, "not found")
		return
	} else if err != nil {
		s.fail(w, r, err)
		return
	}
	if !c.can(g.WorkspaceID, "admin") {
		writeError(w, http.StatusForbidden, "you need the admin role on this workspace")
		return
	}
	if err := s.db.DeleteGateway(r.Context(), g.EUI); err != nil {
		s.fail(w, r, err)
		return
	}
	s.audit(r, c, g.WorkspaceID, "gateway.delete", "gateway:"+g.EUI, nil, nil)
	w.WriteHeader(http.StatusNoContent)
}

package camsim

import (
	"encoding/xml"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	nsSOAP   = "http://www.w3.org/2003/05/soap-envelope"
	nsWSSE   = "http://docs.oasis-open.org/wss/2004/01/oasis-200401-wss-wssecurity-secext-1.0.xsd"
	nsWSU    = "http://docs.oasis-open.org/wss/2004/01/oasis-200401-wss-wssecurity-utility-1.0.xsd"
	nsTypes  = "http://www.onvif.org/ver10/schema"
	nsDevice = "http://www.onvif.org/ver10/device/wsdl"
	nsMedia  = "http://www.onvif.org/ver10/media/wsdl"
	nsMedia2 = "http://www.onvif.org/ver20/media/wsdl"
	nsPTZ    = "http://www.onvif.org/ver20/ptz/wsdl"

	spacePosition = "http://www.onvif.org/ver10/tptz/PanTiltSpaces/PositionGenericSpace"
	spaceZoom     = "http://www.onvif.org/ver10/tptz/ZoomSpaces/PositionGenericSpace"
	spaceMove     = "http://www.onvif.org/ver10/tptz/PanTiltSpaces/TranslationGenericSpace"
	spaceMoveZoom = "http://www.onvif.org/ver10/tptz/ZoomSpaces/TranslationGenericSpace"
	spaceSpeed    = "http://www.onvif.org/ver10/tptz/PanTiltSpaces/VelocityGenericSpace"
	spaceZoomRate = "http://www.onvif.org/ver10/tptz/ZoomSpaces/VelocityGenericSpace"
)

// node is any XML element.
type node struct {
	XMLName xml.Name
	Attrs   []xml.Attr `xml:",any,attr"`
	Nodes   []node     `xml:",any"`
	Chars   string     `xml:",chardata"`
}

func (n *node) child(space, name string) *node {
	if n == nil {
		return nil
	}
	for i := range n.Nodes {
		if n.Nodes[i].XMLName == (xml.Name{Space: space, Local: name}) {
			return &n.Nodes[i]
		}
	}
	return nil
}

func (n *node) text() string {
	if n == nil {
		return ""
	}
	return strings.TrimSpace(n.Chars)
}

func (n *node) attr(name string) string {
	if n != nil {
		for _, a := range n.Attrs {
			if a.Name.Local == name && a.Name.Space == "" {
				return a.Value
			}
		}
	}
	return ""
}

func esc(s string) string {
	var b strings.Builder
	xml.EscapeText(&b, []byte(s))
	return b.String()
}

// fault is an error the camera answers with.
type fault struct {
	code, sub, detail string // like Sender, ter:InvalidArgVal, ter:NoProfile
	reason            string
	status            int
}

func badValue(sub, reason string) *fault {
	return &fault{code: "Sender", sub: "ter:InvalidArgVal", detail: sub, reason: reason, status: http.StatusBadRequest}
}

type operation struct {
	open bool // answered without a sign-in
	run  func(c *Camera, r request) (string, *fault)
}

type request struct {
	*node        // the element that asks
	host  string // how the client reached the camera, without the port
	base  string // of the services' addresses
}

type service struct {
	path, space, prefix string
	ops                 map[string]operation
}

func (c *Camera) services() []service {
	out := []service{{"/onvif/device_service", nsDevice, "tds", deviceOps()}, {"/onvif/media_service", nsMedia, "trt", mediaOps()}}
	if c.cfg.Media2 {
		out = append(out, service{"/onvif/media2_service", nsMedia2, "tr2", media2Ops()})
	}
	if !c.cfg.Fixed {
		out = append(out, service{"/onvif/ptz_service", nsPTZ, "tptz", ptzOps()})
	}
	return out
}

// Handler answers what clients ask over HTTP: the ONVIF services and the
// snapshots.
func (c *Camera) Handler() http.Handler {
	mux := http.NewServeMux()
	for _, s := range c.services() {
		mux.HandleFunc("POST "+s.path, func(w http.ResponseWriter, r *http.Request) { c.soap(w, r, s) })
	}
	mux.HandleFunc("GET /snapshot/{profile}", c.serveSnapshot)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if c.offline() {
			panic(http.ErrAbortHandler)
		}
		mux.ServeHTTP(w, r)
	})
}

func (c *Camera) serveSnapshot(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimSuffix(r.PathValue("profile"), ".jpg")
	c.mu.Lock()
	off := c.faults.noSnapshot
	c.mu.Unlock()
	fail := func(code int) {
		c.note(r.RemoteAddr, "GET snapshot", name, http.StatusText(code))
		http.Error(w, http.StatusText(code), code)
	}
	if !c.digestOK(r.Method, r.Header.Get("Authorization")) {
		w.Header().Set("WWW-Authenticate", c.challenge())
		fail(http.StatusUnauthorized)
		return
	}
	b, err := c.Snapshot(name)
	if off || err != nil {
		fail(http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "image/jpeg")
	w.Write(b)
	c.note(r.RemoteAddr, "GET snapshot", name, fmt.Sprintf("%d kB", len(b)/1000))
}

const envelope = `<?xml version="1.0" encoding="UTF-8"?>` + "\n" +
	`<env:Envelope xmlns:env="` + nsSOAP + `" xmlns:ter="http://www.onvif.org/ver10/error" xmlns:tt="` + nsTypes +
	`" xmlns:tds="` + nsDevice + `" xmlns:trt="` + nsMedia + `" xmlns:tr2="` + nsMedia2 + `" xmlns:tptz="` + nsPTZ + `"><env:Body>`

func (c *Camera) soap(w http.ResponseWriter, r *http.Request, s service) {
	answer := func(status int, body string) {
		w.Header().Set("Content-Type", "application/soap+xml; charset=utf-8")
		w.WriteHeader(status)
		io.WriteString(w, envelope+body+"</env:Body></env:Envelope>")
	}
	what, detail := s.prefix, ""
	refuse := func(f *fault) {
		c.note(r.RemoteAddr, what, detail, f.reason)
		sub := "<env:Subcode><env:Value>" + f.sub + "</env:Value>"
		if f.detail != "" {
			sub += "<env:Subcode><env:Value>" + f.detail + "</env:Value></env:Subcode>"
		}
		answer(f.status, "<env:Fault><env:Code><env:Value>env:"+f.code+"</env:Value>"+sub+`</env:Subcode></env:Code><env:Reason><env:Text xml:lang="en">`+
			esc(f.reason)+"</env:Text></env:Reason></env:Fault>")
	}
	var env node
	if err := xml.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&env); err != nil || env.XMLName != (xml.Name{Space: nsSOAP, Local: "Envelope"}) {
		refuse(&fault{"Sender", "ter:WellFormed", "", "not a SOAP 1.2 envelope", http.StatusBadRequest})
		return
	}
	body := env.child(nsSOAP, "Body")
	if body == nil || len(body.Nodes) != 1 {
		refuse(&fault{"Sender", "ter:TagMismatch", "", "the body must hold one request", http.StatusBadRequest})
		return
	}
	ask := &body.Nodes[0]
	what += " " + ask.XMLName.Local
	detail = summary(ask)
	op, known := s.ops[ask.XMLName.Local]
	if !known || ask.XMLName.Space != s.space {
		refuse(&fault{"Receiver", "ter:ActionNotSupported", "", "this service has no such request", http.StatusInternalServerError})
		return
	}
	if !op.open && c.cfg.Password != "" {
		token := env.child(nsSOAP, "Header").child(nsWSSE, "Security").child(nsWSSE, "UsernameToken")
		switch {
		case token == nil && !c.digestOK(r.Method, r.Header.Get("Authorization")):
			w.Header().Set("WWW-Authenticate", c.challenge())
			refuse(&fault{"Sender", "ter:NotAuthorized", "", "sign in first", http.StatusUnauthorized})
			return
		case token != nil && !c.tokenOK(token):
			refuse(&fault{"Sender", "ter:NotAuthorized", "", "wrong user, password or time", http.StatusBadRequest})
			return
		}
	}
	host := r.Host
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	q := request{node: ask, host: host, base: "http://" + r.Host}
	c.mu.Lock()
	if c.faults.badAddress {
		q.host = "192.0.2.10"
		q.base = "http://" + strings.Replace(r.Host, host, q.host, 1)
	}
	c.mu.Unlock()
	out, f := op.run(c, q)
	if f != nil {
		refuse(f)
		return
	}
	c.note(r.RemoteAddr, what, detail, "ok")
	name := s.prefix + ":" + ask.XMLName.Local + "Response"
	answer(http.StatusOK, "<"+name+">"+out+"</"+name+">")
}

// summary puts a request on one line.
func summary(n *node) string {
	var parts []string
	var walk func(n *node)
	walk = func(n *node) {
		var at []string
		for _, a := range n.Attrs {
			if a.Name.Space != "xmlns" && a.Name.Local != "xmlns" && a.Name.Local != "space" {
				at = append(at, a.Name.Local+"="+a.Value)
			}
		}
		if t := n.text(); t != "" {
			at = append(at, t)
		}
		if len(at) > 0 {
			parts = append(parts, n.XMLName.Local+" "+strings.Join(at, " "))
		}
		for i := range n.Nodes {
			walk(&n.Nodes[i])
		}
	}
	walk(n)
	s := strings.Join(parts, ", ")
	if len(s) > 300 {
		s = s[:300]
	}
	return s
}

// ---- device ----

func date(tag string, t time.Time) string {
	return fmt.Sprintf("<tt:%s><tt:Time><tt:Hour>%d</tt:Hour><tt:Minute>%d</tt:Minute><tt:Second>%d</tt:Second></tt:Time><tt:Date><tt:Year>%d</tt:Year><tt:Month>%d</tt:Month><tt:Day>%d</tt:Day></tt:Date></tt:%s>",
		tag, t.Hour(), t.Minute(), t.Second(), t.Year(), t.Month(), t.Day(), tag)
}

func (c *Camera) scopes() []string {
	kind := "fixed"
	if !c.cfg.Fixed {
		kind = "ptz"
	}
	out := []string{"onvif://www.onvif.org/type/video_encoder", "onvif://www.onvif.org/type/Network_Video_Transmitter",
		"onvif://www.onvif.org/Profile/Streaming", "onvif://www.onvif.org/hardware/smcam-" + kind,
		"onvif://www.onvif.org/name/" + strings.ReplaceAll(esc(c.cfg.Name), " ", "%20")}
	if !c.cfg.Fixed {
		out = append(out, "onvif://www.onvif.org/type/ptz")
	}
	if c.cfg.Media2 {
		out = append(out, "onvif://www.onvif.org/Profile/T")
	}
	return out
}

func deviceOps() map[string]operation {
	return map[string]operation{
		"GetSystemDateAndTime": {true, func(c *Camera, _ request) (string, *fault) {
			c.mu.Lock()
			now := c.now()
			c.mu.Unlock()
			return "<tds:SystemDateAndTime><tt:DateTimeType>NTP</tt:DateTimeType><tt:DaylightSavings>false</tt:DaylightSavings><tt:TimeZone><tt:TZ>UTC0</tt:TZ></tt:TimeZone>" +
				date("UTCDateTime", now.UTC()) + date("LocalDateTime", now.UTC()) + "</tds:SystemDateAndTime>", nil
		}},
		"GetServices": {true, func(c *Camera, r request) (string, *fault) {
			out := ""
			for _, s := range c.services() {
				out += "<tds:Service><tds:Namespace>" + s.space + "</tds:Namespace><tds:XAddr>" + esc(r.base) + s.path +
					"</tds:XAddr><tds:Version><tt:Major>2</tt:Major><tt:Minor>60</tt:Minor></tds:Version></tds:Service>"
			}
			return out, nil
		}},
		"GetCapabilities": {true, func(c *Camera, r request) (string, *fault) {
			b := esc(r.base)
			out := "<tds:Capabilities><tt:Device><tt:XAddr>" + b + "/onvif/device_service</tt:XAddr></tt:Device><tt:Media><tt:XAddr>" + b +
				"/onvif/media_service</tt:XAddr><tt:StreamingCapabilities><tt:RTPMulticast>false</tt:RTPMulticast><tt:RTP_TCP>true</tt:RTP_TCP><tt:RTP_RTSP_TCP>true</tt:RTP_RTSP_TCP></tt:StreamingCapabilities></tt:Media>"
			if !c.cfg.Fixed {
				out += "<tt:PTZ><tt:XAddr>" + b + "/onvif/ptz_service</tt:XAddr></tt:PTZ>"
			}
			return out + "</tds:Capabilities>", nil
		}},
		"GetServiceCapabilities": {true, func(*Camera, request) (string, *fault) {
			return `<tds:Capabilities><tds:Network/><tds:Security HttpDigest="true" UsernameToken="true"/><tds:System DiscoveryResolve="false"/></tds:Capabilities>`, nil
		}},
		"GetHostname": {true, func(*Camera, request) (string, *fault) {
			return "<tds:HostnameInformation><tt:FromDHCP>false</tt:FromDHCP><tt:Name>smcam</tt:Name></tds:HostnameInformation>", nil
		}},
		"GetDeviceInformation": {false, func(c *Camera, _ request) (string, *fault) {
			model := "smcam PTZ"
			if c.cfg.Fixed {
				model = "smcam fixed"
			}
			return "<tds:Manufacturer>SignalsMesh</tds:Manufacturer><tds:Model>" + model + "</tds:Model><tds:FirmwareVersion>1.0</tds:FirmwareVersion><tds:SerialNumber>" +
				c.uuid[:8] + "</tds:SerialNumber><tds:HardwareId>simulated</tds:HardwareId>", nil
		}},
		"GetScopes": {false, func(c *Camera, _ request) (string, *fault) {
			out := ""
			for _, s := range c.scopes() {
				out += "<tds:Scopes><tt:ScopeDef>Fixed</tt:ScopeDef><tt:ScopeItem>" + s + "</tt:ScopeItem></tds:Scopes>"
			}
			return out, nil
		}},
	}
}

// ---- media ----

const multicast = "<tt:Multicast><tt:Address><tt:Type>IPv4</tt:Type><tt:IPv4Address>0.0.0.0</tt:IPv4Address></tt:Address><tt:Port>0</tt:Port><tt:TTL>0</tt:TTL><tt:AutoStart>false</tt:AutoStart></tt:Multicast>"

func (c *Camera) source(tag string) string {
	return fmt.Sprintf(`<%s token="VideoSource_1"><tt:Name>VideoSource</tt:Name><tt:UseCount>2</tt:UseCount><tt:SourceToken>Sensor_1</tt:SourceToken><tt:Bounds x="0" y="0" width="1280" height="720"/></%s>`, tag, tag)
}

func (c *Camera) motor(tag string) string {
	if c.cfg.Fixed {
		return ""
	}
	return fmt.Sprintf(`<%s token="PTZ_1"><tt:Name>PTZ</tt:Name><tt:UseCount>2</tt:UseCount><tt:NodeToken>Node_1</tt:NodeToken>`+
		"<tt:DefaultAbsolutePantTiltPositionSpace>%s</tt:DefaultAbsolutePantTiltPositionSpace><tt:DefaultAbsoluteZoomPositionSpace>%s</tt:DefaultAbsoluteZoomPositionSpace>"+
		"<tt:DefaultContinuousPanTiltVelocitySpace>%s</tt:DefaultContinuousPanTiltVelocitySpace><tt:DefaultContinuousZoomVelocitySpace>%s</tt:DefaultContinuousZoomVelocitySpace>"+
		"<tt:DefaultPTZTimeout>PT10S</tt:DefaultPTZTimeout></%s>", tag, spacePosition, spaceZoom, spaceSpeed, spaceZoomRate, tag)
}

func (c *Camera) profile(p profile) string {
	return fmt.Sprintf(`token="%s" fixed="true"><tt:Name>%s</tt:Name>`, p.token, p.name) + c.source("tt:VideoSourceConfiguration") +
		fmt.Sprintf(`<tt:VideoEncoderConfiguration token="Encoder_%s"><tt:Name>%s</tt:Name><tt:UseCount>1</tt:UseCount><tt:Encoding>H264</tt:Encoding>`+
			"<tt:Resolution><tt:Width>%d</tt:Width><tt:Height>%d</tt:Height></tt:Resolution><tt:Quality>5</tt:Quality>"+
			"<tt:RateControl><tt:FrameRateLimit>%d</tt:FrameRateLimit><tt:EncodingInterval>1</tt:EncodingInterval><tt:BitrateLimit>%d</tt:BitrateLimit></tt:RateControl>"+
			"<tt:H264><tt:GovLength>%d</tt:GovLength><tt:H264Profile>Baseline</tt:H264Profile></tt:H264>%s<tt:SessionTimeout>PT60S</tt:SessionTimeout></tt:VideoEncoderConfiguration>",
			p.token, p.name, p.width, p.height, c.cfg.FPS, p.kbps, 2*c.cfg.FPS, multicast) + c.motor("tt:PTZConfiguration")
}

func (c *Camera) wanted(r request, space string) (*profile, *fault) {
	p := findProfile(r.child(space, "ProfileToken").text())
	if p == nil {
		return nil, badValue("ter:NoProfile", "there is no such profile")
	}
	return p, nil
}

func (c *Camera) streamURI(r request, p *profile) string {
	return fmt.Sprintf("rtsp://%s/%s", net.JoinHostPort(strings.Trim(r.host, "[]"), strconv.Itoa(c.cfg.RTSPPort)), p.token)
}

func (c *Camera) snapshotURI(r request, p *profile) (string, *fault) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.faults.noSnapshot {
		return "", &fault{"Receiver", "ter:ActionNotSupported", "", "this camera takes no snapshots", http.StatusInternalServerError}
	}
	return r.base + "/snapshot/" + p.token + ".jpg", nil
}

func mediaURI(uri string) string {
	return "<trt:MediaUri><tt:Uri>" + esc(uri) + "</tt:Uri><tt:InvalidAfterConnect>false</tt:InvalidAfterConnect><tt:InvalidAfterReboot>false</tt:InvalidAfterReboot><tt:Timeout>PT0S</tt:Timeout></trt:MediaUri>"
}

func mediaOps() map[string]operation {
	return map[string]operation{
		"GetServiceCapabilities": {true, func(*Camera, request) (string, *fault) {
			return `<trt:Capabilities SnapshotUri="true"><trt:ProfileCapabilities MaximumNumberOfProfiles="2"/><trt:StreamingCapabilities RTPMulticast="false" RTP_TCP="true" RTP_RTSP_TCP="true"/></trt:Capabilities>`, nil
		}},
		"GetVideoSources": {false, func(c *Camera, _ request) (string, *fault) {
			return fmt.Sprintf(`<trt:VideoSources token="Sensor_1"><tt:Framerate>%d</tt:Framerate><tt:Resolution><tt:Width>1280</tt:Width><tt:Height>720</tt:Height></tt:Resolution></trt:VideoSources>`, c.cfg.FPS), nil
		}},
		"GetProfiles": {false, func(c *Camera, _ request) (string, *fault) {
			out := ""
			for _, p := range profiles {
				out += "<trt:Profiles " + c.profile(p) + "</trt:Profiles>"
			}
			return out, nil
		}},
		"GetProfile": {false, func(c *Camera, r request) (string, *fault) {
			p, f := c.wanted(r, nsMedia)
			if f != nil {
				return "", f
			}
			return "<trt:Profile " + c.profile(*p) + "</trt:Profile>", nil
		}},
		"GetStreamUri": {false, func(c *Camera, r request) (string, *fault) {
			p, f := c.wanted(r, nsMedia)
			if f != nil {
				return "", f
			}
			setup := r.child(nsMedia, "StreamSetup")
			how := setup.child(nsTypes, "Transport").child(nsTypes, "Protocol").text()
			if setup.child(nsTypes, "Stream").text() != "RTP-Unicast" || !slices.Contains([]string{"UDP", "TCP", "RTSP"}, how) {
				return "", badValue("ter:InvalidStreamSetup", "only unicast over UDP or RTSP is offered")
			}
			return mediaURI(c.streamURI(r, p)), nil
		}},
		"GetSnapshotUri": {false, func(c *Camera, r request) (string, *fault) {
			p, f := c.wanted(r, nsMedia)
			if f != nil {
				return "", f
			}
			uri, f := c.snapshotURI(r, p)
			return mediaURI(uri), f
		}},
	}
}

func media2Ops() map[string]operation {
	return map[string]operation{
		"GetServiceCapabilities": {true, func(*Camera, request) (string, *fault) {
			return `<tr2:Capabilities SnapshotUri="true"><tr2:ProfileCapabilities MaximumNumberOfProfiles="2"/><tr2:StreamingCapabilities RTSPStreaming="true" RTPMulticast="false" RTP_RTSP_TCP="true"/></tr2:Capabilities>`, nil
		}},
		"GetProfiles": {false, func(c *Camera, r request) (string, *fault) {
			var types []string // configurations to include; none unless asked for
			for i := range r.Nodes {
				if r.Nodes[i].XMLName == (xml.Name{Space: nsMedia2, Local: "Type"}) {
					types = append(types, r.Nodes[i].text())
				}
			}
			has := func(t string) bool { return slices.Contains(types, t) || slices.Contains(types, "All") }
			only := r.child(nsMedia2, "Token").text()
			out := ""
			for _, p := range profiles {
				if only != "" && only != p.token {
					continue
				}
				out += fmt.Sprintf(`<tr2:Profiles token="%s" fixed="true"><tr2:Name>%s</tr2:Name>`, p.token, p.name)
				if len(types) > 0 {
					out += "<tr2:Configurations>"
					if has("VideoSource") {
						out += c.source("tr2:VideoSource")
					}
					if has("VideoEncoder") {
						out += fmt.Sprintf(`<tr2:VideoEncoder token="Encoder_%s" GovLength="%d" Profile="Baseline"><tt:Name>%s</tt:Name><tt:UseCount>1</tt:UseCount><tt:Encoding>H264</tt:Encoding>`+
							`<tt:Resolution><tt:Width>%d</tt:Width><tt:Height>%d</tt:Height></tt:Resolution><tt:RateControl ConstantBitRate="false"><tt:FrameRateLimit>%d</tt:FrameRateLimit><tt:BitrateLimit>%d</tt:BitrateLimit></tt:RateControl>`+
							"<tt:Quality>5</tt:Quality></tr2:VideoEncoder>", p.token, 2*c.cfg.FPS, p.name, p.width, p.height, c.cfg.FPS, p.kbps)
					}
					if has("PTZ") {
						out += c.motor("tr2:PTZ")
					}
					out += "</tr2:Configurations>"
				}
				out += "</tr2:Profiles>"
			}
			if out == "" {
				return "", badValue("ter:NoProfile", "there is no such profile")
			}
			return out, nil
		}},
		"GetStreamUri": {false, func(c *Camera, r request) (string, *fault) {
			p, f := c.wanted(r, nsMedia2)
			if f != nil {
				return "", f
			}
			if how := r.child(nsMedia2, "Protocol").text(); how != "RTSP" && how != "RtspUnicast" {
				return "", badValue("ter:InvalidStreamSetup", "only RtspUnicast and RTSP are offered")
			}
			return "<tr2:Uri>" + esc(c.streamURI(r, p)) + "</tr2:Uri>", nil
		}},
		"GetSnapshotUri": {false, func(c *Camera, r request) (string, *fault) {
			p, f := c.wanted(r, nsMedia2)
			if f != nil {
				return "", f
			}
			uri, f := c.snapshotURI(r, p)
			return "<tr2:Uri>" + esc(uri) + "</tr2:Uri>", f
		}},
	}
}

// ---- pan, tilt and zoom ----

// vector reads a PTZVector or PTZSpeed. What it leaves out is reported in
// given and must stay as it is.
func vector(n *node, low float64, spaces [2]string) (v [3]float64, given [3]bool, f *fault) {
	num := func(s string, low float64) float64 {
		x, err := strconv.ParseFloat(s, 64)
		if err != nil || math.IsNaN(x) || x < low || x > 1 {
			f = badValue("ter:InvalidPosition", fmt.Sprintf("%q is outside %g to 1", s, low))
		}
		return x
	}
	for i, name := range []string{"PanTilt", "Zoom"} {
		if s := n.child(nsTypes, name).attr("space"); s != "" && s != spaces[i] {
			return v, given, badValue("ter:SpaceNotSupported", "the space "+s+" is not supported")
		}
	}
	if p := n.child(nsTypes, "PanTilt"); p != nil {
		v[0], v[1] = num(p.attr("x"), -1), num(p.attr("y"), -1)
		given[0], given[1] = true, true
	}
	if z := n.child(nsTypes, "Zoom"); z != nil {
		v[2], given[2] = num(z.attr("x"), low), true
	}
	if n == nil || given == [3]bool{} {
		f = badValue("ter:InvalidPosition", "neither PanTilt nor Zoom is given")
	}
	return v, given, f
}

var durationForm = regexp.MustCompile(`^PT(?:(\d+)H)?(?:(\d+)M)?(?:(\d+(?:\.\d+)?)S)?$`)

func parseDuration(s string) (time.Duration, bool) {
	m := durationForm.FindStringSubmatch(s)
	if m == nil || m[1]+m[2]+m[3] == "" {
		return 0, false
	}
	h, _ := strconv.Atoi(m[1])
	min, _ := strconv.Atoi(m[2])
	sec, _ := strconv.ParseFloat(m[3], 64)
	return time.Duration(h)*time.Hour + time.Duration(min)*time.Minute + time.Duration(sec*float64(time.Second)), true
}

func positionXML(pos [3]float64) string {
	n := normal(pos)
	return fmt.Sprintf(`<tt:PanTilt x="%.5f" y="%.5f" space="%s"/><tt:Zoom x="%.5f" space="%s"/>`, n[0], n[1], spacePosition, n[2], spaceZoom)
}

// ptz makes an operation that needs a profile and holds the camera's lock.
func ptz(run func(c *Camera, r request) (string, *fault)) operation {
	return operation{false, func(c *Camera, r request) (string, *fault) {
		if _, f := c.wanted(r, nsPTZ); f != nil {
			return "", f
		}
		c.mu.Lock()
		defer c.mu.Unlock()
		c.advance()
		return run(c, r)
	}}
}

func (c *Camera) presetAt(token string) int {
	return slices.IndexFunc(c.presets, func(p preset) bool { return p.token == token })
}

func (c *Camera) goTo(pos [3]float64) {
	c.speed, c.target = [3]float64{}, &pos
}

var noPreset = badValue("ter:NoToken", "there is no such preset")

func nodeXML() string {
	two := func(tag, space string) string {
		return "<tt:" + tag + "><tt:URI>" + space + "</tt:URI><tt:XRange><tt:Min>-1</tt:Min><tt:Max>1</tt:Max></tt:XRange><tt:YRange><tt:Min>-1</tt:Min><tt:Max>1</tt:Max></tt:YRange></tt:" + tag + ">"
	}
	one := func(tag, space, low string) string {
		return "<tt:" + tag + "><tt:URI>" + space + "</tt:URI><tt:XRange><tt:Min>" + low + "</tt:Min><tt:Max>1</tt:Max></tt:XRange></tt:" + tag + ">"
	}
	return `<tptz:PTZNode token="Node_1" FixedHomePosition="false"><tt:Name>Node</tt:Name><tt:SupportedPTZSpaces>` +
		two("AbsolutePanTiltPositionSpace", spacePosition) + one("AbsoluteZoomPositionSpace", spaceZoom, "0") +
		two("RelativePanTiltTranslationSpace", spaceMove) + one("RelativeZoomTranslationSpace", spaceMoveZoom, "-1") +
		two("ContinuousPanTiltVelocitySpace", spaceSpeed) + one("ContinuousZoomVelocitySpace", spaceZoomRate, "-1") +
		"</tt:SupportedPTZSpaces><tt:MaximumNumberOfPresets>" + strconv.Itoa(maxPresets) + "</tt:MaximumNumberOfPresets><tt:HomeSupported>true</tt:HomeSupported></tptz:PTZNode>"
}

const maxPresets = 32

func ptzOps() map[string]operation {
	return map[string]operation{
		"GetServiceCapabilities": {true, func(*Camera, request) (string, *fault) {
			return `<tptz:Capabilities MoveStatus="true" StatusPosition="true"/>`, nil
		}},
		"GetNodes": {false, func(*Camera, request) (string, *fault) { return nodeXML(), nil }},
		"GetNode": {false, func(_ *Camera, r request) (string, *fault) {
			if r.child(nsPTZ, "NodeToken").text() != "Node_1" {
				return "", badValue("ter:NoEntity", "there is no such node")
			}
			return nodeXML(), nil
		}},
		"GetConfigurations": {false, func(c *Camera, _ request) (string, *fault) { return c.motor("tptz:PTZConfiguration"), nil }},
		"GetStatus": ptz(func(c *Camera, _ request) (string, *fault) {
			state := "IDLE"
			if c.moving() {
				state = "MOVING"
			}
			return "<tptz:PTZStatus><tt:Position>" + positionXML(c.pos) + "</tt:Position><tt:MoveStatus><tt:PanTilt>" + state + "</tt:PanTilt><tt:Zoom>" + state +
				"</tt:Zoom></tt:MoveStatus><tt:UtcTime>" + c.now().UTC().Format("2006-01-02T15:04:05Z") + "</tt:UtcTime></tptz:PTZStatus>", nil
		}),
		"ContinuousMove": ptz(func(c *Camera, r request) (string, *fault) {
			v, given, f := vector(r.child(nsPTZ, "Velocity"), -1, [2]string{spaceSpeed, spaceZoomRate})
			if f != nil {
				return "", f
			}
			wait := 10 * time.Second
			if t := r.child(nsPTZ, "Timeout"); t != nil {
				var ok bool
				if wait, ok = parseDuration(t.text()); !ok || wait <= 0 || wait > time.Minute {
					return "", badValue("ter:TimeoutNotSupported", "the timeout must be up to a minute")
				}
			}
			c.target = nil
			for i := range v {
				if given[i] {
					c.speed[i] = v[i]
				}
			}
			c.until = c.moved.Add(wait)
			return "", nil
		}),
		"AbsoluteMove": ptz(func(c *Camera, r request) (string, *fault) {
			v, given, f := vector(r.child(nsPTZ, "Position"), 0, [2]string{spacePosition, spaceZoom})
			if f != nil {
				return "", f
			}
			to := normal(c.pos)
			for i := range v {
				if given[i] {
					to[i] = v[i]
				}
			}
			c.goTo(fromNormal(to))
			return "", nil
		}),
		"RelativeMove": ptz(func(c *Camera, r request) (string, *fault) {
			v, _, f := vector(r.child(nsPTZ, "Translation"), -1, [2]string{spaceMove, spaceMoveZoom})
			if f != nil {
				return "", f
			}
			to := normal(c.pos)
			for i, low := range [3]float64{-1, -1, 0} {
				to[i] = min(max(to[i]+v[i], low), 1)
			}
			c.goTo(fromNormal(to))
			return "", nil
		}),
		"Stop": ptz(func(c *Camera, r request) (string, *fault) {
			// Either is stopped unless it is said not to be.
			if r.child(nsPTZ, "PanTilt").text() != "false" {
				c.speed[0], c.speed[1] = 0, 0
			}
			if r.child(nsPTZ, "Zoom").text() != "false" {
				c.speed[2] = 0
			}
			c.target = nil
			return "", nil
		}),
		"GetPresets": ptz(func(c *Camera, _ request) (string, *fault) {
			out := ""
			for _, p := range c.presets {
				out += `<tptz:Preset token="` + p.token + `"><tt:Name>` + esc(p.name) + "</tt:Name><tt:PTZPosition>" + positionXML(p.pos) + "</tt:PTZPosition></tptz:Preset>"
			}
			return out, nil
		}),
		"SetPreset": ptz(func(c *Camera, r request) (string, *fault) {
			name, token := r.child(nsPTZ, "PresetName").text(), r.child(nsPTZ, "PresetToken").text()
			if len(name) > 64 {
				return "", badValue("ter:InvalidPresetName", "the name is too long")
			}
			for _, p := range c.presets {
				if p.name == name && p.token != token {
					return "", badValue("ter:PresetExist", "another preset has that name")
				}
			}
			if token != "" {
				i := c.presetAt(token)
				if i < 0 {
					return "", noPreset
				}
				if c.presets[i].pos = c.pos; name != "" {
					c.presets[i].name = name
				}
			} else {
				if len(c.presets) >= maxPresets {
					return "", &fault{"Receiver", "ter:Action", "ter:TooManyPresets", "no room for another preset", http.StatusInternalServerError}
				}
				c.nextID++
				token = strconv.Itoa(c.nextID)
				if name == "" {
					name = "Preset " + token
				}
				c.presets = append(c.presets, preset{token, name, c.pos})
			}
			return "<tptz:PresetToken>" + token + "</tptz:PresetToken>", nil
		}),
		"RemovePreset": ptz(func(c *Camera, r request) (string, *fault) {
			i := c.presetAt(r.child(nsPTZ, "PresetToken").text())
			if i < 0 {
				return "", noPreset
			}
			c.presets = slices.Delete(c.presets, i, i+1)
			return "", nil
		}),
		"GotoPreset": ptz(func(c *Camera, r request) (string, *fault) {
			i := c.presetAt(r.child(nsPTZ, "PresetToken").text())
			if i < 0 {
				return "", noPreset
			}
			c.goTo(c.presets[i].pos)
			return "", nil
		}),
		"GotoHomePosition": ptz(func(c *Camera, _ request) (string, *fault) { c.goTo(c.home); return "", nil }),
		"SetHomePosition":  ptz(func(c *Camera, _ request) (string, *fault) { c.home = c.pos; return "", nil }),
	}
}

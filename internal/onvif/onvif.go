// Package onvif is a client for network cameras that speak ONVIF: which
// pictures they offer and where, and pan, tilt and zoom. It uses the media
// service of Profile T where a camera has it, and that of Profile S
// otherwise. Requests follow the WSDL files that ONVIF publishes.
package onvif

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha1"
	"crypto/tls"
	"encoding/base64"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/K0I05/signalsmesh/internal/httpauth"
)

const (
	nsDevice = "http://www.onvif.org/ver10/device/wsdl"
	nsMedia  = "http://www.onvif.org/ver10/media/wsdl"
	nsMedia2 = "http://www.onvif.org/ver20/media/wsdl"
	nsPTZ    = "http://www.onvif.org/ver20/ptz/wsdl"
	nsTypes  = "http://www.onvif.org/ver10/schema"
)

// ErrSignIn is what a wrong user name or password leads to.
var ErrSignIn = errors.New("the camera refused the username and password")

// Client talks to one camera.
type Client struct {
	address            *url.URL // of the device service
	username, password string
	http               *http.Client

	mu       sync.Mutex
	services map[string]string // addresses by namespace; nil until connected
	offset   time.Duration     // the camera's clock, less ours
	digest   bool              // signs in over HTTP rather than in the message
}

// ParseAddress reads a camera's address: a host, with or without a port, or
// the whole address of its device service.
func ParseAddress(s string) (*url.URL, error) {
	if !strings.Contains(s, "://") {
		s = "http://" + s
	}
	u, err := url.Parse(s)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" {
		return nil, errors.New("not the address of a camera")
	}
	if u.Path == "" || u.Path == "/" {
		u.Path = "/onvif/device_service"
	}
	return u, nil
}

// New prepares a client; nothing is sent yet.
func New(address *url.URL, username, password string, skipTLSVerify bool) *Client {
	u := *address
	u.User = nil
	return &Client{address: &u, username: username, password: password, http: &http.Client{Timeout: 15 * time.Second,
		Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: skipTLSVerify}, IdleConnTimeout: 30 * time.Second},
		// Following a redirect could hand the sign-in to another host.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
}

// Host is the camera's address as it was given.
func (c *Client) Host() string { return c.address.Host }

// local puts the host that the camera was reached at in an address it gave.
// Cameras give out addresses that don't work from elsewhere, and the sign-in
// must not go to another host.
func (c *Client) local(address string) (*url.URL, error) {
	u, err := url.Parse(strings.TrimSpace(address))
	if err != nil || u.Host == "" {
		return nil, fmt.Errorf("the camera gave a bad address")
	}
	u.User = nil
	host := c.address.Hostname()
	if port := u.Port(); port != "" {
		u.Host = net.JoinHostPort(host, port)
	} else if u.Host = host; strings.Contains(host, ":") {
		u.Host = "[" + host + "]"
	}
	return u, nil
}

func esc(s string) string {
	var b strings.Builder
	xml.EscapeText(&b, []byte(s))
	return b.String()
}

// security is the WS-Security header with the digest of the password.
func (c *Client) security(offset time.Duration) string {
	nonce := make([]byte, 16)
	rand.Read(nonce)
	created := time.Now().Add(offset).UTC().Format("2006-01-02T15:04:05.000Z")
	sum := sha1.Sum([]byte(string(nonce) + created + c.password))
	const wss = "http://docs.oasis-open.org/wss/2004/01/oasis-200401-wss-"
	return `<s:Header><Security s:mustUnderstand="1" xmlns="` + wss + `wssecurity-secext-1.0.xsd"><UsernameToken><Username>` + esc(c.username) +
		`</Username><Password Type="` + wss + `username-token-profile-1.0#PasswordDigest">` + base64.StdEncoding.EncodeToString(sum[:]) +
		`</Password><Nonce EncodingType="` + wss + `soap-message-security-1.0#Base64Binary">` + base64.StdEncoding.EncodeToString(nonce) +
		`</Nonce><Created xmlns="` + wss + `wssecurity-utility-1.0.xsd">` + created + `</Created></UsernameToken></Security></s:Header>`
}

// Fault is an error that the camera answered with.
type Fault struct {
	Reason string
	Codes  []string
}

func (f *Fault) Error() string {
	if f.Reason == "" {
		return "the camera refused: " + strings.Join(f.Codes, " ")
	}
	return "the camera refused: " + f.Reason
}

// call sends a request to the service of a namespace. body is what is in
// the SOAP body, where w is the service's namespace and t that of the types.
// out receives the SOAP body of the answer.
func (c *Client) call(ctx context.Context, space, body string, out any) error {
	c.mu.Lock()
	address, offset, digest := c.services[space], c.offset, c.digest
	c.mu.Unlock()
	if space == nsDevice {
		address = c.address.String()
	}
	if address == "" {
		return errors.New("the camera does not offer that")
	}
	send := func(signed bool, authorization string) (*http.Response, []byte, error) {
		header := ""
		if signed {
			header = c.security(offset)
		}
		msg := `<?xml version="1.0" encoding="UTF-8"?>` + "\n" + `<s:Envelope xmlns:s="http://www.w3.org/2003/05/soap-envelope" xmlns:w="` + space +
			`" xmlns:t="` + nsTypes + `">` + header + "<s:Body>" + body + "</s:Body></s:Envelope>"
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, address, strings.NewReader(msg))
		if err != nil {
			return nil, nil, err
		}
		req.Header.Set("Content-Type", "application/soap+xml; charset=utf-8")
		if authorization != "" {
			req.Header.Set("Authorization", authorization)
		}
		res, err := c.http.Do(req)
		if err != nil {
			var ue *url.Error
			if errors.As(err, &ue) {
				err = ue.Err
			}
			return nil, nil, fmt.Errorf("the camera can't be reached: %w", err)
		}
		defer res.Body.Close()
		b, err := io.ReadAll(io.LimitReader(res.Body, 4<<20))
		return res, b, err
	}
	signIn := c.username != ""
	res, b, err := send(signIn && !digest, "")
	if err != nil {
		return err
	}
	if res.StatusCode == http.StatusUnauthorized && signIn && len(res.Header.Values("WWW-Authenticate")) > 0 {
		u, _ := url.Parse(address)
		authorization, err := httpauth.Answer(res.Header.Values("WWW-Authenticate"), http.MethodPost, u.RequestURI(), c.username, c.password)
		if err != nil {
			return err
		}
		if res, b, err = send(false, authorization); err != nil {
			return err
		}
		if res.StatusCode == http.StatusOK && !digest {
			c.mu.Lock()
			c.digest = true
			c.mu.Unlock()
		}
	}
	if res.StatusCode == http.StatusUnauthorized {
		return ErrSignIn
	}
	var env struct {
		XMLName xml.Name `xml:"Envelope"`
		Body    struct {
			Fault *struct {
				Reason  string   `xml:"Reason>Text"`
				Code    string   `xml:"Code>Value"`
				Sub     string   `xml:"Code>Subcode>Value"`
				SubSub  string   `xml:"Code>Subcode>Subcode>Value"`
				String  string   `xml:"faultstring"` // SOAP 1.1, from some older cameras
				XMLName xml.Name `xml:"Fault"`
			} `xml:"Fault"`
			Inner []byte `xml:",innerxml"`
		} `xml:"Body"`
	}
	d := xml.NewDecoder(bytes.NewReader(b))
	d.CharsetReader = func(_ string, in io.Reader) (io.Reader, error) { return in, nil }
	if err := d.Decode(&env); err != nil {
		if res.StatusCode != http.StatusOK {
			return fmt.Errorf("the camera answered %s", res.Status)
		}
		return errors.New("the answer is not from an ONVIF camera")
	}
	if f := env.Body.Fault; f != nil {
		codes := strings.Fields(f.Code + " " + f.Sub + " " + f.SubSub)
		for _, code := range codes {
			if strings.HasSuffix(code, "NotAuthorized") || strings.HasSuffix(code, "FailedAuthentication") {
				return ErrSignIn
			}
		}
		return &Fault{Reason: strings.TrimSpace(f.Reason + f.String), Codes: codes}
	}
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("the camera answered %s", res.Status)
	}
	if out == nil {
		return nil
	}
	d = xml.NewDecoder(bytes.NewReader(b))
	d.CharsetReader = func(_ string, in io.Reader) (io.Reader, error) { return in, nil }
	return d.Decode(&struct {
		XMLName xml.Name `xml:"Envelope"`
		Body    any      `xml:"Body"`
	}{Body: out})
}

// Connect learns the camera's clock, which signed requests must fit, and
// where its services are.
func (c *Client) Connect(ctx context.Context) error {
	type parts struct {
		Year   int `xml:"Date>Year"`
		Month  int `xml:"Date>Month"`
		Day    int `xml:"Date>Day"`
		Hour   int `xml:"Time>Hour"`
		Minute int `xml:"Time>Minute"`
		Second int `xml:"Time>Second"`
	}
	var when struct {
		UTC parts `xml:"GetSystemDateAndTimeResponse>SystemDateAndTime>UTCDateTime"`
	}
	signedIn := c.username
	c.mu.Lock()
	c.offset = 0
	c.mu.Unlock()
	// This one is asked without signing in, since the time is not known yet.
	err := (&Client{address: c.address, http: c.http}).call(ctx, nsDevice, "<w:GetSystemDateAndTime/>", &when)
	var refused *Fault
	if err != nil && !errors.Is(err, ErrSignIn) && !errors.As(err, &refused) {
		return err
	}
	if t := when.UTC; t.Year > 1970 && signedIn != "" {
		at := time.Date(t.Year, time.Month(t.Month), t.Day, t.Hour, t.Minute, t.Second, 0, time.UTC)
		c.mu.Lock()
		c.offset = time.Until(at)
		c.mu.Unlock()
	}
	found := map[string]string{}
	add := func(space, address string) {
		if u, err := c.local(address); err == nil {
			found[space] = u.String()
		}
	}
	var list struct {
		Services []struct {
			Namespace string
			XAddr     string
		} `xml:"GetServicesResponse>Service"`
	}
	err = c.call(ctx, nsDevice, "<w:GetServices><w:IncludeCapability>false</w:IncludeCapability></w:GetServices>", &list)
	for _, s := range list.Services {
		add(strings.TrimSpace(s.Namespace), s.XAddr)
	}
	if found[nsMedia] == "" && found[nsMedia2] == "" { // older cameras
		var caps struct {
			Media string `xml:"GetCapabilitiesResponse>Capabilities>Media>XAddr"`
			PTZ   string `xml:"GetCapabilitiesResponse>Capabilities>PTZ>XAddr"`
		}
		err = c.call(ctx, nsDevice, "<w:GetCapabilities><w:Category>All</w:Category></w:GetCapabilities>", &caps)
		add(nsMedia, caps.Media)
		add(nsPTZ, caps.PTZ)
	}
	if found[nsMedia] == "" && found[nsMedia2] == "" {
		if err == nil {
			err = errors.New("the camera offers no video over ONVIF")
		}
		return err
	}
	c.mu.Lock()
	c.services = found
	c.mu.Unlock()
	return nil
}

func (c *Client) has(space string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.services[space] != ""
}

// Info is what the camera says it is.
type Info struct{ Manufacturer, Model, FirmwareVersion string }

// Info asks the camera what it is.
func (c *Client) Info(ctx context.Context) (Info, error) {
	var out struct {
		Info Info `xml:"GetDeviceInformationResponse"`
	}
	err := c.call(ctx, nsDevice, "<w:GetDeviceInformation/>", &out)
	return out.Info, err
}

// Profile is one way the camera offers its picture.
type Profile struct {
	Token, Name   string
	Encoding      string // H264, H265, JPEG, ...
	Width, Height int
	FPS           float64
	PTZ           bool // can be moved
}

type encoder struct {
	Encoding string
	Width    int     `xml:"Resolution>Width"`
	Height   int     `xml:"Resolution>Height"`
	FPS      float64 `xml:"RateControl>FrameRateLimit"`
}

type present struct {
	Token string `xml:"token,attr"`
}

func makeProfile(token, name string, e *encoder, ptz *present) Profile {
	p := Profile{Token: token, Name: name, PTZ: ptz != nil}
	if e != nil {
		p.Encoding, p.Width, p.Height, p.FPS = strings.ToUpper(e.Encoding), e.Width, e.Height, e.FPS
	}
	return p
}

// Profiles lists the pictures the camera offers, usually the best first.
func (c *Client) Profiles(ctx context.Context) ([]Profile, error) {
	var out []Profile
	var err error
	if c.has(nsMedia2) {
		var got struct {
			Profiles []struct {
				Token   string `xml:"token,attr"`
				Name    string
				Encoder *encoder `xml:"Configurations>VideoEncoder"`
				PTZ     *present `xml:"Configurations>PTZ"`
			} `xml:"GetProfilesResponse>Profiles"`
		}
		err = c.call(ctx, nsMedia2, "<w:GetProfiles><w:Type>VideoEncoder</w:Type><w:Type>PTZ</w:Type></w:GetProfiles>", &got)
		for _, p := range got.Profiles {
			if p.Encoder != nil {
				out = append(out, makeProfile(p.Token, p.Name, p.Encoder, p.PTZ))
			}
		}
	}
	if len(out) == 0 && c.has(nsMedia) {
		var got struct {
			Profiles []struct {
				Token   string `xml:"token,attr"`
				Name    string
				Encoder *encoder `xml:"VideoEncoderConfiguration"`
				PTZ     *present `xml:"PTZConfiguration"`
			} `xml:"GetProfilesResponse>Profiles"`
		}
		err = c.call(ctx, nsMedia, "<w:GetProfiles/>", &got)
		for _, p := range got.Profiles {
			if p.Encoder != nil {
				out = append(out, makeProfile(p.Token, p.Name, p.Encoder, p.PTZ))
			}
		}
		if err == nil {
			// The first media service is being used from here on.
			c.mu.Lock()
			delete(c.services, nsMedia2)
			c.mu.Unlock()
		}
	}
	if err == nil && len(out) == 0 {
		err = errors.New("the camera has no profile with video")
	}
	return out, err
}

func (c *Client) uri(ctx context.Context, body2, body1 string) (*url.URL, error) {
	var out struct {
		New string `xml:"GetStreamUriResponse>Uri"`
		Old string `xml:"GetStreamUriResponse>MediaUri>Uri"`
		Sn2 string `xml:"GetSnapshotUriResponse>Uri"`
		Sn1 string `xml:"GetSnapshotUriResponse>MediaUri>Uri"`
	}
	var err error
	if c.has(nsMedia2) {
		err = c.call(ctx, nsMedia2, body2, &out)
	} else {
		err = c.call(ctx, nsMedia, body1, &out)
	}
	if err != nil {
		return nil, err
	}
	return c.local(out.New + out.Old + out.Sn2 + out.Sn1)
}

// StreamURI is where a profile's video is served over RTSP.
func (c *Client) StreamURI(ctx context.Context, profile string) (*url.URL, error) {
	token := "<w:ProfileToken>" + esc(profile) + "</w:ProfileToken>"
	return c.uri(ctx, "<w:GetStreamUri><w:Protocol>RTSP</w:Protocol>"+token+"</w:GetStreamUri>",
		"<w:GetStreamUri><w:StreamSetup><t:Stream>RTP-Unicast</t:Stream><t:Transport><t:Protocol>RTSP</t:Protocol></t:Transport></w:StreamSetup>"+token+"</w:GetStreamUri>")
}

// SnapshotURI is where a still picture is served over HTTP.
func (c *Client) SnapshotURI(ctx context.Context, profile string) (*url.URL, error) {
	body := "<w:GetSnapshotUri><w:ProfileToken>" + esc(profile) + "</w:ProfileToken></w:GetSnapshotUri>"
	return c.uri(ctx, body, body)
}

// ---- pan, tilt and zoom ----

// Preset is a stored position.
type Preset struct {
	Token string `json:"token"`
	Name  string `json:"name"`
}

func (c *Client) ptz(ctx context.Context, name, profile, rest string, out any) error {
	return c.call(ctx, nsPTZ, "<w:"+name+"><w:ProfileToken>"+esc(profile)+"</w:ProfileToken>"+rest+"</w:"+name+">", out)
}

func number(f float64) string { return strconv.FormatFloat(f, 'f', 3, 64) }

// Move turns the camera at a speed from -1 to 1 each way (right, up and in
// are positive) until Stop, or until the time is over. What is 0 is left out
// unless all are, since not every camera moves every way.
func (c *Client) Move(ctx context.Context, profile string, pan, tilt, zoom float64, d time.Duration) error {
	v := ""
	if pan != 0 || tilt != 0 {
		v += `<t:PanTilt x="` + number(pan) + `" y="` + number(tilt) + `"/>`
	}
	if zoom != 0 {
		v += `<t:Zoom x="` + number(zoom) + `"/>`
	}
	if v == "" {
		return c.Stop(ctx, profile)
	}
	return c.ptz(ctx, "ContinuousMove", profile, "<w:Velocity>"+v+"</w:Velocity><w:Timeout>PT"+number(d.Seconds())+"S</w:Timeout>", nil)
}

// Stop ends all movement.
func (c *Client) Stop(ctx context.Context, profile string) error {
	return c.ptz(ctx, "Stop", profile, "<w:PanTilt>true</w:PanTilt><w:Zoom>true</w:Zoom>", nil)
}

// Home turns the camera to its home position.
func (c *Client) Home(ctx context.Context, profile string) error {
	return c.ptz(ctx, "GotoHomePosition", profile, "", nil)
}

// Presets lists the stored positions.
func (c *Client) Presets(ctx context.Context, profile string) ([]Preset, error) {
	var got struct {
		Presets []struct {
			Token string `xml:"token,attr"`
			Name  string
		} `xml:"GetPresetsResponse>Preset"`
	}
	err := c.ptz(ctx, "GetPresets", profile, "", &got)
	out := []Preset{}
	for _, p := range got.Presets {
		if p.Name == "" {
			p.Name = "Preset " + p.Token
		}
		out = append(out, Preset(p))
	}
	return out, err
}

func presetToken(token string) string { return "<w:PresetToken>" + esc(token) + "</w:PresetToken>" }

// GotoPreset turns the camera to a stored position.
func (c *Client) GotoPreset(ctx context.Context, profile, token string) error {
	return c.ptz(ctx, "GotoPreset", profile, presetToken(token), nil)
}

// SavePreset stores where the camera points now.
func (c *Client) SavePreset(ctx context.Context, profile, name string) error {
	return c.ptz(ctx, "SetPreset", profile, "<w:PresetName>"+esc(name)+"</w:PresetName>", nil)
}

// RemovePreset deletes a stored position.
func (c *Client) RemovePreset(ctx context.Context, profile, token string) error {
	return c.ptz(ctx, "RemovePreset", profile, presetToken(token), nil)
}

package onvif

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/K0I05/signalsmesh/internal/camsim"
)

func TestParseAddress(t *testing.T) {
	for in, want := range map[string]string{
		"192.168.1.60":                      "http://192.168.1.60/onvif/device_service",
		"cam.lan:8000":                      "http://cam.lan:8000/onvif/device_service",
		"https://cam.lan/":                  "https://cam.lan/onvif/device_service",
		"http://192.168.1.60:80/onvif/dev2": "http://192.168.1.60:80/onvif/dev2",
		"http://":                           "", "rtsp://cam.lan": "", "": "",
	} {
		u, err := ParseAddress(in)
		if (err != nil) != (want == "") || (err == nil && u.String() != want) {
			t.Errorf("%q: %v %v", in, u, err)
		}
	}
}

// simulated starts a simulated camera, which shares no code with the client.
func simulated(t *testing.T, c camsim.Config) (*camsim.Camera, *httptest.Server) {
	t.Helper()
	cam, err := camsim.New(c)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(cam.Handler())
	t.Cleanup(srv.Close)
	return cam, srv
}

func client(t *testing.T, srv *httptest.Server, password string) *Client {
	t.Helper()
	u, err := ParseAddress(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	return New(u, "admin", password, false)
}

func TestCamera(t *testing.T) {
	for name, media2 := range map[string]bool{"Profile S": false, "Profile T": true} {
		t.Run(name, func(t *testing.T) {
			ctx := t.Context()
			cam, srv := simulated(t, camsim.Config{Name: "a", Media2: media2, Username: "admin", Password: "p<&>s", RTSPPort: 8554})
			// Its clock is off, and it gives out an address of another network.
			cam.Do(camsim.Action{Do: "clockOffset", Value: -7200})
			cam.Do(camsim.Action{Do: "goodAddress", On: false})
			c := client(t, srv, "p<&>s")
			if err := c.Connect(ctx); err != nil {
				t.Fatal(err)
			}
			ps, err := c.Profiles(ctx)
			if err != nil || len(ps) != 2 || ps[0].Encoding != "H264" || ps[0].Width != 1280 || !ps[0].PTZ {
				t.Fatalf("%+v %v", ps, err)
			}
			stream, err := c.StreamURI(ctx, ps[1].Token)
			if err != nil || stream.Host != "127.0.0.1:8554" || stream.Scheme != "rtsp" {
				t.Fatalf("%v %v", stream, err)
			}
			if u, err := c.SnapshotURI(ctx, ps[0].Token); err != nil || !strings.HasPrefix(u.String(), srv.URL) {
				t.Fatalf("%v %v", u, err)
			}
			if i, err := c.Info(ctx); err != nil || i.Model == "" {
				t.Fatalf("%+v %v", i, err)
			}

			before := cam.State()
			if err := c.Move(ctx, ps[0].Token, 1, 0, 0, time.Minute); err != nil {
				t.Fatal(err)
			}
			time.Sleep(100 * time.Millisecond)
			if s := cam.State(); !s.Moving || s.Pan <= before.Pan || s.Tilt != before.Tilt {
				t.Errorf("%+v", s)
			}
			if err := c.Stop(ctx, ps[0].Token); err != nil || cam.State().Moving {
				t.Errorf("it does not stop: %v", err)
			}
			if err := c.SavePreset(ctx, ps[0].Token, `Gate "B" & yard`); err != nil {
				t.Fatal(err)
			}
			list, err := c.Presets(ctx, ps[0].Token)
			if err != nil || list[len(list)-1].Name != `Gate "B" & yard` {
				t.Fatalf("%+v %v", list, err)
			}
			if err := c.GotoPreset(ctx, ps[0].Token, list[0].Token); err != nil || !cam.State().Moving {
				t.Error("it does not turn to a preset", err)
			}
			if err := c.RemovePreset(ctx, ps[0].Token, list[len(list)-1].Token); err != nil {
				t.Error(err)
			}
			if err := c.Home(ctx, ps[0].Token); err != nil {
				t.Error(err)
			}
			if _, err := c.StreamURI(ctx, "nothing"); err == nil || !strings.Contains(err.Error(), "no such profile") {
				t.Error(err)
			}

			if err := client(t, srv, "wrong").Connect(ctx); err != ErrSignIn {
				// The list of services may be open to all; then the profiles are not.
				bad := client(t, srv, "wrong")
				bad.Connect(ctx)
				if _, err := bad.Profiles(ctx); err != ErrSignIn {
					t.Errorf("a wrong password: %v", err)
				}
			}
		})
	}
}

// Some cameras want the sign-in over HTTP and ignore the one in the message.
func TestSignInOverHTTP(t *testing.T) {
	asked := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.Header.Get("Authorization"), "Digest ") {
			asked++
			w.Header().Set("WWW-Authenticate", `Digest realm="cam", nonce="n", qop="auth"`)
			w.WriteHeader(401)
			return
		}
		w.Write([]byte(`<e:Envelope xmlns:e="http://www.w3.org/2003/05/soap-envelope"><e:Body><GetDeviceInformationResponse><Model>X</Model></GetDeviceInformationResponse></e:Body></e:Envelope>`))
	}))
	defer srv.Close()
	if i, err := client(t, srv, "p").Info(t.Context()); err != nil || i.Model != "X" || asked != 1 {
		t.Fatal(i, err, asked)
	}
	open := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("<html>router</html>")) }))
	defer open.Close()
	if err := client(t, open, "p").Connect(t.Context()); err == nil {
		t.Error("a web page is not a camera")
	}
}

func TestMatches(t *testing.T) {
	answer := `<s:Envelope xmlns:s="http://www.w3.org/2003/05/soap-envelope"><s:Header><RelatesTo>uuid:abc</RelatesTo></s:Header><s:Body><ProbeMatches><ProbeMatch>
		<Scopes>onvif://www.onvif.org/type/ptz onvif://www.onvif.org/name/North%20Gate onvif://www.onvif.org/hardware/M1</Scopes>
		<XAddrs>http://[fe80::1]/onvif/device_service http://10.0.0.9/onvif/device_service</XAddrs></ProbeMatch></ProbeMatches></s:Body></s:Envelope>`
	got := matches([]byte(answer), "abc")
	if len(got) != 1 || got[0] != (Found{"http://10.0.0.9/onvif/device_service", "North Gate", "M1"}) {
		t.Errorf("%+v", got)
	}
	if matches([]byte(answer), "other") != nil {
		t.Error("the answer to another search")
	}
}

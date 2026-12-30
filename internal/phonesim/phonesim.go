// Package phonesim plays a phone service and the phones of a few people, to
// try calls about alarms without an account and without costs. It answers the
// requests that package phone makes.
package phonesim

import (
	"bytes"
	"crypto/rand"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

//go:embed page.html
var page []byte

const keep = 500 // items

// Item is a text message or a call.
type Item struct {
	SID    string    `json:"sid"`
	Way    string    `json:"way"` // text or call
	From   string    `json:"from"`
	To     string    `json:"to"`
	Body   string    `json:"body"`
	Status string    `json:"status"`
	At     time.Time `json:"at"`
	In     bool      `json:"in"`    // written on one of the phones
	Lines  []string  `json:"lines"` // what a call has said so far
	Keys   bool      `json:"keys"`  // the call waits for a key
	press  string
	until  time.Time // rings
}

// Server is a phone service with its phones.
type Server struct {
	Now    func() time.Time
	Absent map[string]bool // numbers that never pick up
	HTTP   *http.Client    // tells the caller which key was pressed
	mu     sync.Mutex
	items  []*Item
}

// New returns a service on which nothing happened yet.
func New() *Server {
	return &Server{Now: time.Now, Absent: map[string]bool{}, HTTP: &http.Client{Timeout: 10 * time.Second}}
}

func sid(prefix string) string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return prefix + hex.EncodeToString(b)
}

// tick has calls that nobody answered end. s.mu is held.
func (s *Server) tick() {
	now := s.Now()
	for _, x := range s.items {
		if x.Status == "ringing" && !now.Before(x.until) {
			x.Status = "no-answer"
		}
	}
	if n := len(s.items) - keep; n > 0 {
		s.items = slices.Delete(s.items, 0, n)
	}
}

func (s *Server) find(id string) *Item {
	i := slices.IndexFunc(s.items, func(x *Item) bool { return x.SID == id })
	if i < 0 {
		return nil
	}
	return s.items[i]
}

// Items returns what happened, oldest first.
func (s *Server) Items() []Item {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.tick()
	out := make([]Item, len(s.items))
	for i, x := range s.items {
		out[i] = *x
	}
	return out
}

// Write has a person answer by text message.
func (s *Server) Write(from, to, body string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.items = append(s.items, &Item{SID: sid("SM"), Way: "text", From: from, To: to, Body: body, Status: "received", At: s.Now(), In: true})
}

// run reads the parts of a script.
func (x *Item) run(script string) {
	x.Keys, x.press = false, ""
	d := xml.NewDecoder(strings.NewReader(script))
	in := false
	for {
		t, err := d.Token()
		if err != nil {
			break
		}
		switch t := t.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "Say":
				in = true
			case "Gather":
				if x.press != "" {
					return // it only repeats itself
				}
				for _, a := range t.Attr {
					if a.Name.Local == "action" {
						x.Keys, x.press = true, a.Value
					}
				}
			}
		case xml.EndElement:
			in = in && t.Name.Local != "Say"
		case xml.CharData:
			if in && (len(x.Lines) == 0 || x.Lines[len(x.Lines)-1] != string(t)) {
				x.Lines = append(x.Lines, string(t))
			}
		}
	}
}

// Act has a person pick up (answer), refuse (decline), hang up or press a key.
func (s *Server) Act(id, what string) error {
	s.mu.Lock()
	s.tick()
	x := s.find(id)
	if x == nil || x.Way != "call" {
		s.mu.Unlock()
		return fmt.Errorf("there is no such call")
	}
	switch {
	case what == "answer" && x.Status == "ringing":
		x.Status = "in-progress"
		x.run(x.Body)
	case what == "decline" && x.Status == "ringing":
		x.Status = "busy"
	case what == "hangup" && x.Status == "in-progress":
		x.Status, x.Keys = "completed", false
	case len(what) == 1 && strings.Contains("0123456789*#", what) && x.Status == "in-progress" && x.Keys:
		to, form := x.press, url.Values{"CallSid": {x.SID}, "From": {x.From}, "To": {x.To}, "Digits": {what}, "CallStatus": {"in-progress"}}
		x.Keys = false
		s.mu.Unlock()
		res, err := s.HTTP.PostForm(to, form)
		if err != nil {
			return err
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(io.LimitReader(res.Body, 64<<10))
		s.mu.Lock()
		defer s.mu.Unlock()
		if res.StatusCode != http.StatusOK {
			x.Lines = append(x.Lines, "An application error has occurred. Goodbye.")
			x.Status = "completed"
			return fmt.Errorf("the server answered %d", res.StatusCode)
		}
		if x.run(string(b)); !x.Keys {
			x.Status = "completed"
		}
		return nil
	default:
		s.mu.Unlock()
		return fmt.Errorf("the call is %s", x.Status)
	}
	s.mu.Unlock()
	return nil
}

func (x *Item) json() map[string]any {
	at := x.At.UTC().Format(time.RFC1123Z)
	out := map[string]any{"sid": x.SID, "status": x.Status, "from": x.From, "to": x.To, "date_created": at, "direction": "outbound-api"}
	if x.Way == "text" {
		out["body"], out["date_sent"], out["error_code"], out["error_message"] = x.Body, at, nil, nil
	}
	if x.In {
		out["direction"] = "inbound"
	}
	return out
}

func reply(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

// Handler serves the requests of the service, and a page with the phones.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	api := func(pattern string, h func(w http.ResponseWriter, r *http.Request)) {
		method, path, _ := strings.Cut(pattern, " ")
		mux.HandleFunc(method+" /2010-04-01/Accounts/{account}/"+path, func(w http.ResponseWriter, r *http.Request) {
			if _, token, ok := r.BasicAuth(); !ok || token == "" {
				reply(w, http.StatusUnauthorized, map[string]any{"code": 20003, "message": "Authenticate", "status": 401})
				return
			}
			s.mu.Lock()
			defer s.mu.Unlock()
			s.tick()
			h(w, r)
		})
	}
	add := func(way string) func(w http.ResponseWriter, r *http.Request) {
		return func(w http.ResponseWriter, r *http.Request) {
			to, body, now := r.FormValue("To"), r.FormValue("Body"), s.Now()
			x := &Item{SID: sid("SM"), Way: way, From: r.FormValue("From"), To: to, Body: body, Status: "delivered", At: now}
			if way == "call" {
				seconds, _ := strconv.Atoi(r.FormValue("Timeout"))
				x.SID, x.Body, x.Status, x.until = sid("CA"), r.FormValue("Twiml"), "ringing", now.Add(time.Duration(max(seconds, 5))*time.Second)
				if s.Absent[to] {
					x.until = now.Add(min(8*time.Second, x.until.Sub(now)))
				}
			}
			if !strings.HasPrefix(to, "+") || x.Body == "" {
				reply(w, http.StatusBadRequest, map[string]any{"code": 21211, "message": "Invalid 'To' Phone Number", "status": 400})
				return
			}
			s.items = append(s.items, x)
			reply(w, http.StatusCreated, x.json())
		}
	}
	get := func(w http.ResponseWriter, r *http.Request) {
		if x := s.find(strings.TrimSuffix(r.PathValue("sid"), ".json")); x != nil {
			reply(w, http.StatusOK, x.json())
			return
		}
		reply(w, http.StatusNotFound, map[string]any{"code": 20404, "message": "The requested resource was not found", "status": 404})
	}
	api("POST Messages.json", add("text"))
	api("POST Calls.json", add("call"))
	api("GET Messages/{sid}", get)
	api("GET Calls/{sid}", get)
	api("GET Messages.json", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		list := []any{}
		for _, x := range slices.Backward(s.items) {
			if x.Way == "text" && (q.Get("To") == "" || q.Get("To") == x.To) && x.At.UTC().Format(time.DateOnly) >= q.Get("DateSent>") {
				list = append(list, x.json())
			}
		}
		reply(w, http.StatusOK, map[string]any{"messages": list})
	})
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = io.Copy(w, bytes.NewReader(page))
	})
	mux.HandleFunc("GET /items", func(w http.ResponseWriter, _ *http.Request) { reply(w, http.StatusOK, s.Items()) })
	mux.HandleFunc("POST /act", func(w http.ResponseWriter, r *http.Request) {
		var in struct{ SID, What, From, To, Body string }
		// Another web page cannot send this type without being asked first.
		if r.Header.Get("Content-Type") != "application/json" || json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&in) != nil {
			reply(w, http.StatusBadRequest, map[string]string{"error": "not understood"})
			return
		}
		if in.What == "text" {
			s.Write(in.From, in.To, in.Body)
		} else if err := s.Act(in.SID, in.What); err != nil {
			reply(w, http.StatusConflict, map[string]string{"error": err.Error()})
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	return mux
}

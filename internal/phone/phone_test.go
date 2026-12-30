package phone

import (
	"encoding/xml"
	"strings"
	"testing"
)

func TestScript(t *testing.T) {
	s := Script(`Heat & "smoke" <1>`+strings.Repeat("x", 5000), "https://example.com/a?b=1&c=2")
	if len(s) > 4000 {
		t.Errorf("%d characters", len(s))
	}
	if err := xml.Unmarshal([]byte(s), new(struct{})); err != nil || strings.Count(s, "<Gather action=") != 2 || !strings.Contains(s, "Heat &amp; ") {
		t.Errorf("%v\n%s", err, s)
	}
	if s = Script("Fan stopped.", ""); strings.Contains(s, "Gather") || !strings.Contains(s, "Answer the text message with 1") {
		t.Error(s)
	}
}

func TestTakes(t *testing.T) {
	for in, want := range map[string]bool{"1": true, " 1.": true, "OK, going": true, "Yes!": true, "Oui": true, "10": false, "": false, "no": false, "what is it?": false, "1902": false} {
		if Takes(in) != want {
			t.Errorf("%q: %v", in, !want)
		}
	}
}

func TestService(t *testing.T) {
	s := Service{Account: "AC" + strings.Repeat("0", 32), From: "+1 (902) 555-0100"}
	if err := s.Validate(); err != nil || s.From != "+19025550100" {
		t.Errorf("%v %+v", err, s)
	}
	s.URL = "https://user:pass@example.com"
	if s.Validate() == nil {
		t.Error("a password in the address")
	}
}

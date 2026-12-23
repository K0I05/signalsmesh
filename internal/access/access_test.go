package access

import (
	"testing"
	"time"

	"github.com/K0I05/signalsmesh/internal/model"
)

var (
	now     = time.Date(2027, 3, 1, 12, 0, 0, 0, time.UTC)
	thermo  = model.Resource{ID: "dev-1", Kind: model.KindDevice, OwnerWorkspace: "installer", Labels: map[string]string{"site": "hangar-7", "model": "th-200"}}
	elsewhr = model.Resource{ID: "dev-2", Kind: model.KindDevice, OwnerWorkspace: "installer", Labels: map[string]string{"site": "dock-2"}}
	acme    = Principal{UserID: "u-acme", Workspaces: []string{"acme"}}
)

func tp(t time.Time) *time.Time { return &t }

func siteGrant() Grant {
	return Grant{
		ID: "g1", OwnerWorkspace: "installer",
		Selector:    &Selector{Kind: model.KindDevice, Labels: map[string]string{"site": "hangar-7"}},
		GranteeKind: GranteeWorkspace, GranteeID: "acme",
		Permissions: []Permission{PermReadData},
		Streams:     []string{"temperature"},
		DataFrom:    tp(time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)),
		ExpiresAt:   tp(time.Date(2027, 12, 31, 0, 0, 0, 0, time.UTC)),
	}
}

func commandGrant() Grant {
	g := siteGrant()
	g.Streams = nil
	g.Permissions = []Permission{PermReadData, PermCommand}
	return g
}

func TestDecide(t *testing.T) {
	chain := []string{"installer", "root"}
	cases := []struct {
		name   string
		p      Principal
		req    Request
		grants []Grant
		want   bool
		reason string
	}{
		{"owner sees everything", Principal{Workspaces: []string{"installer"}}, Request{Resource: thermo, Permission: PermManage, Now: now}, nil, true, "owner"},
		{"ancestor workspace sees child", Principal{Workspaces: []string{"root"}}, Request{Resource: thermo, Permission: PermCommand, Now: now}, nil, true, "owner"},
		{"stranger without grant", acme, Request{Resource: thermo, Permission: PermView, Now: now}, nil, false, "no matching grant"},
		{"selector grant reads allowed stream", acme, Request{Resource: thermo, Permission: PermReadData, Stream: "temperature", Now: now}, []Grant{siteGrant()}, true, "grant"},
		{"stream outside scope", acme, Request{Resource: thermo, Permission: PermReadData, Stream: "door_code", Now: now}, []Grant{siteGrant()}, false, "no matching grant"},
		{"grant implies view", acme, Request{Resource: thermo, Permission: PermView, Now: now}, []Grant{siteGrant()}, true, "grant"},
		{"permission not granted", acme, Request{Resource: thermo, Permission: PermCommand, Now: now}, []Grant{siteGrant()}, false, "no matching grant"},
		{"viewer cannot command through a workspace grant", acme, Request{Resource: thermo, Permission: PermCommand, Now: now}, []Grant{commandGrant()}, false, "no matching grant"},
		{"viewer still reads through it", acme, Request{Resource: thermo, Permission: PermReadData, Now: now}, []Grant{commandGrant()}, true, "grant"},
		{"editor commands through it", Principal{UserID: "u2", Workspaces: []string{"acme"}, Editors: []string{"acme"}}, Request{Resource: thermo, Permission: PermCommand, Now: now}, []Grant{commandGrant()}, true, "grant"},
		{"editor elsewhere does not count", Principal{UserID: "u2", Workspaces: []string{"acme", "other"}, Editors: []string{"other"}}, Request{Resource: thermo, Permission: PermCommand, Now: now}, []Grant{commandGrant()}, false, "no matching grant"},
		{"grant to the person needs no role", Principal{UserID: "u2"}, Request{Resource: thermo, Permission: PermCommand, Now: now}, []Grant{func() Grant { g := commandGrant(); g.GranteeKind, g.GranteeID = GranteeUser, "u2"; return g }()}, true, "grant"},
		{"device not in selector", acme, Request{Resource: elsewhr, Permission: PermView, Now: now}, []Grant{siteGrant()}, false, "no matching grant"},
		{"expired grant", acme, Request{Resource: thermo, Permission: PermView, Now: time.Date(2028, 1, 1, 0, 0, 0, 0, time.UTC)}, []Grant{siteGrant()}, false, "no matching grant"},
		{"revoked grant", acme, Request{Resource: thermo, Permission: PermView, Now: now}, []Grant{func() Grant { g := siteGrant(); g.RevokedAt = tp(now.Add(-time.Hour)); return g }()}, false, "no matching grant"},
		{"cannot grant what you do not own", acme, Request{Resource: thermo, Permission: PermView, Now: now}, []Grant{func() Grant { g := siteGrant(); g.OwnerWorkspace = "acme"; return g }()}, false, "no matching grant"},
		{"public link", Principal{Public: true}, Request{Resource: thermo, Permission: PermView, Now: now}, []Grant{{ID: "pub", OwnerWorkspace: "installer", ResourceID: "dev-1", GranteeKind: GranteePublic, Permissions: []Permission{PermView}}}, true, "grant"},
		{"public link cannot use workspace grant", Principal{Public: true, Workspaces: []string{"acme"}}, Request{Resource: thermo, Permission: PermView, Now: now}, []Grant{siteGrant()}, false, "no matching grant"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			d := Decide(c.p, c.req, chain, c.grants)
			if d.Allowed != c.want || d.Reason != c.reason {
				t.Fatalf("got allowed=%v reason=%q, want %v %q", d.Allowed, d.Reason, c.want, c.reason)
			}
		})
	}
}

func TestDataWindowPrefersWidestGrant(t *testing.T) {
	narrow := siteGrant()
	wide := siteGrant()
	wide.ID = "g2"
	wide.DataFrom = nil
	d := Decide(acme, Request{Resource: thermo, Permission: PermReadData, Stream: "temperature", Now: now}, []string{"installer"}, []Grant{narrow, wide})
	if !d.Allowed || d.GrantID != "g2" || !d.DataFrom.IsZero() {
		t.Fatalf("want unlimited history from g2, got %+v", d)
	}
}

func TestEmptySelectorMatchesNothing(t *testing.T) {
	if (Selector{}).Matches(thermo) {
		t.Fatal("empty selector must not match")
	}
}

func TestAncestors(t *testing.T) {
	parents := map[string]string{"site": "client", "client": "installer"}
	got := Ancestors("site", func(id string) (string, bool) { p, ok := parents[id]; return p, ok })
	if len(got) != 3 || got[0] != "site" || got[2] != "installer" {
		t.Fatalf("got %v", got)
	}
}

func TestCheckNarrower(t *testing.T) {
	parent := siteGrant()
	parent.Reshare = true
	ok := siteGrant()
	ok.Selector = &Selector{Kind: model.KindDevice, Labels: map[string]string{"site": "hangar-7", "zone": "a"}}
	lookup := func(id string) (model.Resource, bool) {
		if id == thermo.ID {
			return thermo, true
		}
		return model.Resource{}, false
	}
	if err := CheckNarrower(ok, parent, lookup); err != nil {
		t.Fatalf("narrower selector should pass: %v", err)
	}
	one := siteGrant()
	one.Selector, one.ResourceID = nil, thermo.ID
	if err := CheckNarrower(one, parent, lookup); err != nil {
		t.Fatalf("covered resource should pass: %v", err)
	}
	bad := map[string]func(g *Grant){
		"not reshareable": func(g *Grant) {},
		"wider selector": func(g *Grant) {
			g.Selector = &Selector{Kind: model.KindDevice, Labels: map[string]string{"model": "th-200"}}
		},
		"extra permission": func(g *Grant) { g.Permissions = []Permission{PermCommand} },
		"extra stream":     func(g *Grant) { g.Streams = []string{"door_code"} },
		"all streams":      func(g *Grant) { g.Streams = nil },
		"earlier data":     func(g *Grant) { g.DataFrom = tp(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)) },
		"no expiry":        func(g *Grant) { g.ExpiresAt = nil },
		"uncovered device": func(g *Grant) { g.Selector, g.ResourceID = nil, elsewhr.ID },
		"different owner":  func(g *Grant) { g.OwnerWorkspace = "other" },
	}
	for name, mutate := range bad {
		g := siteGrant()
		mutate(&g)
		p := parent
		if name == "not reshareable" {
			p.Reshare = false
		}
		if err := CheckNarrower(g, p, lookup); err == nil {
			t.Errorf("%s: expected an error", name)
		}
	}
}

package model

import "testing"

func TestPages(t *testing.T) {
	type opts = map[string]any
	// site -> building -> device
	spec := func(change func(*DashboardSpec)) *DashboardSpec {
		s := &DashboardSpec{
			Pages: []DashboardPage{{ID: "site", Name: "Site"}, {ID: "building", Name: "Building", Hidden: true}},
			Variables: []DashboardVariable{
				{Name: "building", Labels: map[string]string{"kind": "pump"}, By: "building"},
				{Name: "device", Labels: map[string]string{"building": "$building"}},
			},
			Widgets: []Widget{
				{ID: "a", Type: WidgetTable, W: 4, H: 3, Source: WidgetSource{Labels: map[string]string{"kind": "pump"}},
					Options: opts{"groupBy": "building", "fn": "max"}, Open: &PageLink{Page: "building"}},
				{ID: "b", Type: WidgetDiagram, Page: "building", W: 4, H: 3, Source: WidgetSource{Variable: "device"},
					Options: opts{"svg": "<svg/>", "clicks": []any{opts{"element": "x", "page": "site", "set": opts{"building": "A"}}}}},
			},
		}
		change(s)
		return s
	}
	s := spec(func(*DashboardSpec) {})
	if err := s.Validate(); err != nil {
		t.Fatal(err)
	}
	if s.Widgets[0].Page != "site" {
		t.Errorf("a tile without a page goes on the first, not %q", s.Widgets[0].Page)
	}
	for name, change := range map[string]func(*DashboardSpec){
		"no pages":           func(s *DashboardSpec) { s.Pages = nil },
		"page twice":         func(s *DashboardSpec) { s.Pages[1].ID = "site" },
		"page id":            func(s *DashboardSpec) { s.Pages[1].ID = "a b" },
		"page name":          func(s *DashboardSpec) { s.Pages[0].Name = " " },
		"all hidden":         func(s *DashboardSpec) { s.Pages[0].Hidden = true },
		"tile on no page":    func(s *DashboardSpec) { s.Widgets[1].Page = "gone" },
		"opens no page":      func(s *DashboardSpec) { s.Widgets[0].Open.Page = "gone" },
		"sets a device":      func(s *DashboardSpec) { s.Widgets[0].Open.Set = map[string]string{"device": "x"} },
		"click to no page":   func(s *DashboardSpec) { s.Widgets[1].Options["clicks"].([]any)[0].(opts)["page"] = "gone" },
		"click sets unknown": func(s *DashboardSpec) { s.Widgets[1].Options["clicks"].([]any)[0].(opts)["set"] = opts{"x": "y"} },
		"label as device":    func(s *DashboardSpec) { s.Widgets[1].Source.Variable = "building" },
		"label key":          func(s *DashboardSpec) { s.Variables[0].By = "a b" },
		"later variable":     func(s *DashboardSpec) { s.Variables[0], s.Variables[1] = s.Variables[1], s.Variables[0] },
		"group label":        func(s *DashboardSpec) { s.Widgets[0].Options["groupBy"] = "a b" },
		"group function":     func(s *DashboardSpec) { s.Widgets[0].Options["fn"] = "median" },
	} {
		if spec(change).Validate() == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

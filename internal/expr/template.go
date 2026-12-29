package expr

import (
	"errors"
	"slices"
	"strings"
)

// Template is text with {{ expression }} parts.
type Template struct {
	text  []string // one more than progs
	progs []*Program
}

// ParseTemplate compiles text such as "{{device.name}} is at {{t}} °C".
func ParseTemplate(src string) (*Template, error) {
	t := &Template{}
	for {
		before, rest, ok := strings.Cut(src, "{{")
		t.text = append(t.text, before)
		if !ok {
			return t, nil
		}
		inner, after, ok := strings.Cut(rest, "}}")
		if !ok {
			return nil, errors.New("{{ without a closing }}")
		}
		p, err := Parse(inner)
		if err != nil {
			return nil, err
		}
		t.progs = append(t.progs, p)
		src = after
	}
}

// Value fills the template in. A template that is one expression and
// nothing else keeps that value's type, so "{{t}}" stays a number.
func (t *Template) Value(env map[string]any) (any, error) {
	if len(t.progs) == 1 && t.text[0] == "" && t.text[1] == "" {
		v, err := t.progs[0].Eval(env)
		if s, ok := v.(Series); ok {
			return spread([]any{s}), err
		}
		return v, err
	}
	var b strings.Builder
	for i, s := range t.text {
		b.WriteString(s)
		if i < len(t.progs) {
			v, err := t.progs[i].Eval(env)
			if err != nil {
				return nil, err
			}
			b.WriteString(Text(v))
			if b.Len() > maxString {
				return nil, errors.New("the text is too long")
			}
		}
	}
	return b.String(), nil
}

// Known says whether every part has a value. A part does not if it comes to
// nothing, or fails because something it mentions is nothing.
func (t *Template) Known(env map[string]any) bool {
	for _, p := range t.progs {
		v, err := p.Eval(env)
		if err == nil && v == nil || err != nil && slices.ContainsFunc(p.Vars(), func(k string) bool { return env[k] == nil }) {
			return false
		}
	}
	return true
}

// Vars returns the top-level variables the template mentions.
func (t *Template) Vars() []string {
	var out []string
	for _, p := range t.progs {
		out = append(out, p.Vars()...)
	}
	return out
}

// Fill replaces templates in every string inside v, which is JSON-like.
func Fill(v any, env map[string]any) (any, error) {
	switch x := v.(type) {
	case string:
		t, err := ParseTemplate(x)
		if err != nil {
			return nil, err
		}
		return t.Value(env)
	case []any:
		out := make([]any, len(x))
		for i := range x {
			var err error
			if out[i], err = Fill(x[i], env); err != nil {
				return nil, err
			}
		}
		return out, nil
	case map[string]any:
		out := make(map[string]any, len(x))
		for k := range x {
			var err error
			if out[k], err = Fill(x[k], env); err != nil {
				return nil, err
			}
		}
		return out, nil
	}
	return v, nil
}

// CheckTemplates parses every string inside v and returns the variables used.
func CheckTemplates(v any) ([]string, error) {
	switch x := v.(type) {
	case string:
		t, err := ParseTemplate(x)
		if err != nil {
			return nil, err
		}
		return t.Vars(), nil
	case []any:
		var out []string
		for _, it := range x {
			vars, err := CheckTemplates(it)
			if err != nil {
				return nil, err
			}
			out = append(out, vars...)
		}
		return out, nil
	case map[string]any:
		var out []string
		for _, it := range x {
			vars, err := CheckTemplates(it)
			if err != nil {
				return nil, err
			}
			out = append(out, vars...)
		}
		return out, nil
	}
	return nil, nil
}

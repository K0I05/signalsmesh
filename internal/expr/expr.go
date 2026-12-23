// Package expr is the small expression language used by calculations and
// automations, such as "temperature > limit && !door_open" or
// "round(avg(power) * 0.24, 2)".
//
// Expressions cannot loop, call out or change anything, and every
// evaluation has a step budget, so they are safe to accept from users.
// Missing values are null: arithmetic with null is null, ordering against
// null is false, and dividing by zero is null rather than an error.
package expr

import (
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Limits on one expression.
const (
	MaxSource = 4000      // characters
	maxDepth  = 64        // nesting
	maxString = 64 << 10  // bytes of any string value
	maxSteps  = 1_000_000 // work done by one evaluation
)

// Program is a parsed expression.
type Program struct {
	src  string
	root node
	vars map[string]bool
}

// Source returns the text the program was parsed from.
func (p *Program) Source() string { return p.src }

// Uses reports whether the expression mentions the variable.
func (p *Program) Uses(name string) bool { return p.vars[name] }

// Vars returns the top-level variables the expression mentions.
func (p *Program) Vars() []string {
	out := make([]string, 0, len(p.vars))
	for v := range p.vars {
		out = append(out, v)
	}
	return out
}

// Parse compiles an expression.
func Parse(src string) (*Program, error) {
	if strings.TrimSpace(src) == "" {
		return nil, errors.New("the expression is empty")
	}
	if utf8.RuneCountInString(src) > MaxSource {
		return nil, fmt.Errorf("the expression is longer than %d characters", MaxSource)
	}
	toks, err := lex(src)
	if err != nil {
		return nil, err
	}
	p := &parser{toks: toks, vars: map[string]bool{}}
	root, err := p.ternary(0)
	if err != nil {
		return nil, err
	}
	if t := p.peek(); t.kind != tEOF {
		return nil, fmt.Errorf("unexpected %q at character %d", t.text, t.pos+1)
	}
	return &Program{src: src, root: root, vars: p.vars}, nil
}

// Eval computes the expression. Values are float64, string, bool, nil,
// Series, []any and map[string]any.
func (p *Program) Eval(env map[string]any) (any, error) {
	e := &evaluator{env: env}
	v, err := e.eval(p.root)
	if err != nil {
		return nil, err
	}
	return clean(v), nil
}

// Truthy reports whether a condition's result counts as true.
func Truthy(v any) bool {
	switch x := v.(type) {
	case bool:
		return x
	case float64:
		return x != 0
	case string:
		return x != ""
	}
	return false
}

// clean turns numbers that are not finite into null.
func clean(v any) any {
	if f, ok := v.(float64); ok && (math.IsNaN(f) || math.IsInf(f, 0)) {
		return nil
	}
	return v
}

// ---- Lexer ----

type tokKind int

const (
	tEOF tokKind = iota
	tNum
	tStr
	tIdent
	tOp
)

type token struct {
	kind tokKind
	text string
	num  float64
	pos  int
}

var wordOps = map[string]string{"and": "&&", "or": "||", "not": "!"}

func lex(src string) ([]token, error) {
	rs := []rune(src)
	var out []token
	for i := 0; i < len(rs); {
		c := rs[i]
		switch {
		case unicode.IsSpace(c):
			i++
		case c >= '0' && c <= '9' || c == '.' && i+1 < len(rs) && rs[i+1] >= '0' && rs[i+1] <= '9':
			j := i
			for j < len(rs) && (rs[j] >= '0' && rs[j] <= '9' || rs[j] == '.' || rs[j] == 'e' || rs[j] == 'E' ||
				(rs[j] == '+' || rs[j] == '-') && (rs[j-1] == 'e' || rs[j-1] == 'E')) {
				j++
			}
			text := string(rs[i:j])
			f, err := strconv.ParseFloat(text, 64)
			if err != nil {
				return nil, fmt.Errorf("bad number %q at character %d", text, i+1)
			}
			out = append(out, token{kind: tNum, text: text, num: f, pos: i})
			i = j
		case c == '"' || c == '\'':
			var b strings.Builder
			j := i + 1
			for ; j < len(rs) && rs[j] != c; j++ {
				if rs[j] == '\\' && j+1 < len(rs) {
					j++
					switch rs[j] {
					case 'n':
						b.WriteByte('\n')
						continue
					case 't':
						b.WriteByte('\t')
						continue
					}
				}
				b.WriteRune(rs[j])
			}
			if j >= len(rs) {
				return nil, fmt.Errorf("text starting at character %d has no closing quote", i+1)
			}
			out = append(out, token{kind: tStr, text: b.String(), pos: i})
			i = j + 1
		case unicode.IsLetter(c) || c == '_':
			j := i
			for j < len(rs) && (unicode.IsLetter(rs[j]) || unicode.IsDigit(rs[j]) || rs[j] == '_') {
				j++
			}
			text := string(rs[i:j])
			if op, ok := wordOps[text]; ok {
				out = append(out, token{kind: tOp, text: op, pos: i})
			} else {
				out = append(out, token{kind: tIdent, text: text, pos: i})
			}
			i = j
		default:
			if i+1 < len(rs) {
				switch two := string(rs[i : i+2]); two {
				case "&&", "||", "==", "!=", "<=", ">=":
					out = append(out, token{kind: tOp, text: two, pos: i})
					i += 2
					continue
				}
			}
			if !strings.ContainsRune("+-*/%^<>!?:()[].,", c) {
				return nil, fmt.Errorf("unexpected character %q at %d", c, i+1)
			}
			out = append(out, token{kind: tOp, text: string(c), pos: i})
			i++
		}
	}
	return append(out, token{kind: tEOF, text: "end of expression", pos: len(rs)}), nil
}

// ---- Parser ----

type node interface{}

type (
	lit   struct{ v any }
	ref   struct{ name string }
	unary struct {
		op string
		x  node
	}
	binary struct {
		op   string
		l, r node
	}
	cond   struct{ c, a, b node }
	member struct {
		x    node
		name string
	}
	index struct{ x, i node }
	list  struct{ items []node }
	call  struct {
		name string
		fn   function
		args []node
	}
)

type parser struct {
	toks []token
	i    int
	vars map[string]bool
}

func (p *parser) peek() token { return p.toks[p.i] }
func (p *parser) next() token {
	t := p.toks[p.i]
	if t.kind != tEOF {
		p.i++
	}
	return t
}
func (p *parser) op(ops ...string) (string, bool) {
	t := p.peek()
	if t.kind != tOp {
		return "", false
	}
	for _, o := range ops {
		if t.text == o {
			p.i++
			return o, true
		}
	}
	return "", false
}
func (p *parser) expect(op string) error {
	if _, ok := p.op(op); !ok {
		t := p.peek()
		return fmt.Errorf("expected %q at character %d, found %q", op, t.pos+1, t.text)
	}
	return nil
}

func (p *parser) ternary(depth int) (node, error) {
	if depth > maxDepth {
		return nil, errors.New("the expression is nested too deeply")
	}
	c, err := p.binary(0, depth+1)
	if err != nil {
		return nil, err
	}
	if _, ok := p.op("?"); !ok {
		return c, nil
	}
	a, err := p.ternary(depth + 1)
	if err != nil {
		return nil, err
	}
	if err := p.expect(":"); err != nil {
		return nil, err
	}
	b, err := p.ternary(depth + 1)
	if err != nil {
		return nil, err
	}
	return cond{c, a, b}, nil
}

// levels lists binary operators from loosest to tightest.
var levels = [][]string{{"||"}, {"&&"}, {"==", "!="}, {"<", "<=", ">", ">="}, {"+", "-"}, {"*", "/", "%"}}

func (p *parser) binary(level, depth int) (node, error) {
	if level == len(levels) {
		return p.unary(depth)
	}
	l, err := p.binary(level+1, depth)
	if err != nil {
		return nil, err
	}
	for {
		op, ok := p.op(levels[level]...)
		if !ok {
			return l, nil
		}
		r, err := p.binary(level+1, depth)
		if err != nil {
			return nil, err
		}
		l = binary{op, l, r}
	}
}

func (p *parser) unary(depth int) (node, error) {
	if depth > maxDepth {
		return nil, errors.New("the expression is nested too deeply")
	}
	if op, ok := p.op("-", "!"); ok {
		x, err := p.unary(depth + 1)
		return unary{op, x}, err
	}
	x, err := p.postfix(depth + 1)
	if err != nil {
		return nil, err
	}
	// Powers bind tighter than a leading minus and group to the right.
	if _, ok := p.op("^"); ok {
		y, err := p.unary(depth + 1)
		return binary{"^", x, y}, err
	}
	return x, nil
}

func (p *parser) postfix(depth int) (node, error) {
	x, err := p.primary(depth)
	if err != nil {
		return nil, err
	}
	for {
		if _, ok := p.op("."); ok {
			t := p.next()
			if t.kind != tIdent {
				return nil, fmt.Errorf("expected a name after \".\" at character %d", t.pos+1)
			}
			x = member{x, t.text}
			continue
		}
		if _, ok := p.op("["); ok {
			i, err := p.ternary(depth + 1)
			if err != nil {
				return nil, err
			}
			if err := p.expect("]"); err != nil {
				return nil, err
			}
			x = index{x, i}
			continue
		}
		return x, nil
	}
}

func (p *parser) primary(depth int) (node, error) {
	t := p.next()
	switch t.kind {
	case tNum:
		return lit{t.num}, nil
	case tStr:
		return lit{t.text}, nil
	case tIdent:
		switch t.text {
		case "true":
			return lit{true}, nil
		case "false":
			return lit{false}, nil
		case "null":
			return lit{nil}, nil
		}
		if _, ok := p.op("("); !ok {
			p.vars[t.text] = true
			return ref{t.text}, nil
		}
		fn, ok := functions[t.text]
		if !ok {
			return nil, fmt.Errorf("unknown function %q", t.text)
		}
		args, err := p.items(")", depth)
		if err != nil {
			return nil, err
		}
		if len(args) < fn.min || (fn.max >= 0 && len(args) > fn.max) {
			return nil, fmt.Errorf("%s takes %s", t.text, fn.arity())
		}
		return call{t.text, fn, args}, nil
	case tOp:
		switch t.text {
		case "(":
			x, err := p.ternary(depth + 1)
			if err != nil {
				return nil, err
			}
			return x, p.expect(")")
		case "[":
			items, err := p.items("]", depth)
			return list{items}, err
		}
	}
	return nil, fmt.Errorf("unexpected %q at character %d", t.text, t.pos+1)
}

func (p *parser) items(end string, depth int) ([]node, error) {
	var out []node
	if _, ok := p.op(end); ok {
		return out, nil
	}
	for {
		x, err := p.ternary(depth + 1)
		if err != nil {
			return nil, err
		}
		out = append(out, x)
		if _, ok := p.op(","); ok {
			continue
		}
		return out, p.expect(end)
	}
}

// ---- Evaluator ----

type evaluator struct {
	env   map[string]any
	steps int
}

func (e *evaluator) spend(n int) error {
	if e.steps += n; e.steps > maxSteps {
		return errors.New("the expression does too much work")
	}
	return nil
}

func (e *evaluator) eval(n node) (any, error) {
	if err := e.spend(1); err != nil {
		return nil, err
	}
	switch x := n.(type) {
	case lit:
		return x.v, nil
	case ref:
		return e.env[x.name], nil
	case unary:
		v, err := e.eval(x.x)
		if err != nil {
			return nil, err
		}
		if x.op == "!" {
			return !Truthy(v), nil
		}
		f, ok := num(v)
		if !ok {
			if v == nil {
				return nil, nil
			}
			return nil, fmt.Errorf("cannot negate %s", kind(v))
		}
		return -f, nil
	case cond:
		c, err := e.eval(x.c)
		if err != nil {
			return nil, err
		}
		if Truthy(c) {
			return e.eval(x.a)
		}
		return e.eval(x.b)
	case binary:
		return e.binary(x)
	case member:
		v, err := e.eval(x.x)
		if err != nil {
			return nil, err
		}
		return field(v, x.name)
	case index:
		v, err := e.eval(x.x)
		if err != nil {
			return nil, err
		}
		i, err := e.eval(x.i)
		if err != nil {
			return nil, err
		}
		return at(v, i)
	case list:
		out := make([]any, len(x.items))
		for i, it := range x.items {
			v, err := e.eval(it)
			if err != nil {
				return nil, err
			}
			out[i] = v
		}
		return out, nil
	case call:
		args := make([]any, len(x.args))
		for i, a := range x.args {
			v, err := e.eval(a)
			if err != nil {
				return nil, err
			}
			if err := e.spend(size(v)); err != nil {
				return nil, err
			}
			args[i] = v
		}
		v, err := x.fn.run(args)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", x.name, err)
		}
		return clean(v), nil
	}
	return nil, errors.New("bad expression")
}

func (e *evaluator) binary(x binary) (any, error) {
	l, err := e.eval(x.l)
	if err != nil {
		return nil, err
	}
	switch x.op {
	case "&&":
		if !Truthy(l) {
			return false, nil
		}
		r, err := e.eval(x.r)
		return Truthy(r), err
	case "||":
		if Truthy(l) {
			return true, nil
		}
		r, err := e.eval(x.r)
		return Truthy(r), err
	}
	r, err := e.eval(x.r)
	if err != nil {
		return nil, err
	}
	switch x.op {
	case "==":
		return equal(l, r), nil
	case "!=":
		return !equal(l, r), nil
	}
	ls, lIsS := l.(string)
	rs, rIsS := r.(string)
	switch x.op {
	case "<", "<=", ">", ">=":
		if l == nil || r == nil {
			return false, nil
		}
		var c int
		if lIsS && rIsS {
			c = strings.Compare(ls, rs)
		} else {
			a, ok1 := num(l)
			b, ok2 := num(r)
			if !ok1 || !ok2 {
				return nil, fmt.Errorf("cannot compare %s with %s", kind(l), kind(r))
			}
			switch {
			case a < b:
				c = -1
			case a > b:
				c = 1
			}
		}
		switch x.op {
		case "<":
			return c < 0, nil
		case "<=":
			return c <= 0, nil
		case ">":
			return c > 0, nil
		}
		return c >= 0, nil
	}
	if x.op == "+" && (lIsS || rIsS) {
		out := Text(l) + Text(r)
		if len(out) > maxString {
			return nil, errors.New("the text is too long")
		}
		return out, e.spend(len(out) / 64)
	}
	if l == nil || r == nil {
		return nil, nil
	}
	a, ok1 := num(l)
	b, ok2 := num(r)
	if !ok1 || !ok2 {
		return nil, fmt.Errorf("cannot use %q on %s and %s", x.op, kind(l), kind(r))
	}
	var f float64
	switch x.op {
	case "+":
		f = a + b
	case "-":
		f = a - b
	case "*":
		f = a * b
	case "/":
		f = a / b // by zero is not finite, which becomes null
	case "%":
		f = math.Mod(a, b)
	case "^":
		f = math.Pow(a, b)
	}
	return clean(f), nil
}

func num(v any) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, true
	case bool:
		if x {
			return 1, true
		}
		return 0, true
	}
	return 0, false
}

func equal(a, b any) bool {
	if x, ok := num(a); ok {
		y, ok := num(b)
		return ok && x == y
	}
	if x, ok := a.(string); ok {
		y, ok := b.(string)
		return ok && x == y
	}
	return a == nil && b == nil
}

func kind(v any) string {
	switch v.(type) {
	case nil:
		return "null"
	case float64:
		return "a number"
	case bool:
		return "true/false"
	case string:
		return "text"
	case Series, []any:
		return "a list"
	}
	return "an object"
}

func size(v any) int {
	switch x := v.(type) {
	case Series:
		return len(x)
	case []any:
		return len(x)
	case string:
		return len(x) / 64
	}
	return 0
}

func field(v any, name string) (any, error) {
	switch x := v.(type) {
	case nil:
		return nil, nil
	case map[string]any:
		return x[name], nil
	case map[string]string:
		if s, ok := x[name]; ok {
			return s, nil
		}
		return nil, nil
	}
	return nil, fmt.Errorf("%s has no field %q", kind(v), name)
}

func at(v, i any) (any, error) {
	if s, ok := i.(string); ok {
		return field(v, s)
	}
	f, ok := num(i)
	if !ok || v == nil {
		return nil, nil
	}
	pick := func(n int) int {
		k := int(f)
		if k < 0 { // from the end
			k += n
		}
		if k < 0 || k >= n {
			return -1
		}
		return k
	}
	switch x := v.(type) {
	case Series:
		if k := pick(len(x)); k >= 0 {
			return x[k].Value, nil
		}
		return nil, nil
	case []any:
		if k := pick(len(x)); k >= 0 {
			return x[k], nil
		}
		return nil, nil
	}
	return nil, fmt.Errorf("cannot index %s", kind(v))
}

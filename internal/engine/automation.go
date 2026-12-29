package engine

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/mail"
	"net/url"
	"slices"
	"time"

	"github.com/K0I05/signalsmesh/internal/expr"
	"github.com/K0I05/signalsmesh/internal/secrets"
	"github.com/K0I05/signalsmesh/internal/store"
)

// What starts an automation.
const (
	OnData  = "data"  // new values
	OnAlarm = "alarm" // an alarm was raised or cleared
)

// When an automation runs while its condition holds.
const (
	ModeChange = "change" // once, when the condition starts to hold
	ModeEvery  = "every"  // for every new value
)

// Step types.
const (
	StepSet     = "set"     // name = expr
	StepIf      = "if"      // when ? then : else
	StepAI      = "ai"      // ask Claude; the answer becomes a variable
	StepWait    = "wait"    // pause, then read the inputs again
	StepWrite   = "write"   // write a stream or attribute
	StepCommand = "command" // send a command to a device
	StepWebhook = "webhook" // send an HTTP request
	StepEmail   = "email"
)

const (
	maxSteps     = 50
	maxStepDepth = 5
	maxWait      = 24 * time.Hour
	maxPrompt    = 20000

	defaultAnswerTime = 15 * time.Minute
	maxAnswerTime     = 24 * time.Hour
	maxNote           = 500
)

// AIField is one value the AI step must return.
type AIField struct {
	Name        string   `json:"name"`
	Type        string   `json:"type,omitempty"` // text (default), number or bool
	Choices     []string `json:"choices,omitempty"`
	Description string   `json:"description,omitempty"`
}

// Approval has a person decide on a command before it is sent. They see
// the command as it will be sent and may change it. The question is taken
// back when the automation's condition ends.
type Approval struct {
	// Within is how long there is to answer (15m). If the condition still
	// holds after that, the question is asked anew with the latest values.
	Within Duration `json:"within,omitempty"`
	Note   string   `json:"note,omitempty"` // why; may contain {{ expression }}
}

// End takes back what a command did, once it was sent.
type End struct {
	// When is looked at with every new value of the source that it uses. The
	// command is taken back when it is true. Without it, only a person does so.
	When string `json:"when,omitempty"`
	// Params are those of the command that takes it back. A message for a sign
	// needs none: the sign goes blank if it still shows that message. Nor does
	// a beacon: it no longer flashes for the reason in the command.
	Params map[string]any `json:"params,omitempty"`
}

// Step is one thing an automation does. Text fields of actions may contain
// {{ expression }}.
type Step struct {
	Type string `json:"type"`

	Name string `json:"name,omitempty"` // set, ai: the variable
	Expr string `json:"expr,omitempty"` // set, write

	When string `json:"when,omitempty"` // if
	Then []Step `json:"then,omitempty"`
	Else []Step `json:"else,omitempty"`

	Prompt string    `json:"prompt,omitempty"` // ai
	Fields []AIField `json:"fields,omitempty"` // ai; without any, the answer is <name>.text
	Model  string    `json:"model,omitempty"`  // ai; default is the server's

	For Duration `json:"for,omitempty"` // wait

	Stream    string  `json:"stream,omitempty"` // write
	Attribute string  `json:"attribute,omitempty"`
	Scope     string  `json:"scope,omitempty"`
	To        *Target `json:"to,omitempty"` // write, command: default the device itself

	Command string         `json:"command,omitempty"` // command
	Params  map[string]any `json:"params,omitempty"`
	TTL     Duration       `json:"ttl,omitempty"`
	// Approval makes the command wait for a person. Later steps run only if
	// it was approved. For the sources that someone chose, it is sent at once
	// instead (see store.SetAutomatic).
	Approval *Approval `json:"approval,omitempty"`
	End      *End      `json:"end,omitempty"` // commands with approval

	URL     string            `json:"url,omitempty"`     // webhook; may use ${secret:NAME}
	Method  string            `json:"method,omitempty"`  // POST (default) or PUT
	Headers map[string]string `json:"headers,omitempty"` // may use ${secret:NAME}
	Body    any               `json:"body,omitempty"`    // default: the device, time and inputs

	Emails  []string `json:"emails,omitempty"` // email
	Subject string   `json:"subject,omitempty"`
	Text    string   `json:"text,omitempty"`
}

// AutomationSpec defines an automation.
type AutomationSpec struct {
	Source Selector         `json:"source"`
	On     string           `json:"on,omitempty"`
	Inputs map[string]Input `json:"inputs,omitempty"`
	// Streams start the automation when they get a new value. The default
	// is the source's own streams used by the inputs and the condition.
	Streams  []string `json:"streams,omitempty"`
	When     string   `json:"when,omitempty"`
	Mode     string   `json:"mode,omitempty"`
	Cooldown Duration `json:"cooldown,omitempty"` // least time between runs for one device
	// MaxPerHour limits the runs of all devices together, so that a fault
	// cannot send thousands of messages or AI requests.
	MaxPerHour int    `json:"maxPerHour,omitempty"`
	Steps      []Step `json:"steps"`
}

// Asks lists the steps that a person decides on.
// DefaultTTL is how long a command waits for its device when nobody says.
// What changes equipment on the road or in a plant (a sign's message, a valve)
// or points a camera was meant for now: done much later, after a connection
// comes back, it could be wrong.
func DefaultTTL(command string) time.Duration {
	switch command {
	case "write", "modbus_write", "ptz", "snapshot":
		return 5 * time.Minute
	}
	return time.Hour
}

func (s AutomationSpec) Asks() []Step {
	var out []Step
	anyStep(s.Steps, func(st Step) bool {
		if st.Approval != nil {
			out = append(out, st)
		}
		return false
	})
	return out
}

// UsesSecrets reports whether any step names a workspace secret.
func (s AutomationSpec) UsesSecrets() bool {
	return anyStep(s.Steps, func(st Step) bool {
		if secrets.HasRefs(st.URL) {
			return true
		}
		for _, v := range st.Headers {
			if secrets.HasRefs(v) {
				return true
			}
		}
		return false
	})
}

func anyStep(steps []Step, f func(Step) bool) bool {
	for _, s := range steps {
		if f(s) || anyStep(s.Then, f) || anyStep(s.Else, f) {
			return true
		}
	}
	return false
}

// automation is a stored automation ready to run.
type automation struct {
	store.Processor
	spec     AutomationSpec
	inputs   map[string]Input // declared, and implied by the condition and steps
	when     *expr.Program
	streams  []string // what starts it
	attrs    []string
	whenVars []string // inputs the condition needs
	ends     []string // streams and attributes that may end what it did
}

// CompileAutomation parses and validates a spec, filling defaults.
func CompileAutomation(raw json.RawMessage) (*automation, error) {
	a := &automation{}
	s := &a.spec
	if err := json.Unmarshal(raw, s); err != nil {
		return nil, fmt.Errorf("invalid automation spec: %w", err)
	}
	if err := s.Source.validate(); err != nil {
		return nil, err
	}
	if s.On == "" {
		s.On = OnData
	}
	if s.On != OnData && s.On != OnAlarm {
		return nil, errors.New(`on must be "data" or "alarm"`)
	}
	if s.Mode == "" {
		s.Mode = ModeChange
		if s.When == "" || s.On == OnAlarm {
			s.Mode = ModeEvery
		}
	}
	if s.Mode != ModeChange && s.Mode != ModeEvery {
		return nil, errors.New(`mode must be "change" or "every"`)
	}
	if s.Mode == ModeChange && (s.When == "" || s.On == OnAlarm) {
		return nil, errors.New(`mode "change" needs a condition on data`)
	}
	if s.Cooldown.D() < 0 || s.Cooldown.D() > 7*24*time.Hour {
		return nil, errors.New("cooldown must be between 0 and 168h")
	}
	if s.MaxPerHour == 0 {
		s.MaxPerHour = 1000
		if anyStep(s.Steps, func(st Step) bool { return st.Type == StepAI }) {
			s.MaxPerHour = 60
		}
	}
	if s.MaxPerHour < 1 || s.MaxPerHour > 100000 {
		return nil, errors.New("maxPerHour must be between 1 and 100000")
	}
	var err error
	if a.inputs, err = checkInputs(s.Inputs); err != nil {
		return nil, err
	}
	if s.When != "" {
		if a.when, err = parseUsing(s.When, a.inputs); err != nil {
			return nil, fmt.Errorf("when: %w", err)
		}
		a.whenVars = a.when.Vars()
	}
	if s.On == OnAlarm {
		if len(s.Streams) > 0 {
			return nil, errors.New("streams are for automations on data")
		}
	} else {
		for _, st := range s.Streams {
			if !streamName.MatchString(st) {
				return nil, fmt.Errorf("invalid stream name %q", st)
			}
		}
		a.streams = s.Streams
		if len(a.streams) == 0 {
			a.streams, a.attrs = ownInputs(a.inputs, "data"), ownInputs(a.inputs, "attributes")
		}
		if len(a.streams)+len(a.attrs) == 0 {
			return nil, errors.New("nothing starts this automation: give a condition or streams")
		}
	}
	n := 0
	if len(s.Steps) == 0 {
		return nil, errors.New("give at least one step")
	}
	var known []string
	if err := a.checkSteps(s.Steps, &known, &n, 1); err != nil {
		return nil, err
	}
	for _, st := range s.Asks() {
		if st.End == nil || st.End.When == "" {
			continue
		}
		used := map[string]Input{}
		p, err := expr.Parse(st.End.When)
		if err != nil {
			return nil, err
		}
		for _, v := range p.Vars() {
			if in, ok := a.inputs[v]; ok {
				used[v] = in
			}
		}
		own := append(ownInputs(used, "data"), ownInputs(used, "attributes")...)
		if len(own) == 0 {
			return nil, errors.New("end.when must use a stream or attribute of the source")
		}
		a.ends = append(a.ends, own...)
	}
	return a, nil
}

// Spec returns the normalized spec.
func (a *automation) Spec() AutomationSpec { return a.spec }

// checkSteps validates steps in order. known collects the variables that
// earlier steps set.
func (a *automation) checkSteps(steps []Step, known *[]string, n *int, depth int) error {
	if depth > maxStepDepth {
		return fmt.Errorf("steps are nested more than %d deep", maxStepDepth)
	}
	for i := range steps {
		if *n++; *n > maxSteps {
			return fmt.Errorf("at most %d steps", maxSteps)
		}
		s := &steps[i]
		if err := a.checkStep(s, known); err != nil {
			return fmt.Errorf("step %d (%s): %w", *n, s.Type, err)
		}
		if s.Type == StepIf {
			if err := a.checkSteps(s.Then, known, n, depth+1); err != nil {
				return err
			}
			if err := a.checkSteps(s.Else, known, n, depth+1); err != nil {
				return err
			}
		}
	}
	return nil
}

func (a *automation) checkStep(s *Step, known *[]string) error {
	use := func(src string) error { _, err := parseUsing(src, a.inputs, *known...); return err }
	templates := func(v any) error {
		vars, err := expr.CheckTemplates(v)
		if err != nil {
			return err
		}
		return declare(vars, a.inputs, *known)
	}
	setName := func() error {
		if !varName.MatchString(s.Name) || slices.Contains(reserved, s.Name) {
			return errors.New("name must be a variable name: letters, digits and _")
		}
		if _, taken := a.inputs[s.Name]; taken {
			return fmt.Errorf("%q is already an input", s.Name)
		}
		*known = append(*known, s.Name)
		return nil
	}
	if s.Type != StepIf && (len(s.Then) > 0 || len(s.Else) > 0) {
		return errors.New("then and else belong to if steps")
	}
	if s.Approval != nil && s.Type != StepCommand {
		return errors.New("only commands can wait for approval")
	}
	if s.End != nil && s.Approval == nil {
		return errors.New("end is for commands with approval")
	}
	switch s.Type {
	case StepSet:
		if err := use(s.Expr); err != nil {
			return err
		}
		return setName()
	case StepIf:
		if len(s.Then)+len(s.Else) == 0 {
			return errors.New("give steps in then or else")
		}
		return use(s.When)
	case StepAI:
		if s.Prompt == "" || len(s.Prompt) > maxPrompt {
			return fmt.Errorf("prompt is required (max %d characters)", maxPrompt)
		}
		if len(s.Fields) > 20 {
			return errors.New("at most 20 fields")
		}
		seen := map[string]bool{}
		for i := range s.Fields {
			f := &s.Fields[i]
			if f.Type == "" {
				f.Type = "text"
			}
			if !varName.MatchString(f.Name) || seen[f.Name] {
				return fmt.Errorf("field %q: names must be unique, with letters, digits and _", f.Name)
			}
			seen[f.Name] = true
			if !slices.Contains([]string{"text", "number", "bool"}, f.Type) {
				return fmt.Errorf("field %q: type must be text, number or bool", f.Name)
			}
			if len(f.Choices) > 0 && f.Type != "text" {
				return fmt.Errorf("field %q: choices are for text", f.Name)
			}
		}
		if err := templates(s.Prompt); err != nil {
			return err
		}
		return setName()
	case StepWait:
		if s.For.D() < time.Second || s.For.D() > maxWait {
			return errors.New("for must be between 1s and 24h")
		}
		return nil
	case StepWrite:
		o := Output{Stream: s.Stream, Attribute: s.Attribute, Scope: s.Scope}
		if err := o.validate(); err != nil {
			return err
		}
		s.Scope = o.Scope
		if err := s.To.validate(); err != nil {
			return err
		}
		return use(s.Expr)
	case StepCommand:
		if !streamName.MatchString(s.Command) {
			return errors.New("command needs the command's name")
		}
		if s.Command == OTACommand {
			return errors.New("firmware updates are sent with a rollout")
		}
		if s.TTL == 0 {
			s.TTL = Duration(DefaultTTL(s.Command))
		}
		if s.TTL.D() < 10*time.Second || s.TTL.D() > 7*24*time.Hour {
			return errors.New("ttl must be between 10s and 168h")
		}
		if s.To != nil && s.To.Kind == "" {
			s.To.Kind = "device"
		}
		if err := s.To.validate(); err != nil {
			return err
		}
		if s.To != nil && s.To.Kind != "device" {
			return errors.New("commands go to devices")
		}
		if s.To == nil && a.spec.Source.Kind != "device" {
			return errors.New("only devices take commands: give to")
		}
		if ap := s.Approval; ap != nil {
			if ap.Within == 0 {
				ap.Within = Duration(defaultAnswerTime)
			}
			if ap.Within.D() < time.Minute || ap.Within.D() > maxAnswerTime {
				return errors.New("approval.within must be between 1m and 24h")
			}
			if len(ap.Note) > maxNote {
				return fmt.Errorf("approval.note is at most %d characters", maxNote)
			}
			if err := templates(ap.Note); err != nil {
				return err
			}
		}
		if s.End != nil {
			if s.End.When == "" && s.End.Params == nil {
				return errors.New("end needs when, params or both")
			}
			if s.End.When != "" {
				// What earlier steps worked out is gone by then.
				if _, err := parseUsing(s.End.When, a.inputs); err != nil {
					return fmt.Errorf("end.when: %w", err)
				}
			}
			if s.End.Params == nil && !takesItselfBack(s) {
				return errors.New("end.params is needed to take back anything but a message or a flashing beacon")
			}
			if err := templates(s.End.Params); err != nil {
				return fmt.Errorf("end.params: %w", err)
			}
		}
		return templates(s.Params)
	case StepWebhook:
		u, err := url.Parse(s.URL)
		if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
			return errors.New("url must be an http(s) URL")
		}
		if s.Method == "" {
			s.Method = "POST"
		}
		if s.Method != "POST" && s.Method != "PUT" {
			return errors.New("method must be POST or PUT")
		}
		return templates(s.Body)
	case StepEmail:
		if len(s.Emails) == 0 || len(s.Emails) > 20 {
			return errors.New("give 1 to 20 emails")
		}
		for _, m := range s.Emails {
			if p, err := mail.ParseAddress(m); err != nil || p.Address != m {
				return fmt.Errorf("%q is not a plain email address", m)
			}
		}
		if s.Subject == "" {
			return errors.New("subject is required")
		}
		return templates([]any{s.Subject, s.Text})
	}
	return fmt.Errorf("unknown step type %q", s.Type)
}

// takesItselfBack reports whether the server knows how to take a command back
// (see undoOf in the store).
func takesItselfBack(s *Step) bool {
	if s.Command != "write" {
		return false
	}
	value, _ := s.Params["value"].(map[string]any)
	return s.Params["stream"] == "message" || s.Params["stream"] == "beacon" && value["on"] == true
}

func (a *automation) refs() []string {
	ids := append(inputRefs(a.spec.Inputs), a.spec.Source.ResourceID)
	anyStep(a.spec.Steps, func(s Step) bool {
		if s.To != nil {
			ids = append(append(ids, s.To.ResourceID), s.To.ResourceIDs...)
		}
		return false
	})
	return ids
}

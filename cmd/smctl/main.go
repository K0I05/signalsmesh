// Command smctl is the SignalsMesh command-line tool. It talks to a server
// over the REST API with a personal API token.
package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"
)

const usage = `smctl: manage a SignalsMesh server from the command line.

Usage:
  smctl login --server URL [--token TOKEN]   save the server and an API token (or set SIGNALSMESH_TOKEN)
  smctl workspaces                          list workspaces you can see
  smctl devices [--label key=value ...]     list devices you own or that are shared with you
  smctl export WORKSPACE [-o FILE]          write a workspace's device types, flows, alarm rules and dashboards as YAML
  smctl apply WORKSPACE -f FILE [--dry-run] create or update them in a workspace from YAML (a template)
  smctl send --device-token TOKEN key=value ...   send one sample as a device
  smctl version

WORKSPACE is a workspace slug. SIGNALSMESH_SERVER and SIGNALSMESH_TOKEN override the saved login.
`

type config struct {
	Server string `json:"server"`
	Token  string `json:"token"`
}

func configPath() string {
	dir, err := os.UserConfigDir()
	if err != nil {
		dir = "."
	}
	return filepath.Join(dir, "signalsmesh", "cli.json")
}

func loadConfig() config {
	var c config
	if b, err := os.ReadFile(configPath()); err == nil {
		_ = json.Unmarshal(b, &c)
	}
	if v := os.Getenv("SIGNALSMESH_SERVER"); v != "" {
		c.Server = v
	}
	if v := os.Getenv("SIGNALSMESH_TOKEN"); v != "" {
		c.Token = v
	}
	c.Server = strings.TrimRight(c.Server, "/")
	return c
}

type client struct {
	cfg  config
	http *http.Client
}

type apiError struct {
	Status int
	Msg    string
}

func (e *apiError) Error() string { return fmt.Sprintf("%s (HTTP %d)", e.Msg, e.Status) }

// call sends a request and returns the raw answer body.
func (c *client) call(method, path, auth string, body io.Reader, contentType string) ([]byte, error) {
	if c.cfg.Server == "" {
		return nil, errors.New("not signed in: run smctl login --server URL")
	}
	req, err := http.NewRequest(method, c.cfg.Server+path, body)
	if err != nil {
		return nil, err
	}
	if auth == "" {
		auth = "Bearer " + c.cfg.Token
	}
	req.Header.Set("Authorization", auth)
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	req.Header.Set("User-Agent", "smctl")
	res, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	b, err := io.ReadAll(io.LimitReader(res.Body, 64<<20))
	if err != nil {
		return nil, err
	}
	if res.StatusCode >= 300 {
		var e struct {
			Error string `json:"error"`
		}
		_ = json.Unmarshal(b, &e)
		if e.Error == "" {
			e.Error = http.StatusText(res.StatusCode)
		}
		return nil, &apiError{Status: res.StatusCode, Msg: e.Error}
	}
	return b, nil
}

func (c *client) getJSON(path string, out any) error {
	b, err := c.call("GET", path, "", nil, "")
	if err != nil {
		return err
	}
	return json.Unmarshal(b, out)
}

func (c *client) workspaceID(slug string) (string, error) {
	var w struct {
		ID string `json:"id"`
	}
	if err := c.getJSON("/api/v1/workspaces/lookup?slug="+url.QueryEscape(slug), &w); err != nil {
		return "", fmt.Errorf("workspace %q: %w", slug, err)
	}
	return w.ID, nil
}

type labelFlags []string

func (l *labelFlags) String() string     { return strings.Join(*l, ",") }
func (l *labelFlags) Set(v string) error { *l = append(*l, v); return nil }

func main() {
	if err := run(os.Args[1:], os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "smctl:", err)
		os.Exit(1)
	}
}

func run(args []string, stdout io.Writer) error {
	if len(args) == 0 || args[0] == "help" || args[0] == "-h" || args[0] == "--help" {
		fmt.Fprint(stdout, usage)
		return nil
	}
	c := &client{cfg: loadConfig(), http: &http.Client{Timeout: 60 * time.Second}}
	cmd, rest := args[0], args[1:]
	fs := flag.NewFlagSet(cmd, flag.ContinueOnError)
	switch cmd {
	case "version":
		fmt.Fprintln(stdout, "smctl", version)
		return nil

	case "login":
		server := fs.String("server", c.cfg.Server, "server URL, like http://localhost:8080")
		token := fs.String("token", os.Getenv("SIGNALSMESH_TOKEN"), "API token (smu_...)")
		if err := fs.Parse(rest); err != nil {
			return err
		}
		if *server == "" || *token == "" {
			return errors.New("login needs --server and --token (or SIGNALSMESH_TOKEN)")
		}
		c.cfg = config{Server: strings.TrimRight(*server, "/"), Token: *token}
		var me struct {
			User struct {
				Email string `json:"email"`
			} `json:"user"`
		}
		if err := c.getJSON("/api/v1/me", &me); err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(configPath()), 0o700); err != nil {
			return err
		}
		b, _ := json.MarshalIndent(c.cfg, "", "  ")
		if err := os.WriteFile(configPath(), b, 0o600); err != nil {
			return err
		}
		fmt.Fprintf(stdout, "Signed in to %s as %s. Saved to %s\n", c.cfg.Server, me.User.Email, configPath())
		return nil

	case "workspaces":
		var out struct {
			Items []struct {
				ID, Name, Slug, Role string
				ParentID             *string
			} `json:"items"`
		}
		if err := c.getJSON("/api/v1/workspaces", &out); err != nil {
			return err
		}
		tw := tabwriter.NewWriter(stdout, 0, 2, 2, ' ', 0)
		fmt.Fprintln(tw, "SLUG\tNAME\tROLE\tID")
		for _, w := range out.Items {
			fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", w.Slug, w.Name, w.Role, w.ID)
		}
		return tw.Flush()

	case "devices":
		var labels labelFlags
		fs.Var(&labels, "label", "filter by label key=value (repeatable)")
		if err := fs.Parse(rest); err != nil {
			return err
		}
		q := url.Values{}
		for _, l := range labels {
			q.Add("label", l)
		}
		var out struct {
			Items []struct {
				ID, Name, Access string
				Labels           map[string]string
			} `json:"items"`
		}
		if err := c.getJSON("/api/v1/devices?"+q.Encode(), &out); err != nil {
			return err
		}
		tw := tabwriter.NewWriter(stdout, 0, 2, 2, ' ', 0)
		fmt.Fprintln(tw, "NAME\tLABELS\tACCESS\tID")
		for _, d := range out.Items {
			keys := make([]string, 0, len(d.Labels))
			for k := range d.Labels {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			ls := make([]string, len(keys))
			for i, k := range keys {
				ls[i] = k + "=" + d.Labels[k]
			}
			fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", d.Name, strings.Join(ls, ","), d.Access, d.ID)
		}
		return tw.Flush()

	case "export":
		outFile := fs.String("o", "", "write to this file instead of standard output")
		slug, rest := firstArg(rest)
		if err := fs.Parse(rest); err != nil {
			return err
		}
		if slug == "" {
			return errors.New("export needs a workspace slug")
		}
		id, err := c.workspaceID(slug)
		if err != nil {
			return err
		}
		b, err := c.call("GET", "/api/v1/workspaces/"+id+"/export", "", nil, "")
		if err != nil {
			return err
		}
		if *outFile == "" {
			_, err = stdout.Write(b)
			return err
		}
		return os.WriteFile(*outFile, b, 0o644)

	case "apply":
		file := fs.String("f", "", "YAML or JSON file to apply (- for standard input)")
		dry := fs.Bool("dry-run", false, "show what would change without changing anything")
		slug, rest := firstArg(rest)
		if err := fs.Parse(rest); err != nil {
			return err
		}
		if slug == "" || *file == "" {
			return errors.New("apply needs a workspace slug and -f FILE")
		}
		var body []byte
		var err error
		if *file == "-" {
			body, err = io.ReadAll(os.Stdin)
		} else {
			body, err = os.ReadFile(*file)
		}
		if err != nil {
			return err
		}
		id, err := c.workspaceID(slug)
		if err != nil {
			return err
		}
		path := "/api/v1/workspaces/" + id + "/apply"
		if *dry {
			path += "?dryRun=true"
		}
		b, err := c.call("POST", path, "", bytes.NewReader(body), "application/yaml")
		if err != nil {
			return err
		}
		var out struct {
			DryRun bool `json:"dryRun"`
			Plan   []struct{ Kind, Name, Action string }
		}
		if err := json.Unmarshal(b, &out); err != nil {
			return err
		}
		tw := tabwriter.NewWriter(stdout, 0, 2, 2, ' ', 0)
		fmt.Fprintln(tw, "ACTION\tKIND\tNAME")
		changes := 0
		for _, p := range out.Plan {
			if p.Action != "unchanged" {
				changes++
			}
			fmt.Fprintf(tw, "%s\t%s\t%s\n", p.Action, p.Kind, p.Name)
		}
		_ = tw.Flush()
		if out.DryRun {
			fmt.Fprintf(stdout, "Dry run: %d change(s) would be made.\n", changes)
		} else {
			fmt.Fprintf(stdout, "Applied %d change(s).\n", changes)
		}
		return nil

	case "send":
		token := fs.String("device-token", os.Getenv("SIGNALSMESH_DEVICE_TOKEN"), "device access token (smd_...)")
		if err := fs.Parse(rest); err != nil {
			return err
		}
		if *token == "" || fs.NArg() == 0 {
			return errors.New("send needs --device-token and at least one key=value")
		}
		values := map[string]any{}
		for _, kv := range fs.Args() {
			k, v, ok := strings.Cut(kv, "=")
			if !ok || k == "" {
				return fmt.Errorf("%q is not key=value", kv)
			}
			values[k] = parseValue(v)
		}
		body, _ := json.Marshal(values)
		if _, err := c.call("POST", "/api/v1/ingest", "Device "+*token, bytes.NewReader(body), "application/json"); err != nil {
			return err
		}
		fmt.Fprintf(stdout, "Sent %d value(s).\n", len(values))
		return nil
	}
	return fmt.Errorf("unknown command %q; run smctl help", cmd)
}

// firstArg splits a leading positional argument from flags.
func firstArg(args []string) (string, []string) {
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		return args[0], args[1:]
	}
	return "", args
}

// parseValue turns "21.5" into a number and "true" into a boolean.
func parseValue(v string) any {
	if f, err := strconv.ParseFloat(v, 64); err == nil {
		return f
	}
	if b, err := strconv.ParseBool(v); err == nil {
		return b
	}
	return v
}

var version = "dev"

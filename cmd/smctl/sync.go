package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"text/tabwriter"
)

// Git sync keeps one YAML file per workspace in a folder, named
// <workspace-slug>.yaml, so the folder can live in a Git repository:
//
//	smctl sync pull DIR              write every workspace you can see to DIR
//	smctl sync push DIR [--dry-run]  apply every DIR/<slug>.yaml to its workspace
//
// push exits with status 2 on a dry run that finds changes, so CI can tell.

var slugFile = regexp.MustCompile(`^([a-z0-9][a-z0-9-]{0,62})\.ya?ml$`)

// errChanges is returned by a dry run that would change something.
var errChanges = errors.New("changes pending")

func runSync(c *client, args []string, stdout io.Writer) error {
	if len(args) == 0 || (args[0] != "pull" && args[0] != "push") {
		return errors.New("sync needs pull or push and a folder")
	}
	mode := args[0]
	fs := newFlags("sync " + mode)
	dry := fs.Bool("dry-run", false, "push: show what would change without changing anything")
	only := fs.String("workspaces", "", "comma-separated slugs to include (default: all)")
	dir, rest := firstArg(args[1:])
	if err := fs.Parse(rest); err != nil {
		return err
	}
	if dir == "" {
		return errors.New("sync needs a folder")
	}
	want := map[string]bool{}
	for _, s := range strings.Split(*only, ",") {
		if s = strings.TrimSpace(s); s != "" {
			want[s] = true
		}
	}
	if mode == "pull" {
		return syncPull(c, dir, want, stdout)
	}
	return syncPush(c, dir, want, *dry, stdout)
}

func syncPull(c *client, dir string, want map[string]bool, stdout io.Writer) error {
	var out struct {
		Items []struct{ ID, Slug string } `json:"items"`
	}
	if err := c.getJSON("/api/v1/workspaces", &out); err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	n := 0
	for _, w := range out.Items {
		if len(want) > 0 && !want[w.Slug] {
			continue
		}
		b, err := c.call("GET", "/api/v1/workspaces/"+w.ID+"/export", "", nil, "")
		if err != nil {
			return fmt.Errorf("%s: %w", w.Slug, err)
		}
		if err := os.WriteFile(filepath.Join(dir, w.Slug+".yaml"), b, 0o644); err != nil {
			return err
		}
		n++
	}
	fmt.Fprintf(stdout, "Wrote %d workspace file(s) to %s.\n", n, dir)
	return nil
}

func syncPush(c *client, dir string, want map[string]bool, dry bool, stdout io.Writer) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	var files []string
	for _, e := range entries {
		if m := slugFile.FindStringSubmatch(e.Name()); m != nil && !e.IsDir() && (len(want) == 0 || want[m[1]]) {
			files = append(files, e.Name())
		}
	}
	sort.Strings(files)
	if len(files) == 0 {
		return fmt.Errorf("no <workspace-slug>.yaml files in %s", dir)
	}
	// Check every file first (a dry run each), so a mistake in one file
	// stops the push before any workspace changes.
	type result struct {
		slug, id string
		body     []byte
		plan     []struct{ Kind, Name, Action string }
	}
	var results []result
	for _, f := range files {
		slug := slugFile.FindStringSubmatch(f)[1]
		body, err := os.ReadFile(filepath.Join(dir, f))
		if err != nil {
			return err
		}
		id, err := c.workspaceID(slug)
		if err != nil {
			return fmt.Errorf("%s: %w", f, err)
		}
		b, err := c.call("POST", "/api/v1/workspaces/"+id+"/apply?dryRun=true", "", bytes.NewReader(body), "application/yaml")
		if err != nil {
			return fmt.Errorf("%s: %w", f, err)
		}
		r := result{slug: slug, id: id, body: body}
		var out struct {
			Plan []struct{ Kind, Name, Action string }
		}
		if err := json.Unmarshal(b, &out); err != nil {
			return err
		}
		r.plan = out.Plan
		results = append(results, r)
	}
	tw := tabwriter.NewWriter(stdout, 0, 2, 2, ' ', 0)
	fmt.Fprintln(tw, "WORKSPACE\tACTION\tKIND\tNAME")
	changes := 0
	for _, r := range results {
		for _, p := range r.plan {
			if p.Action == "unchanged" {
				continue
			}
			changes++
			fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", r.slug, p.Action, p.Kind, p.Name)
		}
	}
	_ = tw.Flush()
	if dry {
		fmt.Fprintf(stdout, "Dry run: %d change(s) in %d workspace(s).\n", changes, len(results))
		if changes > 0 {
			return errChanges
		}
		return nil
	}
	for _, r := range results {
		if _, err := c.call("POST", "/api/v1/workspaces/"+r.id+"/apply", "", bytes.NewReader(r.body), "application/yaml"); err != nil {
			return fmt.Errorf("%s: %w", r.slug, err)
		}
	}
	fmt.Fprintf(stdout, "Applied %d change(s) to %d workspace(s).\n", changes, len(results))
	return nil
}

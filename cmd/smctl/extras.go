package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/url"
	"os"
	"strings"
	"text/tabwriter"
)

// printPlan prints an apply or pack-install answer.
func printPlan(stdout io.Writer, b []byte) error {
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
}

// cmdPacks lists starter packs or installs one into a workspace.
func cmdPacks(c *client, rest []string, stdout io.Writer) error {
	if len(rest) == 0 || rest[0] == "list" {
		var out struct {
			Items []struct{ Name, Title, Label, Description string }
		}
		if err := c.getJSON("/api/v1/packs", &out); err != nil {
			return err
		}
		tw := tabwriter.NewWriter(stdout, 0, 2, 2, ' ', 0)
		fmt.Fprintln(tw, "NAME\tDEVICES NEED\tWHAT IT SETS UP")
		for _, p := range out.Items {
			fmt.Fprintf(tw, "%s\t%s\t%s\n", p.Name, p.Label, p.Description)
		}
		return tw.Flush()
	}
	if rest[0] != "install" {
		return errors.New("use: smctl packs [list] | smctl packs install NAME WORKSPACE [--dry-run]")
	}
	fs := flag.NewFlagSet("packs install", flag.ContinueOnError)
	dry := fs.Bool("dry-run", false, "show what would change without changing anything")
	name, rest := firstArg(rest[1:])
	slug, rest := firstArg(rest)
	if err := fs.Parse(rest); err != nil {
		return err
	}
	if name == "" || slug == "" {
		return errors.New("packs install needs a pack name and a workspace slug")
	}
	id, err := c.workspaceID(slug)
	if err != nil {
		return err
	}
	path := "/api/v1/workspaces/" + id + "/packs/" + url.PathEscape(name)
	if *dry {
		path += "?dryRun=true"
	}
	b, err := c.call("POST", path, "", nil, "")
	if err != nil {
		return err
	}
	return printPlan(stdout, b)
}

// cmdSecrets lists, sets or removes workspace secrets. Values are read from
// standard input so they stay out of shell history.
func cmdSecrets(c *client, rest []string, stdin io.Reader, stdout io.Writer) error {
	sub := "list"
	if len(rest) > 0 && (rest[0] == "set" || rest[0] == "rm" || rest[0] == "list") {
		sub, rest = rest[0], rest[1:]
	}
	slug, rest := firstArg(rest)
	if slug == "" {
		return errors.New("use: smctl secrets [list] WORKSPACE | set WORKSPACE NAME < value | rm WORKSPACE NAME")
	}
	id, err := c.workspaceID(slug)
	if err != nil {
		return err
	}
	base := "/api/v1/workspaces/" + id + "/secrets"
	switch sub {
	case "list":
		var out struct {
			Items []struct {
				Name      string `json:"name"`
				UpdatedAt string `json:"updatedAt"`
			}
		}
		if err := c.getJSON(base, &out); err != nil {
			return err
		}
		tw := tabwriter.NewWriter(stdout, 0, 2, 2, ' ', 0)
		fmt.Fprintln(tw, "NAME\tUPDATED")
		for _, s := range out.Items {
			fmt.Fprintf(tw, "%s\t%s\n", s.Name, s.UpdatedAt)
		}
		return tw.Flush()
	case "set":
		name, _ := firstArg(rest)
		if name == "" {
			return errors.New("secrets set needs a name; the value is read from standard input")
		}
		if f, ok := stdin.(*os.File); ok {
			if st, err := f.Stat(); err == nil && st.Mode()&os.ModeCharDevice != 0 {
				fmt.Fprint(stdout, "Value (end with Enter): ")
			}
		}
		line, err := bufio.NewReader(stdin).ReadString('\n')
		if err != nil && !errors.Is(err, io.EOF) {
			return err
		}
		value := strings.TrimRight(line, "\r\n")
		body, _ := json.Marshal(map[string]string{"value": value})
		if _, err := c.call("PUT", base+"/"+url.PathEscape(name), "", bytes.NewReader(body), "application/json"); err != nil {
			return err
		}
		fmt.Fprintf(stdout, "Saved secret %s. Use it as ${secret:%s}.\n", name, name)
		return nil
	default:
		name, _ := firstArg(rest)
		if name == "" {
			return errors.New("secrets rm needs a name")
		}
		if _, err := c.call("DELETE", base+"/"+url.PathEscape(name), "", nil, ""); err != nil {
			return err
		}
		fmt.Fprintf(stdout, "Removed secret %s.\n", name)
		return nil
	}
}

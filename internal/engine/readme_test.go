package engine

import (
	"os"
	"strings"
	"testing"

	"sigs.k8s.io/yaml"
)

// The examples in the README must be definitions the server accepts.
func TestReadmeExamples(t *testing.T) {
	raw, err := os.ReadFile("../../README.md")
	if err != nil {
		t.Fatal(err)
	}
	for heading, compile := range map[string]func([]byte) error{
		"\n## Calculations\n": func(b []byte) error { _, err := CompileCalc(b); return err },
		"\n## Automations\n":  func(b []byte) error { _, err := CompileAutomation(b); return err },
	} {
		_, section, ok := strings.Cut(string(raw), heading)
		_, example, ok2 := strings.Cut(section, "```yaml\n")
		example, _, ok3 := strings.Cut(example, "```")
		if !ok || !ok2 || !ok3 {
			t.Fatalf("no example under %q", heading)
		}
		js, err := yaml.YAMLToJSON([]byte(example))
		if err != nil {
			t.Fatal(err)
		}
		if err := compile(js); err != nil {
			t.Errorf("%q: %v", heading, err)
		}
	}
}

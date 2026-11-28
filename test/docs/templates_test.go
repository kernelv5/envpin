package docs_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// T24 QA: the GitHub issue forms must be valid YAML with the keys GitHub requires.
func TestIssueTemplatesParse(t *testing.T) {
	dir := filepath.Join("..", "..", ".github", "ISSUE_TEMPLATE")
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) < 3 {
		t.Fatalf("want bug_report, feature_request and config, got %d files", len(entries))
	}
	for _, e := range entries {
		raw, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		var doc map[string]any
		if err := yaml.Unmarshal(raw, &doc); err != nil {
			t.Errorf("%s: invalid YAML: %v", e.Name(), err)
			continue
		}
		if e.Name() == "config.yml" {
			if _, ok := doc["contact_links"]; !ok {
				t.Errorf("config.yml: no contact_links")
			}
			continue
		}
		for _, k := range []string{"name", "description", "body"} {
			if _, ok := doc[k]; !ok {
				t.Errorf("%s: missing %q", e.Name(), k)
			}
		}
		ids := map[string]bool{}
		body, _ := doc["body"].([]any)
		hasRequired := false
		for _, b := range body {
			m, _ := b.(map[string]any)
			typ, _ := m["type"].(string)
			switch typ {
			case "markdown", "input", "textarea", "dropdown", "checkboxes":
			default:
				t.Errorf("%s: unknown element type %q", e.Name(), typ)
			}
			if id, _ := m["id"].(string); id != "" {
				if ids[id] {
					t.Errorf("%s: duplicate id %q", e.Name(), id)
				}
				ids[id] = true
			}
			if typ != "markdown" {
				attrs, _ := m["attributes"].(map[string]any)
				if _, ok := attrs["label"]; !ok {
					t.Errorf("%s: element %q has no label", e.Name(), typ)
				}
			}
			if v, ok := m["validations"].(map[string]any); ok && v["required"] == true {
				hasRequired = true
			}
		}
		if !hasRequired {
			t.Logf("%s: no required fields (informational)", e.Name())
		}
		if strings.Contains(string(raw), "\t") {
			t.Errorf("%s: contains a tab character", e.Name())
		}
	}
}

func TestPullRequestTemplateExists(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "..", ".github", "pull_request_template.md"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), "[ ]") {
		t.Errorf("pull request template has no checklist")
	}
}

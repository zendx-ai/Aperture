package agent

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"aperture/internal/buildinfo"
	"aperture/internal/domain"
)

// Exercise the JSON actually shipped to agents, rather than a copied fixture.
// This checks wire acceptance only: browser results and credential authority
// still need integration tests against the public transports.
func TestShippedSkillRecipesMatchCommandContract(t *testing.T) {
	files := shippedSkillMarkdown(t)
	recipe := regexp.MustCompile(`(?s)aperture cli (command|task-save|act|batch)(?: [A-Z_]+)? '([^']+)'`)
	checked := 0
	for _, file := range files {
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		for _, match := range recipe.FindAllSubmatch(data, -1) {
			kind, payload := string(match[1]), match[2]
			if string(payload) == "<json>" { // Syntax placeholder, not an executable recipe.
				continue
			}
			switch kind {
			case "task-save":
				payload = []byte(`{"type":"task.save","requestId":"skill-validation","input":` + string(payload) + `}`)
			case "act":
				payload = []byte(`{"type":"session.act","sessionId":"SESSION_ID","requestId":"skill-validation","action":` + string(payload) + `}`)
			case "batch":
				payload = []byte(`{"type":"session.batch","sessionId":"SESSION_ID","requestId":"skill-validation","input":` + string(payload) + `}`)
			}
			checked++
			var command domain.Command
			if err := json.Unmarshal(payload, &command); err != nil {
				t.Errorf("%s: %s recipe rejected by the command decoder (%T)", file, kind, err)
			}
		}
	}
	if checked == 0 {
		t.Fatal("no shipped JSON recipes found")
	}
}

func TestShippedSkillMarkdownLinksResolve(t *testing.T) {
	link := regexp.MustCompile(`\[[^\]]*\]\(([^)]+)\)`)
	for _, file := range shippedSkillMarkdown(t) {
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		for _, match := range link.FindAllSubmatch(data, -1) {
			target := string(match[1])
			if strings.Contains(target, "://") || strings.HasPrefix(target, "#") {
				continue
			}
			target = strings.SplitN(target, "#", 2)[0]
			if _, err := os.Stat(filepath.Join(filepath.Dir(file), target)); err != nil {
				t.Errorf("%s: unresolved link %s: %v", file, target, err)
			}
		}
	}
}

func shippedSkillMarkdown(t *testing.T) []string {
	t.Helper()
	files := []string{"../../docs/agents/aperture-cli/SKILL.md", "../../docs/agents-setup.md"}
	for _, skill := range buildinfo.ShippedSkills() {
		files = append(files, filepath.Join("../..", filepath.FromSlash(skill)))
	}
	return files
}

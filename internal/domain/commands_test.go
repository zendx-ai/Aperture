package domain

import (
	"encoding/json"
	"os"
	"regexp"
	"slices"
	"testing"
)

func TestQuickLoadingRequiresExactSettings(t *testing.T) {
	for _, policy := range []string{
		`{"images":"block","images":"load"}`, `{"Images":"block"}`,
		`{"rules":[{"action":"block","Action":"allow","resource":"script","pattern":"*"}]}`,
		`{"blockMedia":null}`, `{"hide":[null]}`, `{"rules":[{"pattern":null}]}`,
	} {
		var command Command
		if err := json.Unmarshal([]byte(`{"type":"session.quick","pageLoading":`+policy+`}`), &command); err == nil {
			t.Errorf("accepted ambiguous loading policy %s", policy)
		}
	}
}

func commandsDoc(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile("../../docs/reference/commands.md")
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestEveryCommandAndActionIsDocumented(t *testing.T) {
	rows := map[string]bool{}
	for _, match := range regexp.MustCompile("(?m)^\\|\\s*`([^`]+)`\\s*\\|").FindAllStringSubmatch(commandsDoc(t), -1) {
		rows[match[1]] = true
	}
	for name := range commandSpecs {
		if !rows[name] {
			t.Errorf("docs/reference/commands.md has no row for command %s", name)
		}
	}
	for name := range actionFields {
		if !rows[name] {
			t.Errorf("docs/reference/commands.md has no row for action %s", name)
		}
	}
}

func TestCommandSpecsAreConsistent(t *testing.T) {
	for kind, spec := range commandSpecs {
		for _, field := range spec.Required {
			if !CommandAccepts(kind, field) {
				t.Errorf("%s requires %q but does not accept it", kind, field)
			}
		}
		if !spec.Authority.Valid() {
			t.Errorf("%s declares no valid authority", kind)
		}
	}
}

func TestCommandContractFacts(t *testing.T) {
	var leased, idempotent []string
	counts := map[Authority]int{}
	for kind := range commandSpecs {
		counts[CommandAuthority(kind)]++
		if CommandAccepts(kind, "lease") {
			leased = append(leased, kind)
		}
		if CommandAccepts(kind, "requestId") {
			idempotent = append(idempotent, kind)
		}
	}
	slices.Sort(leased)
	slices.Sort(idempotent)
	wantLeased := []string{"proposal.create", "session.act", "session.attention", "session.batch", "session.bind", "session.evaluate", "session.extract", "session.overrides", "session.rows", "session.pacing", "session.release", "session.stop", "task.preview", "profile.open"}
	wantLeased = append(wantLeased, "session.capture.export")
	slices.Sort(wantLeased)
	if !slices.Equal(leased, wantLeased) {
		t.Errorf("lease-bearing commands changed: %v", leased)
	}
	if len(idempotent) != 31 {
		t.Errorf("requestId-bearing commands changed: %v", idempotent)
	}
	if CommandAuthority("session.files") != AuthorityRead {
		t.Error("file inspection must stay a read operation")
	}
	if counts[AuthorityRead] != 22 || counts[AuthorityRun] != 27 || counts[AuthorityAdmin] != 46 || counts[AuthorityHuman] != 15 {
		t.Errorf("scope classification changed: %v", counts)
	}
	if CommandAuthority("not.a.command").Valid() || CommandAccepts("not.a.command", "lease") {
		t.Error("unknown commands must have no valid authority and accept nothing")
	}
}

package workspace_test

import (
	"os"
	"strings"
	"testing"

	"aperture/internal/domain"
	"aperture/internal/workspace"
)

func TestCollectionMarkdownReadablePunctuation(t *testing.T) {
	browser := newFake()
	browser.records = []domain.ResearchRecord{{Text: "example.com (beta)+\n# heading\n- list\n> quote\n```code```\npipe | slash \\"}}
	w, err := workspace.New(t.TempDir(), browser)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	s := run(t, w, domain.Command{Type: "session.quick"}, human).Data.Session
	c := run(t, w, domain.Command{Type: "session.extract", SessionID: s.ID, Input: raw(domain.ExtractInput{})}, human).Data.Collection
	a := run(t, w, domain.Command{Type: "collection.export", CollectionID: c.ID, Format: "markdown"}, human).Data.Artifact
	path, _, _, err := w.ArtifactFile(a.ID)
	if err != nil {
		t.Fatal(err)
	}
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"example.com (beta)+", `\# heading`, `\- list`, `\> quote`, "\\`\\`\\`code\\`\\`\\`", `pipe \| slash \\`} {
		if !strings.Contains(string(content), want) {
			t.Fatalf("Markdown missing %q: %s", want, content)
		}
	}
}

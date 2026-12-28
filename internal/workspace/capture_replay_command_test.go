package workspace_test

import (
	"testing"

	"aperture/internal/domain"
)

func TestCaptureReplayCommandReadsArchivedTextWithoutInspectingSessions(t *testing.T) {
	w, browser, session, lease := openCaptureFixture(t)
	export := domain.Command{Type: "session.capture.export", SessionID: session.ID, Lease: lease, RequestID: "capture-replay-command"}
	artifact := run(t, w, export, agent).Data.Artifact
	run(t, w, domain.Command{Type: "session.stop", SessionID: session.ID, Lease: lease}, agent)
	run(t, w, domain.Command{Type: "session.quick"}, agent)
	inspections := browser.infoCalls.Load()
	command := domain.Command{Type: "capture.replay", ArtifactID: artifact.ID}
	if domain.CommandAuthorityFor(command) != domain.AuthorityAdmin {
		t.Fatal("capture replay must use administrator authority")
	}
	index := run(t, w, command, agent)
	replay := index.Data.CaptureReplay
	if index.State != nil || replay == nil || !replay.CacheOnly || replay.ArtifactID != artifact.ID || replay.Document != nil || len(replay.Entries) != 1 {
		t.Fatalf("replay index: %+v", index)
	}
	entry := replay.Entries[0]
	query := domain.CaptureLookup{Method: "GET", URL: entry.URL, Resource: entry.Resource, Variant: replay.Variant}
	command.Input = raw(query)
	result := run(t, w, command, agent)
	if result.State != nil || result.Data.CaptureReplay == nil || result.Data.CaptureReplay.Document == nil {
		t.Fatalf("replay document: %+v", result)
	}
	blocks := result.Data.CaptureReplay.Document.Blocks
	if len(blocks) != 1 || blocks[0].Kind != "pre" || blocks[0].Text != "synthetic-example-body" || blocks[0].Target != nil {
		t.Fatalf("replay blocks: %+v", blocks)
	}
	query.URL += "/missing"
	command.Input = raw(query)
	if _, err := w.Execute(t.Context(), command, agent); code(err) != "cache_miss" {
		t.Fatalf("archive miss: %v", err)
	}
	if browser.infoCalls.Load() != inspections || browser.exports.Load() != 1 {
		t.Fatal("replay contacted a live browser")
	}
}

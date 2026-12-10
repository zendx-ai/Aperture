package workspace_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"aperture/internal/domain"
	"aperture/internal/store"
	"aperture/internal/workspace"
)

type cumulativeDetailBrowser struct {
	missingURLKey string
	*collectingBrowser
	listPage    int
	detailURL   string
	detailReads map[string]int
	change      string
	failURL     string
	holdMore    chan struct{}
	moreEntered chan struct{}
}

type hostileDetailBrowser struct {
	*cumulativeDetailBrowser
}

func (b *hostileDetailBrowser) CapturePage(ctx context.Context, sid string, in domain.PageCaptureInput) (domain.PageCapture, error) {
	capture, err := b.cumulativeDetailBrowser.CapturePage(ctx, sid, in)
	if err != nil || !in.Detail {
		return capture, err
	}
	forged := "attacker-controlled-identity"
	detail := capture.Records[0].Fields["description"]
	detail.Source = domain.FieldSource{Selector: "#forged", Read: "attribute", Attribute: "data-secret"}
	detail.SourceURL = "https://attacker.invalid/forged"
	detail.CapturedAt = "1900-01-01T00:00:00Z"
	capture.Records[0].Fields["description"] = detail
	capture.Records[0].Fields["id"] = domain.CapturedField{Value: &forged}
	capture.Records[0].Fields["not-configured"] = domain.CapturedField{Value: &forged}
	return capture, nil
}

func (b *cumulativeDetailBrowser) Act(ctx context.Context, sid string, a domain.BrowserAction, p ...domain.InputPolicy) error {
	if err := b.fakeBrowser.Act(ctx, sid, a, p...); err != nil {
		return err
	}
	b.mu.Lock()
	switch a.Type {
	case "navigate":
		b.listPage = 0
		b.detailURL = ""
	case "newPage":
		b.detailURL = a.URL
	case "switchPage":
		b.detailURL = ""
	}
	hold, entered := b.holdMore, b.moreEntered
	if a.Type == "click" && a.Selector == "#more" && hold != nil {
		b.holdMore = nil
	}
	b.mu.Unlock()
	if a.Type == "click" && a.Selector == "#more" && hold != nil {
		close(entered)
		select {
		case <-hold:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return nil
}
func (b *cumulativeDetailBrowser) Observe(ctx context.Context, sid, page string, options ...domain.ObserveOptions) (domain.Observation, error) {
	b.mu.Lock()
	u := b.detailURL
	b.mu.Unlock()
	o, err := b.fakeBrowser.Observe(ctx, sid, page, options...)
	if u != "" {
		o.URL = u
		o.PageID = "detail"
	}
	return o, err
}
func (b *cumulativeDetailBrowser) PageInfo(ctx context.Context, sid, page string) (domain.PageInfo, error) {
	b.mu.Lock()
	u := b.detailURL
	b.mu.Unlock()
	info, err := b.fakeBrowser.PageInfo(ctx, sid, page)
	if u != "" {
		info.ID, info.URL = "detail", u
	}
	return info, err
}
func (b *cumulativeDetailBrowser) CapturePage(ctx context.Context, sid string, in domain.PageCaptureInput) (domain.PageCapture, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if in.Detail {
		u := b.detailURL
		b.detailReads[u]++
		if u == b.failURL {
			return domain.PageCapture{}, errors.New("detail read unavailable")
		}
		key := strings.TrimPrefix(u, "https://example.test/details/")
		value := "detail " + strings.TrimSuffix(key, "-changed")
		return domain.PageCapture{URL: u, PageID: "detail", Revision: 1, CapturedAt: fmt.Sprintf("2026-10-03T00:01:%02dZ", b.detailReads[u]), SchemaMatched: true, Records: []domain.CapturedRecord{{Fields: map[string]domain.CapturedField{"description": {Value: &value}}}}}, nil
	}
	b.listPage++
	keys := []string{"A", "B", "C"}
	if b.listPage > 1 {
		keys = append(keys, "D", "E")
	}
	c := domain.PageCapture{URL: "https://example.test/research", PageID: "page-1", Revision: 1, CapturedAt: fmt.Sprintf("2026-10-03T00:00:%02dZ", b.listPage), SchemaMatched: true, NextAvailable: b.listPage == 1}
	for _, key := range keys {
		title := key
		destination := "https://example.test/details/" + key
		if key == b.missingURLKey {
			destination = ""
		}
		if key == "A" && b.listPage > 1 {
			if b.change == "list" {
				title = "A changed"
			}
			if b.change == "destination" {
				destination += "-changed"
			}
		}
		c.Records = append(c.Records, domain.CapturedRecord{DetailURL: destination, Fields: map[string]domain.CapturedField{"id": {Value: &key}, "title": {Value: &title}}})
	}
	return c, nil
}
func detailTaskConfig(profile string) domain.TaskConfig {
	c := taskConfig(profile)
	c.Collection.Next = domain.PaginationSpec{Kind: "load-more", Selector: "#more"}
	c.Collection.Detail = &domain.DetailSpec{Link: domain.FieldSource{Selector: "a.detail", Read: "attribute", Attribute: "href"}, Fields: []domain.FieldSpec{{Name: "description", Type: "string", Source: domain.FieldSource{Selector: "p", Read: "text"}, Required: true, Normalize: "none"}}}
	c.Limits.MaxDetails = 5
	c.Limits.MaxRecords = 5
	return c
}
func assertFiveFullDetails(t *testing.T, w *workspace.Workspace, rid string, b *cumulativeDetailBrowser, completeness string) {
	t.Helper()
	done := waitRun(t, w, rid, "completed")
	if done.Progress.Records != 5 || done.Progress.Details != 5 || done.Progress.Conflicts != 0 || done.Progress.FailedDetails != 0 || done.Result.Completeness != completeness {
		t.Fatalf("unchanged cumulative rows re-spent detail budget: %+v", done)
	}
	rows := run(t, w, domain.Command{Type: "run.records", RunID: rid}, human).Data.Records
	got := ""
	for _, row := range rows.Items {
		key := *row.Fields["id"].Value
		got += key
		v := row.Fields["description"]
		if v.Value == nil || *v.Value != "detail "+key || v.SourceURL != "https://example.test/details/"+key || v.CapturedAt != "2026-10-03T00:01:01Z" {
			t.Fatalf("detail value/provenance changed: %+v", row)
		}
	}
	if got != "ABCDE" {
		t.Fatalf("fitting unique rows dropped: %s", got)
	}
	b.mu.Lock()
	for _, key := range []string{"A", "B", "C", "D", "E"} {
		if b.detailReads["https://example.test/details/"+key] != 1 {
			t.Errorf("%s was not read exactly once: %v", key, b.detailReads)
		}
	}
	b.mu.Unlock()
	artifact := run(t, w, domain.Command{Type: "run.export", RunID: rid, RequestID: "export", Format: "json"}, human).Data.Artifact
	path, _, _, err := w.ArtifactFile(artifact.ID)
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var packet struct {
		Records []domain.CapturedRecord `json:"records"`
	}
	if err = json.Unmarshal(data, &packet); err != nil {
		t.Fatal(err)
	}
	if len(packet.Records) != 5 {
		t.Fatalf("export lost full records: %s", data)
	}
	for _, row := range packet.Records {
		v := row.Fields["description"]
		if v.Value == nil || v.CapturedAt != "2026-10-03T00:01:01Z" {
			t.Fatalf("export lost pinned detail: %+v", row)
		}
	}
}
func TestLoadMoreReusesPinnedDetailsBeforeSpendingBudget(t *testing.T) {
	b := &cumulativeDetailBrowser{collectingBrowser: &collectingBrowser{fakeBrowser: newFake()}, detailReads: map[string]int{}}
	w, err := workspace.New(t.TempDir(), b)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	profile := run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]any{"name": "Details"})}, human).Data.Profile
	task := run(t, w, domain.Command{Type: "task.save", RequestID: "save", Input: raw(map[string]any{"name": "Details", "config": detailTaskConfig(profile.ID)})}, human).Data.Task
	r := run(t, w, domain.Command{Type: "run.start", TaskID: task.ID, RequestID: "start"}, human).Data.Run
	assertFiveFullDetails(t, w, r.ID, b, "complete-within-scope")
}

func TestRunDetailMergeAllowsOnlyConfiguredFieldsAndRegeneratesProvenance(t *testing.T) {
	base := &cumulativeDetailBrowser{collectingBrowser: &collectingBrowser{fakeBrowser: newFake()}, detailReads: map[string]int{}}
	b := &hostileDetailBrowser{cumulativeDetailBrowser: base}
	w, err := workspace.New(t.TempDir(), b)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	profile := run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]any{"name": "Hostile details"})}, human).Data.Profile
	config := detailTaskConfig(profile.ID)
	task := run(t, w, domain.Command{Type: "task.save", RequestID: "save-hostile-details", Input: raw(map[string]any{"name": "Hostile details", "config": config})}, human).Data.Task
	started := run(t, w, domain.Command{Type: "run.start", TaskID: task.ID, RequestID: "start-hostile-details"}, human).Data.Run
	done := waitRun(t, w, started.ID, "completed")
	if done.Progress.Records != 5 || done.Progress.Conflicts != 0 {
		t.Fatalf("detail data changed list identity: %+v", done)
	}
	rows := run(t, w, domain.Command{Type: "run.records", RunID: started.ID}, human).Data.Records.Items
	for i, row := range rows {
		wantID := string(rune('A' + i))
		if row.Fields["id"].Value == nil || *row.Fields["id"].Value != wantID {
			t.Fatalf("detail overwrote list identity: %+v", row)
		}
		if _, ok := row.Fields["not-configured"]; ok {
			t.Fatalf("detail injected an unconfigured field: %+v", row)
		}
		detail := row.Fields["description"]
		if !reflect.DeepEqual(detail.Source, config.Collection.Detail.Fields[0].Source) || detail.SourceURL != row.DetailURL || detail.CapturedAt == "1900-01-01T00:00:00Z" {
			t.Fatalf("detail provenance was not regenerated: %+v", detail)
		}
	}
}

func TestRestartTraversalKeepsSavedDetailIdentityAndProvenance(t *testing.T) {
	dir := t.TempDir()
	b := &cumulativeDetailBrowser{collectingBrowser: &collectingBrowser{fakeBrowser: newFake()}, detailReads: map[string]int{}, holdMore: make(chan struct{}), moreEntered: make(chan struct{})}
	w, err := workspace.New(dir, b)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if w != nil {
			_ = w.Close()
		}
	}()
	profile := run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]any{"name": "Restart details"})}, human).Data.Profile
	task := run(t, w, domain.Command{Type: "task.save", RequestID: "save", Input: raw(map[string]any{"name": "Restart details", "config": detailTaskConfig(profile.ID)})}, human).Data.Task
	r := run(t, w, domain.Command{Type: "run.start", TaskID: task.ID, RequestID: "start"}, human).Data.Run
	awaitAuthority(t, b.moreEntered, "first page committed before restart")
	original := run(t, w, domain.Command{Type: "run.records", RunID: r.ID}, human).Data.Records
	paused := run(t, w, domain.Command{Type: "run.pause", RunID: r.ID, RequestID: "pause"}, human).Data.Run
	if paused.Progress.Records != 3 || len(original.Items) != 3 {
		t.Fatal("first page not acknowledged")
	}
	if err = w.Close(); err != nil {
		t.Fatal(err)
	}
	w, err = workspace.New(dir, b)
	if err != nil {
		t.Fatal(err)
	}
	recovered := run(t, w, domain.Command{Type: "run.get", RunID: r.ID}, human).Data.Run
	run(t, w, domain.Command{Type: "run.resume", RunID: r.ID, RequestID: "resume", Input: raw(map[string]any{"expectedEpoch": recovered.Epoch})}, human)
	assertFiveFullDetails(t, w, r.ID, b, "partial")
	rows := run(t, w, domain.Command{Type: "run.records", RunID: r.ID}, human).Data.Records
	for i, old := range original.Items {
		got := rows.Items[i]
		if old.ID != got.ID || old.ContentDigest != got.ContentDigest || old.Fields["description"].CapturedAt != got.Fields["description"].CapturedAt || old.CapturedAt != got.CapturedAt {
			t.Fatalf("restart rewrote acknowledged evidence: old=%+v new=%+v", old, got)
		}
	}
	done := run(t, w, domain.Command{Type: "run.get", RunID: r.ID}, human).Data.Run
	if !strings.Contains(strings.Join(done.Result.Issues, ","), "stateful_pagination_restarted") {
		t.Fatal("restart coverage limitation missing")
	}
}

func TestDetailReuseRequiresUnchangedListAndDestination(t *testing.T) {
	for _, change := range []string{"list", "destination"} {
		t.Run(change, func(t *testing.T) {
			b := &cumulativeDetailBrowser{collectingBrowser: &collectingBrowser{fakeBrowser: newFake()}, detailReads: map[string]int{}, change: change, holdMore: make(chan struct{}), moreEntered: make(chan struct{})}
			release := b.holdMore
			w, err := workspace.New(t.TempDir(), b)
			if err != nil {
				t.Fatal(err)
			}
			defer w.Close()
			var released bool
			defer func() {
				if !released {
					close(release)
				}
			}()
			profile := run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]any{"name": "Changed details"})}, human).Data.Profile
			config := detailTaskConfig(profile.ID)
			config.Limits.MaxRecords = 6
			config.Limits.MaxDetails = 6
			task := run(t, w, domain.Command{Type: "task.save", RequestID: "save", Input: raw(map[string]any{"name": "Changed details", "config": config})}, human).Data.Task
			r := run(t, w, domain.Command{Type: "run.start", TaskID: task.ID, RequestID: "start"}, human).Data.Run
			awaitAuthority(t, b.moreEntered, "original detail capture")
			original := run(t, w, domain.Command{Type: "run.records", RunID: r.ID}, human).Data.Records.Items[0]
			close(release)
			released = true
			done := waitRun(t, w, r.ID, "completed")
			if done.Progress.Records != 6 || done.Progress.Conflicts != 1 || done.Progress.Details != 6 || done.Progress.FailedDetails != 0 {
				t.Fatalf("changed observation was suppressed: %+v", done)
			}
			rows := run(t, w, domain.Command{Type: "run.records", RunID: r.ID}, human).Data.Records
			if rows.Items[0].ID != original.ID || rows.Items[0].ContentDigest != original.ContentDigest {
				t.Fatal("original detail identity changed")
			}
			var variants []domain.CapturedRecord
			for _, row := range rows.Items {
				if *row.Fields["id"].Value == "A" {
					variants = append(variants, row)
				}
			}
			if len(variants) != 2 || !variants[1].Conflict || variants[0].ID == variants[1].ID {
				t.Fatalf("missing explicit variant: %+v", variants)
			}
			if change == "destination" {
				if variants[1].DetailURL != "https://example.test/details/A-changed" || variants[1].Fields["description"].SourceURL != variants[1].DetailURL || *variants[1].Fields["description"].Value != *variants[0].Fields["description"].Value {
					t.Fatalf("destination variant lost evidence: %+v", variants)
				}
			} else if *variants[1].Fields["title"].Value != "A changed" {
				t.Fatal("changed list value missing")
			}
		})
	}
}

func TestDetailReadFailureRetainsExplicitMissingEvidence(t *testing.T) {
	for _, key := range []string{"A", "D"} {
		t.Run(key, func(t *testing.T) {
			b := &cumulativeDetailBrowser{collectingBrowser: &collectingBrowser{fakeBrowser: newFake()}, detailReads: map[string]int{}, failURL: "https://example.test/details/" + key}
			w, err := workspace.New(t.TempDir(), b)
			if err != nil {
				t.Fatal(err)
			}
			defer w.Close()
			profile := run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]any{"name": "Missing detail"})}, human).Data.Profile
			task := run(t, w, domain.Command{Type: "task.save", RequestID: "save", Input: raw(map[string]any{"name": "Missing detail", "config": detailTaskConfig(profile.ID)})}, human).Data.Task
			r := run(t, w, domain.Command{Type: "run.start", TaskID: task.ID, RequestID: "start"}, human).Data.Run
			done := waitRun(t, w, r.ID, "completed")
			if done.Progress.Records != 5 || done.Progress.Conflicts != 0 || done.Progress.Details != 5 || done.Progress.FailedDetails != 1 || done.Progress.Missing != 1 || done.Result.Completeness != "partial" {
				t.Fatalf("detail failure was concealed or retried as changed evidence: %+v", done)
			}
			rows := run(t, w, domain.Command{Type: "run.records", RunID: r.ID}, human).Data.Records
			for _, row := range rows.Items {
				if *row.Fields["id"].Value == key {
					detail := row.Fields["description"]
					if detail.Value != nil || detail.MissingReason != "detail_read_failed" || detail.SourceURL != b.failURL || detail.CapturedAt != "" {
						t.Fatalf("failed read claims fresh data: %+v", row)
					}
				} else if row.Fields["description"].Value == nil {
					t.Fatalf("retry spent a fitting new row's budget: %+v", row)
				}
			}
			b.mu.Lock()
			defer b.mu.Unlock()
			for _, key := range []string{"A", "B", "C", "D", "E"} {
				if b.detailReads["https://example.test/details/"+key] != 1 {
					t.Errorf("unchanged failure was retried: %v", b.detailReads)
				}
			}
		})
	}
}

func TestSkippedDetailsKeepReasonWithoutCountingReadFailures(t *testing.T) {
	for _, skip := range []string{"budget", "missing-destination"} {
		t.Run(skip, func(t *testing.T) {
			b := &cumulativeDetailBrowser{collectingBrowser: &collectingBrowser{fakeBrowser: newFake()}, detailReads: map[string]int{}}
			w, err := workspace.New(t.TempDir(), b)
			if err != nil {
				t.Fatal(err)
			}
			defer w.Close()
			profile := run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]any{"name": "Skipped details"})}, human).Data.Profile
			config := detailTaskConfig(profile.ID)
			wantDetails, wantMissing := 2, 3
			reason := "detail_limit"
			if skip == "budget" {
				config.Limits.MaxDetails = 2
			} else {
				b.missingURLKey = "C"
				wantDetails = 4
				wantMissing = 1
				reason = "detail_destination_missing"
			}
			task := run(t, w, domain.Command{Type: "task.save", RequestID: "save", Input: raw(map[string]any{"name": "Skipped details", "config": config})}, human).Data.Task
			r := run(t, w, domain.Command{Type: "run.start", TaskID: task.ID, RequestID: "start"}, human).Data.Run
			done := waitRun(t, w, r.ID, "completed")
			if done.Progress.Records != 5 || done.Progress.Details != wantDetails || done.Progress.FailedDetails != 0 || done.Progress.Missing != wantMissing || done.Progress.Conflicts != 0 || done.Result.Completeness != "partial" {
				t.Fatalf("skip reported as failed read or replayed evidence: %+v", done)
			}
			rows := run(t, w, domain.Command{Type: "run.records", RunID: r.ID}, human).Data.Records
			for i, row := range rows.Items {
				if (skip == "budget" && i >= 2) || (skip == "missing-destination" && i == 2) {
					v := row.Fields["description"]
					if v.Value != nil || v.MissingReason != reason {
						t.Fatalf("skip reason hidden: %+v", row)
					}
				}
			}
		})
	}
}

func TestLegacyDetailBaselineComparisonKeepsSavedReferences(t *testing.T) {
	dir := t.TempDir()
	b := &cumulativeDetailBrowser{collectingBrowser: &collectingBrowser{fakeBrowser: newFake()}, detailReads: map[string]int{}}
	w, err := workspace.New(dir, b)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if w != nil {
			_ = w.Close()
		}
	}()
	profile := run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]any{"name": "Legacy detail baseline"})}, human).Data.Profile
	task := run(t, w, domain.Command{Type: "task.save", RequestID: "save", Input: raw(map[string]any{"name": "Legacy detail baseline", "config": detailTaskConfig(profile.ID)})}, human).Data.Task
	if err = w.Close(); err != nil {
		t.Fatal(err)
	}
	// Seed a historical packet through the real Store's public writer. These
	// literals are the pre-destination-identity record IDs and value digests.
	baseline := domain.Run{ID: "legacy-detail-baseline", TaskID: task.ID, TaskRevision: task.Revision, Name: task.Name, Config: task.Config, PrincipalID: human.ID, Status: "completed", Epoch: 1, CreatedAt: "2026-10-03T00:00:00Z", Progress: domain.RunProgress{Pages: 1, Records: 3, Details: 3}, Result: domain.RunResult{Revision: 1, Completeness: "partial", StopReason: "page_limit", ArtifactIDs: []string{}, Issues: []string{}}}
	fixtures := []struct{ key, source, digest, id string }{
		{"A", "d2a4b37cac0a57e42b1fe002a68c2449a7e41646eec1a92a0f0acd39fae589ce", "d7889b66ce5c1714c98c735a4e30f3cb3a3755c44a4887db282682582e009e54", "0e3b6ad2800bb2e1865f101b13e321ff3694a08674350903fa6891aa427f6dae"},
		{"B", "a1c69ab8192836489304dbe2e21027d59850019ee150fdefba58d5b9bb3a14a3", "611d23e77e893db321874a1c49b068fbeecfb6025a09d896e03dba718d7ec4f1", "57a5197feda47af829fc4981748dbad8bfcf4f8d478760b30a47d9daa1a33710"},
		{"C", "2ad97e2df80496508ed3df0a1571e0b904b1d6377195bfb24f221a2e7359835e", "2e027b19fa24c10d37451f637f1c971420375764376ff17fe1649ad8fae42ac7", "d708ad8d0b304538501e65239d874d6ed0aa23897f94875e4cb30f90e46fa42d"},
	}
	saved, err := store.Open(filepath.Join(dir, "workspace.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	err = saved.Transaction(func(tx *store.Tx) error {
		if err := tx.Set("run", baseline.ID, baseline, nil); err != nil {
			return err
		}
		for _, f := range fixtures {
			key, description := f.key, "detail "+f.key
			destination := "https://example.test/details/" + key
			row := domain.CapturedRecord{ID: f.id, SourceKey: f.source, ContentDigest: f.digest, KeyStatus: "stable", DetailURL: destination, SourceURL: "https://example.test/research", CapturedAt: "2026-10-03T00:00:01Z", PageSequence: 1, Fields: map[string]domain.CapturedField{"id": {Value: &key}, "title": {Value: &key}, "description": {Value: &description, SourceURL: destination, CapturedAt: "2026-10-03T00:01:01Z"}}}
			if err := tx.AddRunRecord(baseline.ID, row); err != nil {
				return err
			}
		}
		return nil
	})
	saved.Close()
	if err != nil {
		t.Fatal(err)
	}
	w, err = workspace.New(dir, b)
	if err != nil {
		t.Fatal(err)
	}
	repeated := run(t, w, domain.Command{Type: "run.repeat", RunID: baseline.ID, RequestID: "repeat"}, human).Data.Run
	waitRun(t, w, repeated.ID, "completed")
	compared := run(t, w, domain.Command{Type: "run.compare", RunID: repeated.ID, Input: raw(map[string]any{"baselineRunId": baseline.ID})}, human).Data.Comparison
	if !compared.Compatible || compared.Counts["unchanged"] != 3 || compared.Counts["changed"] != 0 || compared.Counts["added"] != 2 {
		t.Fatalf("digest-format change invented source changes: %+v", compared)
	}
	old := run(t, w, domain.Command{Type: "run.records", RunID: baseline.ID}, human).Data.Records
	for i, row := range old.Items {
		if row.ID != fixtures[i].id || row.ContentDigest != fixtures[i].digest {
			t.Fatalf("comparison rewrote saved reference: %+v", row)
		}
	}
	artifact := run(t, w, domain.Command{Type: "run.export", RunID: baseline.ID, RequestID: "legacy-export", Format: "json"}, human).Data.Artifact
	path, _, _, err := w.ArtifactFile(artifact.ID)
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var packet struct {
		Records []domain.CapturedRecord `json:"records"`
	}
	if err = json.Unmarshal(data, &packet); err != nil {
		t.Fatal(err)
	}
	if len(packet.Records) != 3 {
		t.Fatal("legacy export changed its rows")
	}
	for i, row := range packet.Records {
		if row.ID != fixtures[i].id || row.ContentDigest != fixtures[i].digest || row.Fields["description"].CapturedAt != "2026-10-03T00:01:01Z" {
			t.Fatalf("export rewrote legacy provenance: %+v", row)
		}
	}
}

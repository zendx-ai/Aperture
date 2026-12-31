package browser

import (
	"encoding/json"
	"strconv"
	"strings"
	"testing"

	"aperture/internal/domain"
)

func recordSampleRequest(d *sessionDiagnostics, id, url string) {
	d.append(domain.DiagnosticEntry{RequestID: id, PageID: "tab", URL: url, Method: "GET", Type: "Fetch", StartedAt: "2026-12-30T00:00:00Z"}, true)
	d.updateRequest("tab", id, "", func(e *domain.DiagnosticEntry) {
		e.Status = 200
		e.File.HasTransfer = true
	})
	d.updateRequest("tab", id, "", func(e *domain.DiagnosticEntry) {
		e.Bytes = 2048
		e.FinishedAt = "2026-12-30T00:00:01Z"
	})
}

func BenchmarkDiagnosticTraffic(b *testing.B) {
	d := &sessionDiagnostics{pages: map[string]*diagnosticPage{}}
	address := "https://fixture.example/catalogue/" + strings.Repeat("item-", 16)
	b.ReportAllocs()
	for b.Loop() {
		recordSampleRequest(d, "last", address)
	}
}

// Retained data and eviction limits are part of the public diagnostics contract.
func TestDiagnosticBudgetMatchesRowsAfterUpdatesAndEviction(t *testing.T) {
	d := &sessionDiagnostics{pages: map[string]*diagnosticPage{}}
	for i := range diagnosticEntries + 60 {
		id := strconv.Itoa(i)
		recordSampleRequest(d, id, "https://fixture.example/測試/<>"+strings.Repeat("x", i%54))
		d.append(domain.DiagnosticEntry{PageID: "tab", Level: "info", Text: "<tag> & 你好 " + id}, false)
	}
	page := d.pages["tab"]
	total := 0
	for _, buf := range []*diagnosticBuffer{&page.console, &page.network} {
		size := 0
		for _, row := range buf.items {
			raw, err := json.Marshal(row)
			if err != nil {
				t.Fatal(err)
			}
			size += len(raw) + 512
		}
		if size != buf.bytes || len(buf.items) != diagnosticEntries || buf.dropped == 0 {
			t.Fatalf("bad retention after updates: size %d, accounted %d, entries %d, dropped %d", size, buf.bytes, len(buf.items), buf.dropped)
		}
		total += size
	}
	if d.bytes != total || d.networkDroppedCount != 60 {
		t.Fatalf("total %d, expected %d, dropped %d", d.bytes, total, d.networkDroppedCount)
	}
}

package workspace

import (
	"aperture/internal/domain"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"slices"
)

type recordEncoder interface {
	Begin() error
	Record(domain.CapturedRecord) error
	End() error
}

func newRecordEncoder(format string, out io.Writer, r, public domain.Run) (recordEncoder, string, error) {
	switch format {
	case "json":
		return &jsonRecords{out: out, encoder: json.NewEncoder(out), run: public, first: true}, "application/json", nil
	case "csv":
		if err := writeExport(out, "\xef\xbb\xbf"); err != nil {
			return nil, "", err
		}
		writer := csv.NewWriter(out)
		writer.UseCRLF = true
		fields := []string{}
		for _, field := range r.Config.Collection.Fields {
			fields = append(fields, field.Name)
		}
		if detail := r.Config.Collection.Detail; detail != nil {
			for _, field := range detail.Fields {
				fields = append(fields, field.Name)
			}
		}
		return &csvRecords{out: writer, run: r, fields: fields}, "text/csv; charset=utf-8", nil
	case "markdown":
		return &markdownRecords{out: out, run: r}, "text/markdown; charset=utf-8", nil
	}
	return nil, "", fail("validation_error", "Choose json, csv or markdown.", 400)
}
func writeExport(out io.Writer, value string) error { _, err := io.WriteString(out, value); return err }
func missingText(field domain.CapturedField) string {
	if field.Value != nil {
		return *field.Value
	}
	return "[missing: " + field.MissingReason + "]"
}

type jsonRecords struct {
	out     io.Writer
	encoder *json.Encoder
	run     domain.Run
	first   bool
}

func (e *jsonRecords) Begin() error {
	if err := writeExport(e.out, `{"format":"aperture-result-v1","run":`); err != nil {
		return err
	}
	if err := e.encoder.Encode(e.run); err != nil {
		return err
	}
	return writeExport(e.out, `,"records":[`)
}
func (e *jsonRecords) Record(row domain.CapturedRecord) error {
	if !e.first {
		if err := writeExport(e.out, ","); err != nil {
			return err
		}
	}
	e.first = false
	return e.encoder.Encode(row)
}
func (e *jsonRecords) End() error { return writeExport(e.out, "]}\n") }

type csvRecords struct {
	out    *csv.Writer
	run    domain.Run
	fields []string
}

func (e *csvRecords) Begin() error {
	return e.out.Write(append([]string{"record_id", "source_key", "source_url", "captured_at", "key_status", "completeness", "stop_reason", "query_context"}, e.fields...))
}
func (e *csvRecords) Record(row domain.CapturedRecord) error {
	values := []string{row.ID, row.SourceKey, row.SourceURL, row.CapturedAt, row.KeyStatus, e.run.Result.Completeness, e.run.Result.StopReason, string(canonicalJSON(e.run.Config.Parameters))}
	for _, key := range e.fields {
		values = append(values, missingText(row.Fields[key]))
	}
	for i := range values {
		values[i] = csvCell(values[i])
	}
	return e.out.Write(values)
}
func (e *csvRecords) End() error { e.out.Flush(); return e.out.Error() }

type markdownRecords struct {
	out io.Writer
	run domain.Run
}

func (e *markdownRecords) Begin() error {
	return writeExport(e.out, fmt.Sprintf("# %s\n\nRun: %s\n\nCoverage: %s; stop: %s\n\nQuery: `%s`\n", markdownEscape(e.run.Name), e.run.ID, e.run.Result.Completeness, e.run.Result.StopReason, markdownEscape(string(canonicalJSON(e.run.Config.Parameters)))))
}
func (e *markdownRecords) Record(row domain.CapturedRecord) error {
	if err := writeExport(e.out, fmt.Sprintf("\n## %s\n\nSource: %s\n\nCaptured: %s\n", row.ID, markdownEscape(row.SourceURL), row.CapturedAt)); err != nil {
		return err
	}
	for _, key := range slices.Sorted(maps.Keys(row.Fields)) {
		if err := writeExport(e.out, fmt.Sprintf("\n- %s: %s\n", markdownEscape(key), markdownEscape(missingText(row.Fields[key])))); err != nil {
			return err
		}
	}
	return nil
}
func (e *markdownRecords) End() error { return nil }

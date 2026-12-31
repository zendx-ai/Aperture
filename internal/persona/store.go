package persona

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"aperture/internal/domain"
	"aperture/internal/privatefs"
)

type Store struct {
	root string
}

func NewStore(dataDir string) *Store {
	return &Store{root: filepath.Join(dataDir, "personas")}
}

func (s *Store) Root() string { return s.root }

func (s *Store) docPath(id string, revision int) (string, error) {
	if !validID(id) || revision < 1 {
		return "", fmt.Errorf("invalid persona reference %q rev %d", id, revision)
	}
	return filepath.Join(s.root, id, strconv.Itoa(revision)+".json"), nil
}

func (s *Store) Save(doc PersonaDocument) (PersonaDocument, error) {
	if doc.SchemaVersion == 0 {
		doc.SchemaVersion = DocumentSchemaVersion
	}
	if doc.Revision == 0 {
		doc.Revision = 1
	}
	if doc.CapturedAt == "" {
		doc.CapturedAt = time.Now().UTC().Format(time.RFC3339Nano)
	}
	if err := doc.ValidateBasic(); err != nil {
		return PersonaDocument{}, err
	}
	digest, err := doc.CanonicalDigest()
	if err != nil {
		return PersonaDocument{}, err
	}
	if doc.Digest != "" && doc.Digest != digest {
		return PersonaDocument{}, fmt.Errorf("persona digest mismatch")
	}
	doc.Digest = digest
	raw, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return PersonaDocument{}, err
	}
	if len(raw) > MaxDocumentBytes {
		return PersonaDocument{}, fmt.Errorf("persona document exceeds %d bytes", MaxDocumentBytes)
	}
	target, err := s.docPath(doc.ID, doc.Revision)
	if err != nil {
		return PersonaDocument{}, err
	}
	if err := privatefs.EnsureDir(filepath.Dir(target)); err != nil {
		return PersonaDocument{}, err
	}
	if err := privatefs.WriteFile(target, raw); err != nil {
		return PersonaDocument{}, err
	}
	return doc, nil
}

func (s *Store) Load(id string, revision int) (*PersonaDocument, error) {
	target, err := s.docPath(id, revision)
	if err != nil {
		return nil, err
	}
	info, err := os.Lstat(target)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > MaxDocumentBytes {
		return nil, fmt.Errorf("persona file is invalid or exceeds size limit")
	}
	raw, err := os.ReadFile(target)
	if err != nil {
		return nil, err
	}
	doc, err := ParseAndVerify(raw)
	if err != nil {
		return nil, err
	}
	if doc.ID != id || doc.Revision != revision {
		return nil, fmt.Errorf("persona file identity does not match path")
	}
	return doc, nil
}

func (s *Store) LoadLatest(id string) (*PersonaDocument, error) {
	if !validID(id) {
		return nil, fmt.Errorf("invalid persona id %q", id)
	}
	dir := filepath.Join(s.root, id)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	best := 0
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		revStr := strings.TrimSuffix(entry.Name(), ".json")
		rev, convErr := strconv.Atoi(revStr)
		if convErr == nil && rev > best {
			best = rev
		}
	}
	if best == 0 {
		return nil, os.ErrNotExist
	}
	return s.Load(id, best)
}

func (s *Store) ListSummaries(usage map[string]int) ([]domain.PersonaSummary, error) {
	entries, err := os.ReadDir(s.root)
	if err != nil {
		if os.IsNotExist(err) {
			return []domain.PersonaSummary{}, nil
		}
		return nil, err
	}
	out := make([]domain.PersonaSummary, 0, len(entries))
	for _, entry := range entries {
		if !entry.IsDir() || !validID(entry.Name()) {
			continue
		}
		doc, err := s.LoadLatest(entry.Name())
		if err != nil {
			continue
		}
		used := 0
		if usage != nil {
			used = usage[doc.ID]
		}
		out = append(out, Summarize(*doc, used))
	}
	slices.SortFunc(out, func(a, b domain.PersonaSummary) int {
		if cmp := strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)); cmp != 0 {
			return cmp
		}
		return strings.Compare(a.ID, b.ID)
	})
	return out, nil
}

func (s *Store) Delete(id string) error {
	if !validID(id) {
		return fmt.Errorf("invalid persona id %q", id)
	}
	target := filepath.Join(s.root, id)
	if _, err := os.Lstat(target); err != nil {
		return err
	}
	return os.RemoveAll(target)
}

func (s *Store) RemoveRevision(id string, revision int) error {
	target, err := s.docPath(id, revision)
	if err != nil {
		return err
	}
	if err := os.Remove(target); err != nil && !os.IsNotExist(err) {
		return err
	}
	_ = os.Remove(filepath.Dir(target))
	return nil
}

func ParseAndVerify(raw []byte) (*PersonaDocument, error) {
	if len(raw) == 0 || len(raw) > MaxDocumentBytes {
		return nil, fmt.Errorf("persona document size must be between 1 and %d bytes", MaxDocumentBytes)
	}
	var doc PersonaDocument
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, fmt.Errorf("invalid persona JSON: %w", err)
	}
	if err := doc.ValidateBasic(); err != nil {
		return nil, err
	}
	expected, err := doc.CanonicalDigest()
	if err != nil {
		return nil, err
	}
	if doc.Digest != "" && doc.Digest != expected {
		return nil, fmt.Errorf("persona digest verification failed")
	}
	doc.Digest = expected
	return &doc, nil
}

func Summarize(doc PersonaDocument, usedByProfiles int) domain.PersonaSummary {
	return domain.PersonaSummary{
		ID:             doc.ID,
		Revision:       doc.Revision,
		Name:           doc.Name,
		Digest:         doc.Digest,
		Provenance:     doc.Provenance,
		Platform:       doc.Platform,
		Arch:           doc.Arch,
		BrowserMajor:   doc.Browser.Major,
		WebGLRenderer:  doc.WebGL.Renderer,
		FontCount:      len(doc.Fonts.Families),
		UpdatedAt:      doc.CapturedAt,
		UsedByProfiles: usedByProfiles,
	}
}

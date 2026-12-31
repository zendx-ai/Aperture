package browser

import (
	"context"
	"strings"
	"time"

	"aperture/internal/domain"
	"github.com/go-rod/rod"
	"github.com/go-rod/rod/lib/proto"
)

func (s *running) currentRodPage() (*rod.Page, error) {
	s.mu.Lock()
	ps := s.pages[s.active]
	s.mu.Unlock()
	if ps == nil || ps.page == nil {
		return nil, failure("page_closed", "No active page is available for storageState.")
	}
	return ps.page, nil
}

// ExportOriginStorage reads localStorage entries for the specified HTTP(S)
// origins using CDP DOMStorage on a session's active page.
func (r *Runtime) ExportOriginStorage(ctx context.Context, sessionID string, origins []string) ([]domain.StorageStateOrigin, error) {
	s, err := r.get(sessionID)
	if err != nil {
		return nil, err
	}
	page, err := s.currentRodPage()
	if err != nil {
		return nil, err
	}
	callCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	client := page.Context(callCtx)
	_ = (proto.DOMStorageEnable{}).Call(client)

	out := make([]domain.StorageStateOrigin, 0, len(origins))
	seen := map[string]bool{}
	for _, raw := range origins {
		o, err := domain.CanonicalOrigin(raw)
		if err != nil || seen[o] {
			continue
		}
		seen[o] = true
		res, err := (proto.DOMStorageGetDOMStorageItems{
			StorageID: &proto.DOMStorageStorageID{
				SecurityOrigin: o,
				IsLocalStorage: true,
			},
		}).Call(client)
		if err != nil || len(res.Entries) == 0 {
			continue
		}
		entries := make([]domain.StorageStateEntry, 0, len(res.Entries))
		for _, pair := range res.Entries {
			if len(pair) == 2 {
				entries = append(entries, domain.StorageStateEntry{Name: pair[0], Value: pair[1]})
			}
		}
		if len(entries) > 0 {
			out = append(out, domain.StorageStateOrigin{Origin: o, LocalStorage: entries})
		}
	}
	return out, nil
}

// ImportOriginStorage writes localStorage entries per origin using CDP
// DOMStorage, reporting an explicit ItemOutcome for every origin entry.
func (r *Runtime) ImportOriginStorage(ctx context.Context, sessionID string, origins []domain.StorageStateOrigin) ([]domain.ItemOutcome, error) {
	s, err := r.get(sessionID)
	if err != nil {
		return nil, err
	}
	page, err := s.currentRodPage()
	if err != nil {
		return nil, err
	}
	callCtx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	client := page.Context(callCtx)
	_ = (proto.DOMStorageEnable{}).Call(client)

	var outcomes []domain.ItemOutcome
	idx := 0
	for _, originEntry := range origins {
		o, err := domain.CanonicalOrigin(originEntry.Origin)
		if err != nil {
			outcomes = append(outcomes, domain.ItemOutcome{
				Index:   idx,
				Key:     strings.TrimSpace(originEntry.Origin),
				Status:  "failed",
				Code:    "invalid_origin",
				Message: "Origin must be a valid HTTP(S) origin.",
			})
			idx++
			continue
		}
		sid := &proto.DOMStorageStorageID{SecurityOrigin: o, IsLocalStorage: true}
		for _, kv := range originEntry.LocalStorage {
			err := (proto.DOMStorageSetDOMStorageItem{
				StorageID: sid,
				Key:       kv.Name,
				Value:     kv.Value,
			}).Call(client)
			if err != nil {
				outcomes = append(outcomes, domain.ItemOutcome{
					Index:   idx,
					Key:     o + "#" + kv.Name,
					Status:  "failed",
					Code:    "storage_rejected",
					Message: sanitizeErrorText(err.Error()),
				})
			} else {
				outcomes = append(outcomes, domain.ItemOutcome{
					Index:  idx,
					Key:    o + "#" + kv.Name,
					Status: "applied",
				})
			}
			idx++
		}
	}
	return outcomes, nil
}

package workspace

import "aperture/internal/domain"

// Only in-memory inspection and edits run under the grant fence. Reading
// network responses and sending them to Chrome happen outside this call.
func (w *Workspace) pageOverrides(c domain.Command, p domain.Principal, input domain.PageOverrideInput) (*domain.PageOverrideResult, error) {
	w.controlMu.Lock()
	defer w.controlMu.Unlock()
	generation, err := w.grantLocked(c.SessionID, p, c.Lease)
	if err != nil {
		return nil, err
	}
	result, err := w.runtime.PageOverrides(c.SessionID, generation, input)
	if err != nil {
		return nil, asError(err)
	}
	result.Generation = generation
	w.touch(c.SessionID)
	return result, nil
}

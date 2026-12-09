package domain

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
)

// Only recorded evidence participates. Labels and presentation timestamps do not.
func AttentionEvidenceRevision(value any) int {
	encoded, _ := json.Marshal(attentionEvidence(value))
	digest := sha256.Sum256(encoded)
	return int(binary.BigEndian.Uint64(digest[:8])>>12) + 1
}
func attentionEvidence(value any) any {
	switch v := value.(type) {
	case Operation:
		return map[string]any{"type": v.Type, "status": v.Status, "detail": v.Detail, "completedAt": v.CompletedAt, "dialog": v.Dialog, "dialogEvents": v.DialogEvents}
	case Proposal:
		return map[string]any{"status": v.Status, "action": v.Action, "verification": v.Verification, "evidence": v.Evidence, "error": v.Error, "destination": v.Destination}
	case RunSummary:
		return map[string]any{"status": v.Status, "epoch": v.Epoch, "attention": v.Attention, "result": v.Result}
	case []any:
		values := make([]any, len(v))
		for i, item := range v {
			values[i] = attentionEvidence(item)
		}
		return values
	default:
		return value
	}
}

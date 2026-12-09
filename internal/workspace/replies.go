package workspace

import (
	"aperture/internal/domain"
	"aperture/internal/store"
	"bytes"
	"encoding/json"
	"errors"
	"time"
)

type sensitiveReplyBinding struct {
	CredentialID string `json:"credentialId"`
	Client       string `json:"client"`
	Command      string `json:"command"`
	SessionID    string `json:"sessionId"`
	RequestID    string `json:"requestId"`
	Generation   int    `json:"generation"`
}
type sensitiveReservation struct {
	ID          string                `json:"id"`
	Binding     sensitiveReplyBinding `json:"binding"`
	Fingerprint string                `json:"fingerprint"`
	ExpiresAt   time.Time             `json:"expiresAt"`
	Expired     bool                  `json:"expired,omitempty"`
}

type sealedSensitiveReply struct {
	Binding     sensitiveReplyBinding `json:"binding"`
	Fingerprint string                `json:"fingerprint"`
	Reply       json.RawMessage       `json:"reply"`
}

// authorize rechecks current authority; valid checks the committed grant or
// reservation, including an attach ticket's consumption and expiry.
func (w *Workspace) sensitiveReply(binding sensitiveReplyBinding, payload any, at time.Time, authorize func() error, valid func(sensitiveReservation) bool, transition func(*store.Tx, sensitiveReservation) (any, error)) (json.RawMessage, error) {
	w.repliesMu.Lock()
	defer w.repliesMu.Unlock()
	if binding.CredentialID == "" || binding.Client == "" || binding.SessionID == "" || binding.RequestID == "" || binding.Generation < 1 || !domain.CommandAuthority(binding.Command).Valid() {
		return nil, fail("validation_error", "Provide a complete sensitive reply binding.", 400)
	}
	if authorize == nil || valid == nil {
		return nil, fail("authority_required", "Sensitive replay requires current authorization and grant checks.", 403)
	}
	if err := authorize(); err != nil {
		return nil, err
	}
	id := hash(canonicalJSON([]string{binding.CredentialID, binding.Client, binding.RequestID}))
	encoded, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	var decoded any
	decoder := json.NewDecoder(bytes.NewReader(encoded))
	decoder.UseNumber()
	if err = decoder.Decode(&decoded); err != nil {
		return nil, err
	}
	fingerprintData, err := json.Marshal(struct {
		Command, Session string
		Payload          any
	}{binding.Command, binding.SessionID, decoded})
	if err != nil {
		return nil, err
	}
	fingerprint := hash(fingerprintData)
	var reservation sensitiveReservation
	found, err := w.store.Get("sensitive-reply", id, &reservation)
	if err != nil {
		return nil, err
	}
	if found {
		if reservation.Fingerprint != fingerprint || reservation.Binding.CredentialID != binding.CredentialID || reservation.Binding.Client != binding.Client || reservation.Binding.Command != binding.Command || reservation.Binding.SessionID != binding.SessionID || reservation.Binding.RequestID != binding.RequestID {
			return nil, fail("request_conflict", "Use a new request ID for a different payload.", 409)
		}
		if !at.Before(reservation.ExpiresAt) || binding.Generation != reservation.Binding.Generation || !valid(reservation) {
			if err := w.clearSensitiveReply(reservation); err != nil {
				return nil, err
			}
			return nil, fail("replay_expired", "This reply expired; inspect current control before a new request.", 409)
		}
		secret, err := w.store.Secret("sensitive-reply", id)
		if err != nil {
			return nil, err
		}
		var sealed sealedSensitiveReply
		if secret == "" || w.unseal(secret, &sealed) != nil || sealed.Binding != reservation.Binding || sealed.Fingerprint != fingerprint || !json.Valid(sealed.Reply) {
			if err := w.clearSensitiveReply(reservation); err != nil {
				return nil, err
			}
			return nil, fail("replay_expired", "This private reply is no longer available; inspect current control.", 409)
		}
		return sealed.Reply, nil
	}
	if transition == nil {
		return nil, fail("validation_error", "Provide the sensitive reply transition.", 400)
	}
	reservation = sensitiveReservation{ID: id, Binding: binding, Fingerprint: fingerprint, ExpiresAt: at.Add(10 * time.Minute)}
	var reply json.RawMessage
	err = w.store.Transaction(func(tx *store.Tx) error {
		value, err := transition(tx, reservation)
		if err != nil {
			return err
		}
		reply, err = json.Marshal(value)
		if err != nil {
			return err
		}
		sealed, err := w.seal(sealedSensitiveReply{Binding: binding, Fingerprint: fingerprint, Reply: reply})
		if err != nil {
			return err
		}
		return tx.Set("sensitive-reply", id, reservation, &sealed)
	})
	if err != nil {
		return nil, err
	}
	return reply, nil
}

func (w *Workspace) clearSensitiveReply(reservation sensitiveReservation) error {
	empty := ""
	reservation.Expired = true
	return w.store.Transaction(func(tx *store.Tx) error { return tx.Set("sensitive-reply", reservation.ID, reservation, &empty) })
}

func (w *Workspace) expireSensitiveReplies(at time.Time) error {
	w.repliesMu.Lock()
	defer w.repliesMu.Unlock()
	var reservations []sensitiveReservation
	if err := w.store.List("sensitive-reply", &reservations); err != nil {
		return err
	}
	var notes []domain.ResumeNote
	if err := w.store.List("resume-note", &notes); err != nil {
		return err
	}
	return w.store.Transaction(func(tx *store.Tx) error {
		empty := ""
		for _, reservation := range reservations {
			if reservation.ID == "" {
				return errors.New("invalid sensitive reply reservation")
			}
			if !reservation.Expired && !at.Before(reservation.ExpiresAt) {
				reservation.Expired = true
				if err := tx.Set("sensitive-reply", reservation.ID, reservation, &empty); err != nil {
					return err
				}
			}
		}
		for _, note := range notes {
			expires, err := time.Parse(time.RFC3339Nano, note.ExpiresAt)
			if err != nil {
				return errors.New("invalid resume note expiry")
			}
			if !at.Before(expires) {
				if err := tx.Remove("resume-note", note.ID); err != nil {
					return err
				}
			}
		}
		return nil
	})
}

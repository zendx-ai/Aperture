package workspace

import (
	"aperture/internal/store"
	"bytes"
	"encoding/json"
	"errors"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestSensitiveReplay(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "workspace.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	w := &Workspace{store: st, key: bytes.Repeat([]byte{7}, 32)}
	binding := sensitiveReplyBinding{CredentialID: "credential", Client: "client", Command: "session.recover", SessionID: "session", RequestID: "request", Generation: 2}
	at := time.Date(2026, 10, 11, 0, 0, 0, 0, time.UTC)
	var calls atomic.Int32
	authorize := func() error { return nil }
	grantValid := true
	valid := func(s sensitiveReservation) bool { return grantValid && s.Binding.Generation == 2 }
	transition := func(tx *store.Tx, s sensitiveReservation) (any, error) {
		calls.Add(1)
		if err := tx.Set("grant", "current", map[string]int{"generation": s.Binding.Generation}, nil); err != nil {
			return nil, err
		}
		return map[string]string{"token": "private-lease", "note": "private-note"}, nil
	}
	first, err := w.sensitiveReply(binding, map[string]string{"intent": "same"}, at, authorize, valid, transition)
	if err != nil {
		t.Fatal(err)
	}
	replay, err := w.sensitiveReply(binding, map[string]string{"intent": "same"}, at.Add(9*time.Minute), authorize, valid, transition)
	if err != nil || !bytes.Equal(first, replay) || calls.Load() != 1 {
		t.Fatalf("replay changed or redispatched: %s %v calls=%d", replay, err, calls.Load())
	}
	_, err = w.sensitiveReply(binding, map[string]string{"intent": "different"}, at, authorize, valid, transition)
	if errorCode(err) != "request_conflict" {
		t.Fatalf("changed payload: %v", err)
	}
	changed := binding
	changed.SessionID = "other"
	_, err = w.sensitiveReply(changed, map[string]string{"intent": "same"}, at, authorize, valid, transition)
	if errorCode(err) != "request_conflict" {
		t.Fatalf("changed session: %v", err)
	}
	denied := func() error { return fail("scope_required", "Authorization revoked.", 403) }
	_, err = w.sensitiveReply(binding, map[string]string{"intent": "same"}, at, denied, valid, transition)
	if errorCode(err) != "scope_required" {
		t.Fatalf("replay bypassed authorization: %v", err)
	}
	grantValid = false
	_, err = w.sensitiveReply(binding, map[string]string{"intent": "same"}, at, authorize, valid, transition)
	if errorCode(err) != "replay_expired" {
		t.Fatalf("invalid grant replayed: %v", err)
	}
	grantValid = true
	_, err = w.sensitiveReply(binding, map[string]string{"intent": "same"}, at.Add(10*time.Minute), authorize, valid, transition)
	if errorCode(err) != "replay_expired" {
		t.Fatalf("expired reply: %v", err)
	}
	for attempt := 0; attempt < 2; attempt++ {
		_, err = w.sensitiveReply(binding, map[string]string{"intent": "same"}, at.Add(time.Hour), authorize, valid, transition)
		if errorCode(err) != "replay_expired" || calls.Load() != 1 {
			t.Fatalf("tombstone allowed redispatch: %v", err)
		}
	}
	if err := w.expireSensitiveReplies(at.Add(48 * time.Hour)); err != nil {
		t.Fatal(err)
	}
	_, err = w.sensitiveReply(binding, map[string]string{"intent": "same"}, at.Add(48*time.Hour), authorize, valid, transition)
	if errorCode(err) != "replay_expired" || calls.Load() != 1 {
		t.Fatalf("swept tombstone allowed redispatch: %v", err)
	}
	var reservations []sensitiveReservation
	if err := st.List("sensitive-reply", &reservations); err != nil {
		t.Fatal(err)
	}
	if len(reservations) != 1 {
		t.Fatalf("missing tombstone: %+v", reservations)
	}
	secret, err := st.Secret("sensitive-reply", reservations[0].ID)
	if err != nil || secret != "" {
		t.Fatalf("expired ciphertext retained: %q %v", secret, err)
	}
	raw, _ := json.Marshal(reservations)
	if bytes.Contains(raw, []byte("private-")) {
		t.Fatal("plaintext reply leaked into metadata")
	}
}
func errorCode(err error) string {
	var e *Error
	if errors.As(err, &e) {
		return e.Code
	}
	return ""
}

func TestSensitiveReplayAtomicRollbackAndConcurrency(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "workspace.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	w := &Workspace{store: st, key: bytes.Repeat([]byte{8}, 32)}
	binding := sensitiveReplyBinding{CredentialID: "credential", Client: "client", Command: "session.attach", SessionID: "session", RequestID: "request", Generation: 2}
	at := time.Now()
	authorize := func() error { return nil }
	valid := func(sensitiveReservation) bool { return true }
	_, err = w.sensitiveReply(binding, "payload", at, authorize, valid, func(tx *store.Tx, s sensitiveReservation) (any, error) {
		if err := tx.Set("grant", "failed", "partial", nil); err != nil {
			return nil, err
		}
		return nil, errors.New("rollback")
	})
	if err == nil {
		t.Fatal("transition failure was ignored")
	}
	var grant string
	found, err := st.Get("grant", "failed", &grant)
	if err != nil || found {
		t.Fatalf("partial transition committed: %v %v", found, err)
	}
	var calls atomic.Int32
	replies := make(chan json.RawMessage, 8)
	errs := make(chan error, 8)
	var group sync.WaitGroup
	for range 8 {
		group.Add(1)
		go func() {
			defer group.Done()
			reply, err := w.sensitiveReply(binding, "payload", at, authorize, valid, func(tx *store.Tx, s sensitiveReservation) (any, error) {
				calls.Add(1)
				return map[string]string{"ticket": "private-ticket"}, nil
			})
			replies <- reply
			errs <- err
		}()
	}
	group.Wait()
	close(replies)
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	var first json.RawMessage
	for reply := range replies {
		if first == nil {
			first = reply
		}
		if !bytes.Equal(reply, first) {
			t.Fatal("concurrent reply changed")
		}
	}
	if calls.Load() != 1 {
		t.Fatalf("concurrent transition count %d", calls.Load())
	}
	var reservations []sensitiveReservation
	if err := st.List("sensitive-reply", &reservations); err != nil {
		t.Fatal(err)
	}
	secret, err := st.Secret("sensitive-reply", reservations[0].ID)
	if err != nil || secret == "" || bytes.Contains([]byte(secret), []byte("private-ticket")) {
		t.Fatal("reply was not sealed")
	}
	// Moving ciphertext to another reservation cannot reveal an unrelated reply.
	other := binding
	other.RequestID = "other"
	_, err = w.sensitiveReply(other, "payload", at, authorize, valid, func(tx *store.Tx, s sensitiveReservation) (any, error) { return "other", nil })
	if err != nil {
		t.Fatal(err)
	}
	reservations = nil
	if err := st.List("sensitive-reply", &reservations); err != nil {
		t.Fatal(err)
	}
	var target sensitiveReservation
	for _, r := range reservations {
		if r.Binding.RequestID == "other" {
			target = r
		}
	}
	if err := st.Set("sensitive-reply", target.ID, target, &secret); err != nil {
		t.Fatal(err)
	}
	_, err = w.sensitiveReply(other, "payload", at, authorize, valid, nil)
	if errorCode(err) != "replay_expired" {
		t.Fatalf("ciphertext transplant exposed reply: %v", err)
	}
}

func TestSensitiveReplyDistinguishesLargeIntegerPayloads(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "workspace.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	w := &Workspace{store: st, key: bytes.Repeat([]byte{8}, 32)}
	binding := sensitiveReplyBinding{CredentialID: "credential", Client: "client", Command: "session.recover", SessionID: "session", RequestID: "large-integer", Generation: 2}
	authorize := func() error { return nil }
	valid := func(sensitiveReservation) bool { return true }
	transition := func(*store.Tx, sensitiveReservation) (any, error) { return "secret", nil }
	if _, err := w.sensitiveReply(binding, map[string]int64{"value": 9007199254740992}, time.Now(), authorize, valid, transition); err != nil {
		t.Fatal(err)
	}
	_, err = w.sensitiveReply(binding, map[string]int64{"value": 9007199254740993}, time.Now(), authorize, valid, transition)
	if errorCode(err) != "request_conflict" {
		t.Fatalf("different integer payload replayed: %v", err)
	}
}
func TestSensitiveReplyDoesNotReturnUncommittedSecret(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "workspace.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	w := &Workspace{store: st, key: []byte("invalid key")}
	binding := sensitiveReplyBinding{CredentialID: "credential", Client: "client", Command: "session.recover", SessionID: "session", RequestID: "invalid-key", Generation: 2}
	reply, err := w.sensitiveReply(binding, "payload", time.Now(), func() error { return nil }, func(sensitiveReservation) bool { return true }, func(tx *store.Tx, s sensitiveReservation) (any, error) {
		if err := tx.Set("grant", "uncommitted", "partial", nil); err != nil {
			return nil, err
		}
		return "secret", nil
	})
	if err == nil || reply != nil {
		t.Fatalf("uncommitted reply returned: %s %v", reply, err)
	}
	var grant string
	found, err := st.Get("grant", "uncommitted", &grant)
	if err != nil || found {
		t.Fatalf("unsealed transition committed: %v %v", found, err)
	}
}

package workspace

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"time"

	"aperture/internal/domain"
	"aperture/internal/store"
)

type externalReservation struct {
	ID           string    `json:"id"`
	SessionID    string    `json:"sessionId"`
	CredentialID string    `json:"credentialId"`
	Generation   int       `json:"generation"`
	ExpiresAt    time.Time `json:"expiresAt"`
	Ready        bool      `json:"ready"`
}

type externalRecord struct {
	ReservationID   string `json:"reservationId"`
	AttentionReason string `json:"attentionReason,omitempty"`
	OperationID     string `json:"operationId,omitempty"`
}

type externalLifetime struct {
	cancel         context.CancelFunc
	timer          *time.Timer
	closed         chan struct{}
	inspectionDone chan struct{}
	ending         bool
}

// ExternalCDPAccess is private transport configuration, never public state.
type ExternalCDPAccess struct {
	SessionID          string
	Generation         int
	CredentialID       string
	Endpoint           string
	BrowserContextID   string
	AuthenticatedProxy bool
	ManagedLoading     bool
	Version            string
	Context            context.Context
	Closed             chan struct{}
}

func externalCredential(p domain.Principal) string {
	if p.Kind == "human" {
		return "human:" + p.ID
	}
	return p.CredentialID
}

func (w *Workspace) attachExternal(ctx context.Context, c domain.Command, p domain.Principal) (domain.CommandData, error) {
	w.controlMu.Lock()
	s, err := w.running(c.SessionID)
	if err == nil && s.Control != "external" && w.externalClosingLocked(s.ID) {
		// Attention is published before the ended attachment's bounded inspection
		// finishes. Wait for it, as takeover's reply does, instead of refusing a
		// client that already saw attention.
		inspected := w.external[s.ID].inspectionDone
		w.controlMu.Unlock()
		select {
		case <-inspected:
		case <-ctx.Done():
			return domain.CommandData{}, ctx.Err()
		case <-time.After(5 * time.Second):
		}
		w.controlMu.Lock()
		s, err = w.running(c.SessionID)
	}
	if err != nil {
		w.controlMu.Unlock()
		return domain.CommandData{}, err
	}
	if s.Control != "external" && w.externalClosingLocked(s.ID) {
		w.controlMu.Unlock()
		return domain.CommandData{}, fail("control_busy", "External control is still disconnecting.", 409)
	}
	credential := externalCredential(p)
	generation := s.Generation + 1
	var prior sensitiveReservation
	_, err = w.store.Get("sensitive-reply", hash(canonicalJSON([]string{credential, p.ID, c.RequestID})), &prior)
	if err != nil {
		w.controlMu.Unlock()
		return domain.CommandData{}, err
	}
	if prior.ID != "" {
		generation = prior.Binding.Generation
	}
	binding := sensitiveReplyBinding{CredentialID: credential, Client: p.ID, Command: c.Type, SessionID: s.ID, RequestID: c.RequestID, Generation: generation}
	var reservation externalReservation
	changed := false
	reply, err := w.sensitiveReply(binding, c, time.Now(), ctx.Err, func(r sensitiveReservation) bool {
		var record externalRecord
		found, e := w.store.Get("external-control", s.ID, &record)
		if e != nil || !found {
			return false
		}
		found, e = w.store.Get("external-reservation", record.ReservationID, &reservation)
		return e == nil && found && time.Now().Before(reservation.ExpiresAt) && s.Control == "external" && s.Generation == r.Binding.Generation && reservation.CredentialID == credential
	}, func(tx *store.Tx, r sensitiveReservation) (any, error) {
		if s.Control == "human" {
			return nil, fail("control_busy", "Release human control before attaching an external client.", 409)
		}
		if s.Control == "external" {
			return nil, fail("externally_controlled", "Detach external control before attaching again.", 409)
		}
		if credential == "" {
			return nil, fail("authority_required", "An authenticated credential is required.", 403)
		}
		if _, e := w.runtime.CDPEndpoint(ctx, s.ID); e != nil {
			return nil, asError(e)
		}
		random := make([]byte, 32)
		if _, e := rand.Read(random); e != nil {
			return nil, e
		}
		ticket := base64.RawURLEncoding.EncodeToString(random)
		expires := time.Now().Add(60 * time.Second)
		reservation = externalReservation{ID: hash([]byte(ticket)), SessionID: s.ID, CredentialID: credential, Generation: generation, ExpiresAt: expires}
		external := &domain.ExternalControl{Owner: p.ID, Since: now(), AttentionReason: publicDiagnostic(s.AttentionReason)}
		record := externalRecord{ReservationID: reservation.ID}
		if s.AttentionReason != nil {
			record.AttentionReason = *s.AttentionReason
		}
		s.Control, s.Owner, s.CredentialID, s.Generation = "external", new(p.ID), credential, generation
		s.AttentionReason, s.AgentResumeAvailable, s.InputMode = nil, false, "rules"
		s.External = external
		if e := tx.Remove("agent-handoff", s.ID); e != nil {
			return nil, e
		}
		if e := tx.SaveSession(s.ID, s.ProfileID, s.Status, s, new("")); e != nil {
			return nil, e
		}
		if e := tx.Set("external-reservation", reservation.ID, reservation, nil); e != nil {
			return nil, e
		}
		if e := tx.Set("external-control", s.ID, record, nil); e != nil {
			return nil, e
		}
		changed = true
		return domain.ExternalAttachment{SessionID: s.ID, Generation: generation, Ticket: ticket, WSURL: "/cdp/" + ticket + "/devtools/browser", HTTPURL: "/cdp/" + ticket, ExpiresAt: expires.UTC().Format(time.RFC3339Nano)}, nil
	})
	if err == nil && changed {
		w.notifyControl(s)
		if w.external == nil {
			w.external = map[string]*externalLifetime{}
		}
		lifetime := &externalLifetime{}
		lifetime.timer = time.AfterFunc(time.Until(reservation.ExpiresAt), func() { _ = w.EndExternal(context.Background(), s.ID, generation, "external_control_expired") })
		w.external[s.ID] = lifetime
	}
	w.controlMu.Unlock()
	if err != nil {
		return domain.CommandData{}, err
	}
	var attachment domain.ExternalAttachment
	if err = json.Unmarshal(reply, &attachment); err != nil {
		return domain.CommandData{}, err
	}
	if err = w.waitExternalClosed(ctx, s.ID); err != nil {
		return domain.CommandData{}, err
	}
	// Fence the Run before cancellation can record an interrupted action.
	if err = w.pauseRunForSession(s.ID, "external_control"); err != nil {
		_ = w.EndExternal(context.Background(), s.ID, generation, "external_control_ended")
		return domain.CommandData{}, err
	}
	w.mu.Lock()
	cancel := w.inputs[s.ID]
	w.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	queue := w.lock(s.ID)
	drained := make(chan struct{})
	go func() { queue.Lock(); queue.Unlock(); close(drained) }()
	select {
	case <-drained:
	case <-ctx.Done():
		_ = w.EndExternal(context.Background(), s.ID, generation, "external_control_ended")
		return domain.CommandData{}, ctx.Err()
	case <-time.After(5 * time.Second):
		_ = w.EndExternal(context.Background(), s.ID, generation, "external_control_ended")
		return domain.CommandData{}, fail("revocation_pending", "Old input is still draining. Inspect control before attaching again.", 503)
	}
	w.controlMu.Lock()
	current, e := w.running(s.ID)
	var ready externalReservation
	found, loadErr := w.store.Get("external-reservation", hash([]byte(attachment.Ticket)), &ready)
	if e != nil || loadErr != nil || !found || current.Control != "external" || current.Generation != generation || !time.Now().Before(ready.ExpiresAt) {
		w.controlMu.Unlock()
		return domain.CommandData{}, fail("replay_expired", "The attachment ended while input was draining. Inspect control before attaching again.", 409)
	}
	ready.Ready = true
	err = w.store.Set("external-reservation", ready.ID, ready, nil)
	w.controlMu.Unlock()
	if err != nil {
		return domain.CommandData{}, err
	}

	return domain.CommandData{Session: &s, Attachment: &attachment}, nil
}

func (w *Workspace) detachExternal(ctx context.Context, c domain.Command, p domain.Principal) (*domain.Session, error) {
	s, err := w.session(c.SessionID)
	if err != nil {
		return nil, err
	}
	if s.Control == "external" && p.Kind != "human" && (s.CredentialID != p.CredentialID || s.Owner == nil || *s.Owner != p.ID) {
		return nil, fail("control_busy", "Only the attachment owner or a person can detach this session.", 403)
	}
	if err = w.EndExternal(ctx, s.ID, s.Generation, "external_control_ended"); err != nil {
		return nil, err
	}
	return w.sessionPointer(s.ID)
}

// ExternalTicket validates discovery or atomically admits the single connection.
// Credential authorization is rechecked under the same control transition lock.
func (w *Workspace) ExternalTicket(ctx context.Context, ticket string, consume bool, at time.Time, authorize func(string) bool) (ExternalCDPAccess, error) {
	ctx, done, err := w.beginCall(ctx)
	if err != nil {
		return ExternalCDPAccess{}, err
	}
	defer done()
	var inspect string
	defer func() {
		if inspect != "" {
			w.inspectAfterExternal(ctx, inspect)
		}
	}()
	key := hash([]byte(ticket))
	var r externalReservation
	found, err := w.store.Get("external-reservation", key, &r)
	if err != nil {
		return ExternalCDPAccess{}, err
	}
	if !found {
		return ExternalCDPAccess{}, fail("invalid_ticket", "Request a live attachment ticket.", 403)
	}
	w.controlMu.Lock()
	defer w.controlMu.Unlock()
	found, err = w.store.Get("external-reservation", key, &r)
	if err != nil {
		return ExternalCDPAccess{}, err
	}
	if !found {
		return ExternalCDPAccess{}, fail("invalid_ticket", "Request a live attachment ticket.", 403)
	}
	s, e := w.running(r.SessionID)
	if e == nil && s.Control == "external" && s.Generation == r.Generation && !at.Before(r.ExpiresAt) {
		if _, err := w.revokeLocked(s, "attention", nil, "external_control_expired"); err != nil {
			return ExternalCDPAccess{}, err
		}
		inspect = s.ID
		return ExternalCDPAccess{}, fail("invalid_ticket", "The attachment ticket expired. Inspect control before attaching again.", 403)
	}
	if e != nil || s.Control != "external" || s.External == nil || s.Generation != r.Generation || s.CredentialID != r.CredentialID || !r.Ready || !at.Before(r.ExpiresAt) || authorize == nil || !authorize(r.CredentialID) {
		return ExternalCDPAccess{}, fail("invalid_ticket", "The attachment ticket is expired or unavailable. Request a new attachment after inspecting control.", 403)
	}
	endpoint, e := w.runtime.CDPEndpoint(ctx, s.ID)
	if e != nil {
		return ExternalCDPAccess{}, asError(e)
	}
	access := ExternalCDPAccess{SessionID: s.ID, Generation: s.Generation, CredentialID: r.CredentialID, Endpoint: endpoint, Version: s.EngineVersion, Context: w.callContext}
	access.BrowserContextID, access.AuthenticatedProxy, e = w.runtime.ExternalCDPPolicy(s.ID)
	prof, err := w.profile(s.ProfileID)
	if err != nil {
		return ExternalCDPAccess{}, err
	}
	access.ManagedLoading = !prof.PageLoading.Normal()
	if errors.Is(e, domain.ErrNotImplemented) {
		_, proxy, err := w.resolveRuntimeProxy(prof)
		if err != nil {
			return ExternalCDPAccess{}, err
		}
		access.AuthenticatedProxy = proxy != nil && (proxy.Username != "" || proxy.Password != "")
		e = nil
	} else if e != nil {
		return ExternalCDPAccess{}, asError(e)
	}
	if consume {
		var record externalRecord
		if _, e = w.store.Get("external-control", s.ID, &record); e != nil {
			return ExternalCDPAccess{}, e
		}
		op := w.operation("", s, domain.Principal{ID: s.External.Owner}, "external_control", "External control", "running")
		op.ExternalControl = &domain.ExternalControlPeriod{Owner: s.External.Owner, Since: s.External.Since}
		record.OperationID = op.ID
		s.External.Connected = true
		if e = w.store.Transaction(func(tx *store.Tx) error {
			if e := tx.Set("operation", op.ID, op, nil); e != nil {
				return e
			}
			if e := tx.Set("external-control", s.ID, record, nil); e != nil {
				return e
			}
			if e := tx.Remove("external-reservation", key); e != nil {
				return e
			}
			return tx.SaveSession(s.ID, s.ProfileID, s.Status, s, nil)
		}); e != nil {
			return ExternalCDPAccess{}, e
		}
		w.notifyControl(s)
		lifetime := w.external[s.ID]
		if lifetime == nil {
			lifetime = &externalLifetime{}
			if w.external == nil {
				w.external = map[string]*externalLifetime{}
			}
			w.external[s.ID] = lifetime
		}
		if lifetime.timer != nil {
			lifetime.timer.Stop()
		}
		access.Context, lifetime.cancel = context.WithCancel(w.callContext)
		access.Closed = make(chan struct{})
		lifetime.closed = access.Closed
		lifetime.inspectionDone = make(chan struct{})
	}
	return access, nil
}

func finishExternalOperation(tx *store.Tx, record externalRecord, reason string) error {
	if record.OperationID == "" {
		return nil
	}
	var op domain.Operation
	found, err := tx.Operation(record.OperationID, &op)
	if err != nil {
		return err
	}
	if !found {
		return fail("operation_missing", "External control history is unavailable.", 500)
	}
	op.Status, op.CompletedAt = "uncertain", new(now())
	op.Detail = new("External control ended. Inspect its effects before reconciling.")
	op.ExternalControl.Until, op.ExternalControl.EndReason = *op.CompletedAt, reason
	return tx.Set("operation", op.ID, op, nil)
}

func (w *Workspace) cancelExternalLocked(id string) {
	if lifetime := w.external[id]; lifetime != nil {
		if lifetime.timer != nil {
			lifetime.timer.Stop()
		}
		if lifetime.cancel != nil {
			lifetime.cancel()
		}
		if lifetime.closed == nil {
			delete(w.external, id)
		} else if !lifetime.ending {
			lifetime.ending = true
			go w.finishExternalInspection(id, lifetime)
		}
	}
}

func (w *Workspace) EndExternal(ctx context.Context, id string, generation int, reason string) error {
	ctx, done, err := w.beginCall(ctx)
	if err != nil {
		return err
	}
	defer done()
	w.controlMu.Lock()
	s, err := w.session(id)
	if err != nil {
		w.controlMu.Unlock()
		return err
	}
	if s.Control != "external" || s.Generation != generation {
		w.controlMu.Unlock()
		return nil
	}
	if reason == "external_control_expired" && s.External != nil && s.External.Connected {
		w.controlMu.Unlock()
		return nil
	}
	_, err = w.revokeLocked(s, "attention", nil, reason)
	w.controlMu.Unlock()
	if err != nil {
		return err
	}
	if err := w.waitExternalClosed(ctx, id); err != nil {
		return err
	}
	return nil
}

func (w *Workspace) inspectAfterExternal(ctx context.Context, id string) {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	w.runtime.InvalidateExternalReferences(id)
	// Inspection is evidence only; it never verifies an unknown third-party effect.
	_, _ = w.runtime.Observe(ctx, id, "", domain.ObserveOptions{})
}

func (w *Workspace) rejectExternalCommand(c domain.Command) error {
	id := c.SessionID
	switch c.Type {
	case "proposal.create", "proposal.approve", "proposal.verify":
		if id == "" && c.ProposalID != "" {
			p, e := w.proposal(c.ProposalID)
			if e != nil {
				return nil
			}
			id = p.SessionID
		}
	case "session.act", "session.batch", "session.bind", "session.extract", "session.overrides", "session.capture.stats", "session.capture.export", "session.files", "session.rows", "session.evaluate", "session.observe", "session.screenshot", "task.preview", "session.record", "session.pacing", "session.acquire", "session.release", "session.attention", "session.dialog", "session.pick":
	default:
		return nil
	}
	if id == "" {
		return nil
	}
	w.controlMu.Lock()
	defer w.controlMu.Unlock()
	s, e := w.session(id)
	if e != nil {
		return nil
	}
	return w.rejectExternalSessionLocked(s)
}

func (w *Workspace) rejectExternalSessionLocked(s domain.Session) error {
	if s.Control != "external" && w.externalClosingLocked(s.ID) {
		return fail("control_busy", "External control is still disconnecting.", 409)
	}
	if s.Control == "external" {
		return fail("externally_controlled", "Detach external control before using mediated browser commands.", 409)
	}
	return nil
}

func (w *Workspace) EndExternalAttachments(ctx context.Context) error {
	ctx, done, err := w.beginCall(ctx)
	if err != nil {
		return err
	}
	defer done()
	sessions, err := w.sessions()
	if err != nil {
		return err
	}
	for _, s := range sessions {
		if s.Control == "external" {
			if err := w.EndExternal(ctx, s.ID, s.Generation, "external_control_ended"); err != nil {
				return err
			}
		}
	}
	return nil
}

func (w *Workspace) externalClosingLocked(id string) bool {
	lifetime := w.external[id]
	if lifetime == nil || lifetime.closed == nil {
		return false
	}
	if !lifetime.ending {
		return true
	}
	select {
	case <-lifetime.inspectionDone:
		delete(w.external, id)
		return false
	default:
		return true
	}
}

func (w *Workspace) finishExternalInspection(id string, lifetime *externalLifetime) {
	defer close(lifetime.inspectionDone)
	ctx, done, err := w.beginCall(context.Background())
	if err != nil {
		return
	}
	defer done()
	select {
	case <-lifetime.closed:
	case <-ctx.Done():
		return
	}
	w.inspectAfterExternal(ctx, id)
}

func (w *Workspace) waitExternalClosed(ctx context.Context, id string) error {
	w.controlMu.Lock()
	lifetime := w.external[id]
	session, err := w.session(id)
	if err != nil || session.Control == "external" {
		w.controlMu.Unlock()
		return err
	}
	var inspected <-chan struct{}
	if lifetime != nil {
		inspected = lifetime.inspectionDone
	}
	w.controlMu.Unlock()
	if inspected == nil {
		w.inspectAfterExternal(context.WithoutCancel(ctx), id)
		return nil
	}
	select {
	case <-inspected:
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(5 * time.Second):
		return fail("revocation_pending", "External control is still disconnecting. Retry after the connection closes.", 503)
	}
	w.controlMu.Lock()
	if w.external[id] == lifetime {
		delete(w.external, id)
	}
	w.controlMu.Unlock()
	return nil
}

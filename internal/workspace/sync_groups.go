package workspace

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"math"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"aperture/internal/domain"
	"aperture/internal/store"
)

const (
	defaultSyncMinDelayMS = 800
	defaultSyncMaxDelayMS = 6000
	maxSyncDelayLimitMS   = 30000
)

func (w *Workspace) listSyncGroups() ([]domain.SyncGroup, error) {
	var groups []domain.SyncGroup
	if err := w.store.List("sync_group", &groups); err != nil {
		return nil, err
	}
	sort.Slice(groups, func(i, j int) bool { return groups[i].CreatedAt < groups[j].CreatedAt })
	return groups, nil
}

func (w *Workspace) createSyncGroup(c domain.Command, p domain.Principal) (*domain.SyncGroup, error) {
	if retry, e := w.taskRetry(c, p); e != nil {
		return nil, e
	} else if retry != nil {
		data, err := w.taskRequestResult(*retry)
		return data.SyncGroup, err
	}
	var in struct {
		Name               string   `json:"name"`
		LeaderSessionID    string   `json:"leaderSessionId"`
		FollowerSessionIDs []string `json:"followerSessionIds"`
		MinDelayMS         *int     `json:"minDelayMs,omitempty"`
		MaxDelayMS         *int     `json:"maxDelayMs,omitempty"`
		AllowCrossOrigin   bool     `json:"allowCrossOrigin,omitempty"`
	}
	if err := strict(c.Input, &in); err != nil {
		return nil, fail("validation_error", "Provide name, leaderSessionId, and followerSessionIds.", 400)
	}
	name := strings.TrimSpace(in.Name)
	if name == "" || len(name) > 120 {
		return nil, fail("validation_error", "Sync group name must be 1 to 120 characters.", 400)
	}
	if strings.TrimSpace(in.LeaderSessionID) == "" {
		return nil, fail("validation_error", "leaderSessionId is required.", 400)
	}
	if len(in.FollowerSessionIDs) == 0 || len(in.FollowerSessionIDs) > 20 {
		return nil, fail("validation_error", "Provide 1 to 20 followerSessionIds.", 400)
	}
	seen := map[string]bool{in.LeaderSessionID: true}
	followers := make([]string, 0, len(in.FollowerSessionIDs))
	for _, fid := range in.FollowerSessionIDs {
		fid = strings.TrimSpace(fid)
		if fid == "" || seen[fid] {
			return nil, fail("validation_error", "Follower session IDs must be unique and distinct from the leader.", 400)
		}
		seen[fid] = true
		followers = append(followers, fid)
	}
	minMS := defaultSyncMinDelayMS
	maxMS := defaultSyncMaxDelayMS
	if in.MinDelayMS != nil {
		minMS = *in.MinDelayMS
	}
	if in.MaxDelayMS != nil {
		maxMS = *in.MaxDelayMS
	}
	if minMS < 10 || maxMS > maxSyncDelayLimitMS || minMS > maxMS {
		return nil, fail("validation_error", "Delay bounds must satisfy 10 <= minDelayMs <= maxDelayMs <= 30000.", 400)
	}
	if _, err := w.session(in.LeaderSessionID); err != nil {
		return nil, err
	}
	for _, fid := range followers {
		if _, err := w.session(fid); err != nil {
			return nil, err
		}
	}
	ts := now()
	group := domain.SyncGroup{
		ID:                 newID(),
		Name:               name,
		LeaderSessionID:    in.LeaderSessionID,
		FollowerSessionIDs: followers,
		MinDelayMS:         minMS,
		MaxDelayMS:         maxMS,
		AllowCrossOrigin:   in.AllowCrossOrigin,
		Status:             "active",
		CreatedAt:          ts,
		UpdatedAt:          ts,
	}
	if err := w.store.Transaction(func(tx *store.Tx) error {
		if err := tx.Set("sync_group", group.ID, group, nil); err != nil {
			return err
		}
		if c.RequestID != "" {
			return w.saveTaskRequestLocked(tx, c, p, taskRequest{SyncGroupID: group.ID})
		}
		return nil
	}); err != nil {
		return nil, err
	}
	return &group, nil
}

func (w *Workspace) setSyncGroupStatus(id, status, reason string) (*domain.SyncGroup, error) {
	if strings.TrimSpace(id) == "" {
		return nil, fail("validation_error", "Sync group id is required.", 400)
	}
	var updated domain.SyncGroup
	err := w.store.Transaction(func(tx *store.Tx) error {
		ok, err := tx.Get("sync_group", id, &updated)
		if err != nil {
			return err
		}
		if !ok {
			return fail("not_found", "Sync group not found.", 404)
		}
		updated.Status = status
		updated.LastPauseReason = reason
		updated.UpdatedAt = now()
		return tx.Set("sync_group", updated.ID, updated, nil)
	})
	if err != nil {
		return nil, err
	}
	return &updated, nil
}

func (w *Workspace) deleteSyncGroup(id string) error {
	if strings.TrimSpace(id) == "" {
		return fail("validation_error", "Sync group id is required.", 400)
	}
	_, err := get[domain.SyncGroup](w.store, "sync_group", id, "Sync group not found.")
	if err != nil {
		return err
	}
	return w.store.Remove("sync_group", id)
}

func (w *Workspace) syncWait(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	if w.syncSleep != nil {
		return w.syncSleep(ctx, d)
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// sampleLogNormalDelay returns a positive delay in milliseconds strictly
// clamped to [minMS, maxMS], weighted toward the lower-middle of the window
// via a log-normal distribution. A non-empty seed makes sampling deterministic.
func sampleLogNormalDelay(minMS, maxMS int, seed string) int {
	if minMS >= maxMS {
		return minMS
	}
	u1, u2 := uniformPair(seed)
	if u1 < 1e-6 {
		u1 = 1e-6
	}
	z := math.Sqrt(-2.0*math.Log(u1)) * math.Cos(2.0*math.Pi*u2)
	lo := math.Log(float64(minMS))
	hi := math.Log(float64(maxMS))
	mu := lo + 0.45*(hi-lo)
	sigma := math.Max(0.15, (hi-lo)/4.0)
	val := math.Exp(mu + sigma*z)
	if val < float64(minMS) {
		return minMS
	}
	if val > float64(maxMS) {
		return maxMS
	}
	return int(math.Round(val))
}

func uniformPair(seed string) (float64, float64) {
	var b [16]byte
	if seed != "" {
		sum := sha256.Sum256([]byte(seed))
		copy(b[:], sum[:16])
	} else {
		_, _ = rand.Read(b[:])
	}
	u1 := float64(binary.BigEndian.Uint64(b[:8])) / float64(math.MaxUint64)
	u2 := float64(binary.BigEndian.Uint64(b[8:])) / float64(math.MaxUint64)
	return u1, u2
}

func isWriteLikeAction(a domain.BrowserAction) bool {
	switch a.Type {
	case "click", "fill", "type", "press", "select", "submit", "upload":
		return true
	default:
		return false
	}
}

func activePageOrigin(s domain.Session) string {
	for _, pg := range s.Pages {
		if s.ActivePageID != nil && pg.ID == *s.ActivePageID {
			if o, err := domain.CanonicalOrigin(pg.URL); err == nil {
				return o
			}
			if u, err := url.Parse(pg.URL); err == nil && u.Scheme != "" && u.Host != "" {
				return strings.ToLower(u.Scheme + "://" + u.Host)
			}
		}
	}
	if len(s.Pages) > 0 {
		if o, err := domain.CanonicalOrigin(s.Pages[0].URL); err == nil {
			return o
		}
	}
	return ""
}

func (w *Workspace) syncDispatch(ctx context.Context, c domain.Command, p domain.Principal) (*domain.SyncDispatchResult, error) {
	var in struct {
		Actions        []domain.BrowserAction `json:"actions"`
		LeaderLease    *domain.Lease          `json:"leaderLease,omitempty"`
		FollowerLeases map[string]domain.Lease `json:"followerLeases,omitempty"`
		Seed           string                 `json:"seed,omitempty"`
	}
	if err := strict(c.Input, &in); err != nil {
		return nil, fail("validation_error", "Provide actions (and optional leaderLease, followerLeases, seed).", 400)
	}
	if len(in.Actions) == 0 || len(in.Actions) > 20 {
		return nil, fail("validation_error", "Provide 1 to 20 actions for sync.dispatch.", 400)
	}
	for i := range in.Actions {
		if err := validateAction(&in.Actions[i]); err != nil {
			return nil, err
		}
	}
	group, err := get[domain.SyncGroup](w.store, "sync_group", c.ID, "Sync group not found.")
	if err != nil {
		return nil, err
	}
	if group.Status != "active" {
		return nil, fail("sync_group_paused", "Resume this sync group before dispatching actions.", 409)
	}
	seq := group.Sequence + 1
	group.Sequence = seq
	group.UpdatedAt = now()
	if err := w.store.Set("sync_group", group.ID, group, nil); err != nil {
		return nil, err
	}

	leaderSess, err := w.session(group.LeaderSessionID)
	if err != nil {
		return nil, err
	}
	leaderOrigin := activePageOrigin(leaderSess)
	result := &domain.SyncDispatchResult{
		GroupID:  group.ID,
		Sequence: seq,
		Status:   "succeeded",
		Outcomes: make([]domain.SyncSessionOutcome, 0, 1+len(group.FollowerSessionIDs)),
	}

	leaderCmd := domain.Command{
		Type:      "session.batch",
		SessionID: group.LeaderSessionID,
		Lease:     in.LeaderLease,
		RequestID: c.RequestID + ":leader",
	}
	if c.RequestID == "" {
		leaderCmd.RequestID = ""
	}
	leaderData, leaderErr := w.executeInputOp(ctx, leaderCmd, p, inputOpSpec{
		kind:    "session.batch",
		summary: "Sync leader batch",
		payload: domain.BatchInput{Actions: in.Actions},
		actions: in.Actions,
		batch:   true,
	})
	leaderOutcome := domain.SyncSessionOutcome{
		SessionID:   group.LeaderSessionID,
		Role:        "leader",
		OperationID: leaderData.OperationID,
		Total:       len(in.Actions),
	}
	if leaderData.Batch != nil {
		leaderOutcome.Completed = leaderData.Batch.Completed
	}
	if leaderErr != nil {
		ce := asError(leaderErr)
		leaderOutcome.Status = "failed"
		leaderOutcome.Code = ce.Code
		leaderOutcome.Message = ce.Message
		result.Outcomes = append(result.Outcomes, leaderOutcome)
		result.Status = "paused"
		result.PauseReason = "leader_failed"
		_, _ = w.setSyncGroupStatus(group.ID, "paused", "leader_failed")
		return result, nil
	}
	leaderOutcome.Status = "succeeded"
	result.Outcomes = append(result.Outcomes, leaderOutcome)

	hasWriteAction := false
	for _, a := range in.Actions {
		if isWriteLikeAction(a) {
			hasWriteAction = true
			break
		}
	}

	paused := false
	for idx, fid := range group.FollowerSessionIDs {
		if paused {
			result.Outcomes = append(result.Outcomes, domain.SyncSessionOutcome{
				SessionID: fid,
				Role:      "follower",
				Status:    "skipped",
				Code:      result.PauseReason,
				Total:     len(in.Actions),
			})
			continue
		}
		cur, curErr := get[domain.SyncGroup](w.store, "sync_group", group.ID, "Sync group not found.")
		if curErr != nil || cur.Status != "active" {
			paused = true
			result.Status = "paused"
			result.PauseReason = "group_paused"
			result.Outcomes = append(result.Outcomes, domain.SyncSessionOutcome{
				SessionID: fid,
				Role:      "follower",
				Status:    "paused",
				Code:      "group_paused",
				Total:     len(in.Actions),
			})
			continue
		}
		fsess, fErr := w.session(fid)
		if fErr != nil {
			paused = true
			result.Status = "paused"
			result.PauseReason = "follower_unavailable"
			_, _ = w.setSyncGroupStatus(group.ID, "paused", "follower_unavailable")
			result.Outcomes = append(result.Outcomes, domain.SyncSessionOutcome{
				SessionID: fid,
				Role:      "follower",
				Status:    "paused",
				Code:      "follower_unavailable",
				Message:   asError(fErr).Message,
				Total:     len(in.Actions),
			})
			continue
		}
		if p.Kind == "agent" && hasWriteAction {
			fprof, pErr := w.profile(fsess.ProfileID)
			if pErr == nil && !fprof.AllowUnattendedWrites {
				paused = true
				result.Status = "paused"
				result.PauseReason = "proposal_required"
				_, _ = w.setSyncGroupStatus(group.ID, "paused", "proposal_required")
				result.Outcomes = append(result.Outcomes, domain.SyncSessionOutcome{
					SessionID: fid,
					Role:      "follower",
					Status:    "paused",
					Code:      "proposal_required",
					Message:   "Follower profile requires Proposal approval for write actions.",
					Total:     len(in.Actions),
				})
				continue
			}
		}
		if !group.AllowCrossOrigin && leaderOrigin != "" {
			followerOrigin := activePageOrigin(fsess)
			if followerOrigin != "" && followerOrigin != leaderOrigin {
				paused = true
				result.Status = "paused"
				result.PauseReason = "origin_divergence"
				_, _ = w.setSyncGroupStatus(group.ID, "paused", "origin_divergence")
				result.Outcomes = append(result.Outcomes, domain.SyncSessionOutcome{
					SessionID: fid,
					Role:      "follower",
					Status:    "paused",
					Code:      "origin_divergence",
					Message:   "Follower origin diverged from leader origin.",
					Total:     len(in.Actions),
				})
				continue
			}
		}

		delaySeed := ""
		if in.Seed != "" {
			delaySeed = strings.Join([]string{in.Seed, group.ID, fid, strconv.Itoa(seq), strconv.Itoa(idx)}, ":")
		}
		delayMS := sampleLogNormalDelay(group.MinDelayMS, group.MaxDelayMS, delaySeed)
		if err := w.syncWait(ctx, time.Duration(delayMS)*time.Millisecond); err != nil {
			paused = true
			result.Status = "paused"
			result.PauseReason = "cancelled"
			result.Outcomes = append(result.Outcomes, domain.SyncSessionOutcome{
				SessionID: fid,
				Role:      "follower",
				DelayMS:   delayMS,
				Status:    "skipped",
				Code:      "action_cancelled",
				Total:     len(in.Actions),
			})
			continue
		}

		var leasePtr *domain.Lease
		if lease, ok := in.FollowerLeases[fid]; ok {
			copyLease := lease
			leasePtr = &copyLease
		}
		fCmd := domain.Command{
			Type:      "session.batch",
			SessionID: fid,
			Lease:     leasePtr,
		}
		if c.RequestID != "" {
			fCmd.RequestID = c.RequestID + ":follower:" + fid
		}
		fData, fExecErr := w.executeInputOp(ctx, fCmd, p, inputOpSpec{
			kind:    "session.batch",
			summary: "Sync follower batch",
			payload: domain.BatchInput{Actions: in.Actions},
			actions: in.Actions,
			batch:   true,
		})
		fOutcome := domain.SyncSessionOutcome{
			SessionID:   fid,
			Role:        "follower",
			DelayMS:     delayMS,
			OperationID: fData.OperationID,
			Total:       len(in.Actions),
		}
		if fData.Batch != nil {
			fOutcome.Completed = fData.Batch.Completed
		}
		if fExecErr != nil {
			ce := asError(fExecErr)
			fOutcome.Status = "failed"
			fOutcome.Code = ce.Code
			fOutcome.Message = ce.Message
			result.Status = "partial"
		} else {
			fOutcome.Status = "succeeded"
		}
		result.Outcomes = append(result.Outcomes, fOutcome)
	}
	return result, nil
}

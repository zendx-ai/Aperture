package workspace

import (
	"context"
	"encoding/json"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"aperture/internal/domain"
	"aperture/internal/store"
)

func isTaskCommand(kind string) bool {
	switch kind {
	case "task.defaults", "task.get", "task.list", "task.save", "task.archive", "task.preview",
		"run.start", "run.repeat", "run.get", "run.list", "run.records", "run.events", "run.compare", "run.accept", "run.export", "run.pause", "run.cancel", "run.resume",
		"session.bind", "profile.enginePolicy":
		return true
	}
	return false
}
func (w *Workspace) task(id string) (domain.Task, error) {
	return get[domain.Task](w.store, "task", id, "Task not found.")
}

var fieldName = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_-]{0,63}$`)

func origin(raw string) (string, error) {
	value, e := domain.CanonicalOrigin(raw)
	if e != nil {
		return "", fail("invalid_source", "Use an HTTP(S) address with a valid hostname and no embedded credentials.", 400)
	}
	return value, nil
}

func validSelector(s string) bool { return domain.UTF16Len(s) <= 4000 }

func validCondition(c *domain.PageCondition) bool {
	return c == nil || (domain.Locator{Ref: c.Ref, Selector: c.Selector, Frames: c.Frames, Shadow: c.Shadow}).Validate() == nil && (c.State == "visible" || c.State == "absent") && len(c.TextIncludes) <= 4000 && c.TimeoutMS >= 0 && c.TimeoutMS <= 120000
}
func validFieldSource(f domain.FieldSource) bool {
	if len(f.Frames) > 0 {
		return false
	}
	if f.Locator().Validate(false) != nil {
		return false
	}
	switch f.Read {
	case "text", "value":
		return f.Attribute == ""
	case "attribute":
		return f.Attribute == "href" || f.Attribute == "src" || f.Attribute == "datetime" || strings.HasPrefix(f.Attribute, "data-") && len(f.Attribute) < 100
	}
	return false
}
func validFields(fields []domain.FieldSpec) bool {
	seen := map[string]bool{}
	if len(fields) == 0 || len(fields) > domain.DefaultTaskSettings().MaxFields {
		return false
	}
	for _, f := range fields {
		if !fieldName.MatchString(f.Name) || seen[f.Name] || !validFieldSource(f.Source) || len(f.Label) > 200 || (f.Normalize != "none" && f.Normalize != "trim") {
			return false
		}
		seen[f.Name] = true
		switch f.Type {
		case "string", "url", "decimal", "date", "boolean":
		default:
			return false
		}
	}
	return true
}
func (w *Workspace) validateTaskConfig(c *domain.TaskConfig) error {
	conditions := []*domain.PageCondition{c.Source.Ready, c.Source.AuthAttention, c.Collection.Empty}
	conditions = append(conditions, c.Collection.Next.Ready)
	if c.Collection.Detail != nil {
		conditions = append(conditions, c.Collection.Detail.Ready)
	}
	if c.Source.ApplyFilter != nil {
		conditions = append(conditions, c.Source.ApplyFilter.Ready)
	}
	for _, condition := range conditions {
		if condition != nil && condition.Ref != "" {
			return fail("invalid_request", "Save a selector for Task page conditions; references expire with their page.", 400)
		}
	}
	for _, binding := range c.Source.Bindings {
		if binding.Ref != "" {
			return fail("invalid_request", "Save a selector for Task bindings; references expire with their page.", 400)
		}
	}
	if len(canonicalJSON(c)) > domain.DefaultTaskSettings().MaxConfigBytes {
		return fail("validation_error", "Task configuration exceeds the 128 KiB limit.", 400)
	}
	bad := func(path string) error {
		return fail("validation_error", "Task configuration is invalid at "+path+".", 400)
	}
	if c.Recipe.Kind != "portal-collect" || c.Recipe.Version != 1 {
		return bad("recipe")
	}
	p, e := w.profile(c.ProfileID)
	if e != nil {
		return e
	}
	if p.Disposable {
		return fail("persistent_profile_required", "Tasks require a saved persistent profile.", 400)
	}
	if p.Purging {
		return fail("profile_purging", "Profile is being permanently deleted.", 409)
	}
	if p.TrashedAt != nil {
		return fail("profile_trashed", "Restore this trashed profile before using it in a Task.", 409)
	}
	if c.Source.ExpectedPathPrefix != "" && (!strings.HasPrefix(c.Source.ExpectedPathPrefix, "/") || len(c.Source.ExpectedPathPrefix) > 4000) {
		return bad("source.expectedPathPrefix")
	}
	if domain.UTF16Len(c.Source.URL) > 8000 {
		return bad("source.url")
	}
	base, e := origin(c.Source.URL)
	if e != nil {
		return e
	}
	if len(c.AllowedOrigins) == 0 || len(c.AllowedOrigins) > 20 {
		return bad("allowedOrigins")
	}
	policy, err := domain.NormalizeCapture(c.Capture, c.AllowedOrigins)
	if err != nil {
		return fail("validation_error", err.Error(), 400)
	}
	c.Capture = policy
	allow := map[string]bool{}
	for i, a := range c.AllowedOrigins {
		o, e := origin(a)
		if e != nil {
			return e
		}
		u, _ := url.Parse(a)
		if u.RawQuery != "" || u.Fragment != "" || (u.Path != "" && u.Path != "/") {
			return bad("allowedOrigins[" + fmtInt(i) + "]")
		}
		c.AllowedOrigins[i] = o
		allow[o] = true
	}
	if !allow[base] {
		return fail("destination_blocked", "The start address is outside the allowed origins.", 400)
	}
	if c.Parameters == nil {
		c.Parameters = map[string]string{}
	}
	if len(c.Parameters) > 50 {
		return bad("parameters")
	}
	for k, v := range c.Parameters {
		if !fieldName.MatchString(k) || len(v) > 65536 {
			return bad("parameters." + k)
		}
	}
	for k, v := range c.Source.QueryBindings {
		if k == "" || len(k) > 200 {
			return bad("source.queryBindings." + k)
		}
		if _, ok := c.Parameters[v]; !ok {
			return bad("source.queryBindings." + k)
		}
	}
	if !validCondition(c.Source.Ready) {
		return bad("source.ready")
	}
	if !validCondition(c.Source.AuthAttention) {
		return bad("source.authAttention")
	}
	if !validCondition(c.Collection.Empty) {
		return bad("collection.empty")
	}
	if len(c.Source.Bindings) > domain.DefaultTaskSettings().MaxBindings {
		return bad("source.bindings")
	}
	for i, b := range c.Source.Bindings {
		if e := (domain.Locator{Ref: b.Ref, Selector: b.Selector, Frames: b.Frames, Shadow: b.Shadow}).Validate(); e != nil {
			return bad("source.bindings[" + fmtInt(i) + "]: " + e.Error())
		}
		if e := validateValueRef(b.Value, c.Parameters); e != nil {
			return e
		}
	}
	if a := c.Source.ApplyFilter; a != nil {
		if a.Locator().Validate(true) != nil {
			return bad("source.applyFilter.selector")
		}
		if !validCondition(a.Ready) {
			return bad("source.applyFilter.ready")
		}
	}
	if c.Collection.RowLocator().Validate(true) != nil {
		return bad("collection.rows")
	}
	if !validFields(c.Collection.Fields) {
		return bad("collection.fields")
	}
	if len(c.Collection.Identity) == 0 || len(c.Collection.Identity) > 10 {
		return bad("collection.identity")
	}
	names := map[string]bool{}
	for _, f := range c.Collection.Fields {
		names[f.Name] = true
	}
	for _, key := range c.Collection.Identity {
		if !names[key] {
			return bad("collection.identity")
		}
	}
	next := c.Collection.Next
	switch next.Kind {
	case "none":
		if next.Selector != "" || len(next.Frames) > 0 || next.Shadow != "" || next.Ready != nil {
			return bad("collection.next")
		}
	case "next-link", "next-button", "load-more":
		if next.Locator().Validate(true) != nil || !validCondition(next.Ready) {
			return bad("collection.next")
		}
	default:
		return bad("collection.next.kind")
	}
	if d := c.Collection.Detail; d != nil {
		if !validFieldSource(d.Link) {
			return bad("collection.detail.link")
		}
		if !validFields(d.Fields) {
			return bad("collection.detail.fields")
		}
		if !validCondition(d.Ready) {
			return bad("collection.detail.ready")
		}
	}
	if d := c.Collection.Detail; d != nil {
		for _, f := range d.Fields {
			if names[f.Name] {
				return fail("validation_error", "Detail field names must differ from list field names.", 400)
			}
		}
	}
	if c.InputMode == "" {
		c.InputMode = "rules"
	}
	if !domain.ValidInputMode(c.InputMode) {
		return bad("inputMode")
	}
	if c.Limits == (domain.RunLimits{}) {
		c.Limits = domain.DefaultRunLimits()
	}
	l, m := c.Limits, domain.MaximumRunLimits()
	for _, bound := range []struct {
		path                    string
		value, minimum, maximum int64
	}{
		{"activeSeconds", int64(l.ActiveSeconds), 1, int64(m.ActiveSeconds)},
		{"stepSeconds", int64(l.StepSeconds), 1, int64(m.StepSeconds)},
		{"attentionSeconds", int64(l.AttentionSeconds), 1, int64(m.AttentionSeconds)},
		{"authorizationSeconds", int64(l.AuthorizationSeconds), 1, int64(m.AuthorizationSeconds)},
		{"maxPages", int64(l.MaxPages), 1, int64(m.MaxPages)},
		{"maxRecords", int64(l.MaxRecords), 1, int64(m.MaxRecords)},
		{"maxDetails", int64(l.MaxDetails), 0, int64(m.MaxDetails)},
		{"maxBytes", l.MaxBytes, 1024, m.MaxBytes},
	} {
		if bound.value < bound.minimum || bound.value > bound.maximum {
			return bad("limits." + bound.path)
		}
	}
	if len(c.Formats) == 0 {
		c.Formats = []string{"json"}
	}
	if len(c.Formats) > 3 {
		return bad("formats")
	}
	for _, f := range c.Formats {
		if f != "json" && f != "csv" && f != "markdown" {
			return bad("formats")
		}
	}
	return nil
}
func validateValueRef(v domain.ValueRef, parameters map[string]string) error {
	ok := false
	switch v.Kind {
	case "parameter":
		_, ok = parameters[v.Name]
		ok = ok && v.Text == nil && v.FileID == "" && v.RunID == ""
	case "text":
		ok = v.Text != nil && len(*v.Text) <= 65536 && v.Name == "" && v.FileID == "" && v.RunID == ""
	case "record":
		ok = v.RunID != "" && v.RecordID != "" && v.Field != "" && len(v.Digest) == 64 && v.Text == nil && v.FileID == ""
	case "file":
		ok = v.FileID != "" && len(v.Digest) == 64 && v.SizeBytes >= 0 && v.Text == nil && v.RunID == ""
	}
	if !ok {
		return fail("binding_invalid", "Provide one valid exact-value reference.", 400)
	}
	return nil
}

type taskSaveInput struct {
	ID               string            `json:"id,omitempty"`
	ExpectedRevision int               `json:"expectedRevision,omitempty"`
	Name             string            `json:"name"`
	Description      string            `json:"description,omitempty"`
	Config           domain.TaskConfig `json:"config"`
}
type taskRequest struct {
	Capture         *captureReceipt             `json:"capture,omitempty"`
	ProfileID       string                      `json:"profileId,omitempty"`
	ProxyID         string                      `json:"proxyId,omitempty"`
	InstantiatedIDs []string                    `json:"instantiatedIds,omitempty"`
	BulkID          string                      `json:"bulkId,omitempty"`
	ProfilePurged   bool                        `json:"profilePurged,omitempty"`
	CheckpointID    string                      `json:"checkpointId,omitempty"`
	TaskID          string                      `json:"taskId,omitempty"`
	RunID           string                      `json:"runId,omitempty"`
	ArtifactID      string                      `json:"artifactId,omitempty"`
	Binding         *domain.BindingReceipt      `json:"binding,omitempty"`
	PasteOutcomes   []domain.ItemOutcome        `json:"pasteOutcomes,omitempty"`
	ImportOutcomes  []domain.ItemOutcome        `json:"importOutcomes,omitempty"`
	Added           *int                        `json:"added,omitempty"`
	Duplicates      *int                        `json:"duplicates,omitempty"`
	CookieImport    *domain.CookieImportResult  `json:"cookieImport,omitempty"`
	RotationProxy   *domain.Proxy               `json:"rotationProxy,omitempty"`
	Rotation        *domain.RotationOutcome     `json:"rotation,omitempty"`
	Suggestions     *domain.IdentitySuggestions `json:"suggestions,omitempty"`
	PrunedAt        string                      `json:"prunedAt,omitempty"`
	OutcomeCode      string                      `json:"outcomeCode,omitempty"`
	ManagedExtension *domain.ManagedExtension    `json:"managedExtension,omitempty"`
	SyncGroupID      string                      `json:"syncGroupId,omitempty"`
	ScheduleID       string                      `json:"scheduleId,omitempty"`
	DeviceID         string                      `json:"deviceId,omitempty"`
}

func requestKey(c domain.Command, p domain.Principal) string {
	return "task:" + hash([]byte(p.CredentialID+"\x00"+p.Kind+"\x00"+p.ID)) + ":" + c.RequestID
}
func (w *Workspace) requestFingerprint(c domain.Command) string {
	cc := c
	cc.Lease = nil
	return "v2:" + w.hmacHex(canonicalJSON(cc))
}
func (w *Workspace) taskRetry(c domain.Command, p domain.Principal) (*taskRequest, error) {
	if c.RequestID == "" {
		return nil, nil
	}
	old, raw, found, e := w.store.Request(requestKey(c, p))
	if e != nil || !found {
		return nil, e
	}
	var r taskRequest
	e = json.Unmarshal(raw, &r)
	if e != nil {
		return nil, e
	}
	cc := c
	cc.Lease = nil
	matched := old == w.requestFingerprint(cc) || (!strings.HasPrefix(old, "v2:") && old == hash(canonicalJSON(cc)))
	if !matched {
		if r.PrunedAt != "" {
			return nil, fail("request_conflict", "Reuse the request ID only with the identical command.", 409)
		}
		return nil, fail("idempotency_conflict", "Reuse the request ID only with the identical command.", 409)
	}
	if r.PrunedAt != "" {
		return nil, fail("replay_expired", "This request receipt expired under workspace retention. Inspect current state before retrying.", 409)
	}
	return &r, nil
}
func (w *Workspace) saveTaskRequestLocked(tx *store.Tx, c domain.Command, p domain.Principal, r taskRequest) error {
	return tx.SaveRequest(requestKey(c, p), w.requestFingerprint(c), r)
}
func (w *Workspace) taskRequestResult(r taskRequest) (domain.CommandData, error) {
	var d domain.CommandData
	if r.ProfileID != "" && !r.ProfilePurged {
		v, e := w.profile(r.ProfileID)
		if e != nil {
			return d, e
		}
		d.Profile = &v
	}
	if len(r.InstantiatedIDs) > 0 {
		out := make([]domain.Profile, 0, len(r.InstantiatedIDs))
		for _, pid := range r.InstantiatedIDs {
			if p, e := w.profile(pid); e == nil {
				out = append(out, p)
			}
		}
		d.Profiles = out
	}
	if r.BulkID != "" {
		v, e := w.getBulk(r.BulkID)
		if e != nil {
			return d, e
		}
		d.Bulk = v
		d.OperationID = v.ID
	}
	if r.RotationProxy != nil {
		// The follow-up check is historical evidence. Never substitute the
		// current route after another check, edit or deletion.
		d.Proxy = new(publicProxy(*r.RotationProxy))
	} else if r.ProxyID != "" && r.Rotation == nil {
		v, e := get[domain.Proxy](w.store, "proxy", r.ProxyID, "Proxy not found.")
		if e != nil {
			return d, e
		}
		d.Proxy = new(publicProxy(v))
	}
	if r.CheckpointID != "" {
		v, e := get[domain.Checkpoint](w.store, "checkpoint", r.CheckpointID, "Checkpoint not found.")
		if e != nil {
			return d, e
		}
		d.Checkpoint = &v
	}
	if r.TaskID != "" {
		v, e := w.task(r.TaskID)
		if e != nil {
			return d, e
		}
		d.Task = &v
	}
	if r.RunID != "" {
		v, e := w.getRun(r.RunID)
		if e != nil {
			return d, e
		}
		d.Run = &v
	}
	if r.ArtifactID != "" {
		v, e := get[domain.Artifact](w.store, "artifact", r.ArtifactID, "Artifact not found.")
		if e != nil {
			return d, e
		}
		d.Artifact = &v
	}
	if r.Binding != nil {
		receipt := *r.Binding
		op, e := get[domain.Operation](w.store, "operation", receipt.OperationID, "Operation not found.")
		if e != nil {
			return d, e
		}
		receipt.Verified = op.Status == "succeeded"
		if op.Detail != nil {
			receipt.Coverage = *op.Detail
		}
		d.Binding = &receipt
	}
	if len(r.PasteOutcomes) > 0 {
		d.PasteOutcomes = r.PasteOutcomes
	}
	if len(r.ImportOutcomes) > 0 {
		d.ImportOutcomes = r.ImportOutcomes
	}
	d.Added = r.Added
	d.Duplicates = r.Duplicates
	if r.CookieImport != nil {
		ci := *r.CookieImport
		d.CookieImport = &ci
	}
	if r.Rotation != nil {
		rot := *r.Rotation
		rot.HistoricalCheckUnavailable = r.RotationProxy == nil
		d.Rotation = &rot
	}
	if r.Suggestions != nil {
		sug := *r.Suggestions
		d.Suggestions = &sug
	}
	if r.ManagedExtension != nil {
		ext := *r.ManagedExtension
		d.ManagedExtension = &ext
	}
	if r.SyncGroupID != "" {
		v, e := get[domain.SyncGroup](w.store, "sync_group", r.SyncGroupID, "Sync group not found.")
		if e != nil {
			return d, e
		}
		d.SyncGroup = &v
	}
	if r.ScheduleID != "" {
		v, e := get[domain.Schedule](w.store, "schedule", r.ScheduleID, "Schedule not found.")
		if e != nil {
			return d, e
		}
		d.Schedule = &v
	}
	if r.DeviceID != "" {
		v, e := get[domain.Device](w.store, "device", r.DeviceID, "Device not found.")
		if e != nil {
			return d, e
		}
		d.Device = &v
	}
	return d, nil
}
func (w *Workspace) taskCommand(ctx context.Context, c domain.Command, p domain.Principal) (domain.CommandData, error) {
	var d domain.CommandData
	switch c.Type {
	case "profile.enginePolicy":
		return w.configureEnginePolicy(ctx, c, p)
	case "session.bind":
		return w.bindCommand(ctx, c, p)
	case "task.preview":
		return w.previewTask(ctx, c, p)
	case "run.pause", "run.cancel", "run.resume":
		return w.controlRun(ctx, c, p)
	case "run.export":
		return w.exportRun(ctx, c, p)
	}
	w.authorityScheduling.atAdmission(c)
	w.runMu.Lock()
	defer w.runMu.Unlock()
	// Revocation cancels admitted callers before scanning Runs under this lock.
	// Enqueue therefore either precedes that scan or observes cancellation.
	if e := ctx.Err(); e != nil {
		return d, e
	}
	if retry, e := w.taskRetry(c, p); e != nil {
		return d, e
	} else if retry != nil {
		return w.taskRequestResult(*retry)
	}
	switch c.Type {
	case "task.list":
		return w.listTasks(c)
	case "task.archive":
		return w.archiveTaskLocked(c, p)
	case "run.list":
		return w.listRuns(c)
	case "run.compare":
		return w.compareRun(c)
	case "run.accept":
		return w.acceptRunLocked(c, p)
	case "run.start", "run.repeat":
		return w.enqueueRunLocked(c, p)
	case "run.get":
		r, e := w.getRun(c.RunID)
		d.Run = &r
		return d, e
	case "run.records":
		return w.readRunRecords(c)
	case "run.events":
		return w.readRunEvents(c)
	case "task.defaults":
		v := domain.DefaultTaskSettings()
		d.TaskDefaults = &v
	case "task.get":
		t, e := w.task(c.TaskID)
		d.Task = &t
		return d, e
	case "task.save":
		return w.saveTaskLocked(c, p)
	default:
		return d, fail("unsupported_command", "This Task command is not implemented.", 400)
	}
	return d, nil
}

func fmtInt(n int) string { return strconv.Itoa(n) }

func (w *Workspace) archiveTaskLocked(c domain.Command, p domain.Principal) (domain.CommandData, error) {
	var d domain.CommandData
	var in struct {
		ExpectedRevision int  `json:"expectedRevision"`
		Archived         bool `json:"archived"`
	}
	if e := strict(c.Input, &in); e != nil {
		return d, e
	}
	t, e := w.task(c.TaskID)
	if e != nil {
		return d, e
	}
	if t.Revision != in.ExpectedRevision {
		return d, fail("task_revision_conflict", "Task changed; reload it before updating.", 409)
	}
	t.Archived = in.Archived
	t.Revision++
	t.UpdatedAt = now()
	e = w.store.Transaction(func(tx *store.Tx) error {
		if e := tx.Set("task", t.ID, t, nil); e != nil {
			return e
		}
		if e := tx.Set("task-revision", t.ID+":"+fmtInt(t.Revision), t, nil); e != nil {
			return e
		}
		return w.saveTaskRequestLocked(tx, c, p, taskRequest{TaskID: t.ID})
	})
	d.Task = &t
	return d, e
}

func (w *Workspace) previewTask(ctx context.Context, c domain.Command, p domain.Principal) (domain.CommandData, error) {
	var d domain.CommandData
	var config domain.TaskConfig
	if c.TaskID != "" {
		if len(c.Input) > 0 {
			return d, fail("validation_error", "Choose a saved task or a supplied configuration, not both.", 400)
		}
		t, e := w.task(c.TaskID)
		if e != nil {
			return d, e
		}
		config = t.Config
	} else {
		var in struct {
			Config domain.TaskConfig `json:"config"`
		}
		if e := strict(c.Input, &in); e != nil {
			return d, e
		}
		config = in.Config
	}
	if e := w.validateTaskConfig(&config); e != nil {
		return d, e
	}
	s, e := w.running(c.SessionID)
	if e != nil {
		return d, e
	}
	if s.ProfileID != config.ProfileID {
		return d, fail("profile_mismatch", "Preview the selected task's profile.", 409)
	}
	capture, e := w.captureAuthorized(ctx, c.SessionID, c.Lease, p, domain.PageCaptureInput{Collection: config.Collection, Ready: config.Source.Ready, AuthAttention: config.Source.AuthAttention, AllowedOrigins: config.AllowedOrigins, Limit: 20})
	if e != nil {
		return d, asError(e)
	}
	if !expectedSource(config, capture.URL) {
		return d, fail("source_mismatch", "The open page is outside the configured source scope.", 409)
	}
	d.Preview = &capture
	return d, nil
}

func (w *Workspace) saveTaskLocked(c domain.Command, p domain.Principal) (domain.CommandData, error) {
	var d domain.CommandData
	var in taskSaveInput
	if e := strict(c.Input, &in); e != nil {
		return d, e
	}
	if strings.TrimSpace(in.Name) == "" || domain.UTF16Len(in.Name) > 120 || domain.UTF16Len(in.Description) > 4000 {
		return d, fail("validation_error", "Provide a task name of at most 120 characters.", 400)
	}
	if e := w.validateTaskConfig(&in.Config); e != nil {
		return d, e
	}
	if in.Config.Capture != nil {
		profile, err := w.profile(in.Config.ProfileID)
		if err != nil {
			return d, err
		}
		_, proxy, err := w.resolveRuntimeProxy(profile)
		if err != nil {
			return d, err
		}
		if err = validateCaptureMetadata(in.Config.Capture, in.Config.AllowedOrigins, proxy); err != nil {
			return d, err
		}
	}
	in.Config.NormalizeForSave()
	t := domain.Task{ID: newID(), Name: strings.TrimSpace(in.Name), Description: in.Description, Revision: 1, Config: in.Config, CreatedAt: now(), UpdatedAt: now()}
	if in.ID != "" {
		old, e := w.task(in.ID)
		if e != nil {
			return d, e
		}
		if in.ExpectedRevision != old.Revision {
			return d, fail("task_revision_conflict", "Task changed; reload it before saving.", 409)
		}
		t.ID = old.ID
		t.CreatedAt = old.CreatedAt
		t.Revision = old.Revision + 1
		t.AcceptedRunID = old.AcceptedRunID
		t.Archived = old.Archived
	} else if in.ExpectedRevision != 0 {
		return d, fail("task_revision_conflict", "A new task has no prior revision.", 409)
	}
	e := w.withUploadReferences(func() error {
		return w.store.Transaction(func(tx *store.Tx) error {
			if e := tx.Set("task", t.ID, t, nil); e != nil {
				return e
			}
			if e := tx.Set("task-revision", t.ID+":"+fmtInt(t.Revision), t, nil); e != nil {
				return e
			}
			return w.saveTaskRequestLocked(tx, c, p, taskRequest{TaskID: t.ID})
		})
	})
	d.Task = &t
	return d, e
}

package domain

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
)

// MaxCommandBytes bounds a single JSON command on the wire and on CLI stdin.
const MaxCommandBytes = 2 << 20

// Scope is a credential's token scope. Human authority is never a token scope.
type Scope string

const (
	ScopeRead  Scope = "read"
	ScopeRun   Scope = "run"
	ScopeAdmin Scope = "admin"
)

type Authority string

const (
	AuthorityRead  Authority = "read"
	AuthorityRun   Authority = "run"
	AuthorityAdmin Authority = "admin"
	AuthorityHuman Authority = "human"
)

func (a Authority) Valid() bool {
	return a == AuthorityRead || a == AuthorityRun || a == AuthorityAdmin || a == AuthorityHuman
}

type CommandSpec struct {
	Fields                []string
	Required              []string
	Authority             Authority
	SkipLiveWindowRefresh bool
}

var commandSpecs = map[string]CommandSpec{
	"cache.stats":              {Authority: AuthorityRead, SkipLiveWindowRefresh: true},
	"persona.list":             {Authority: AuthorityRead, SkipLiveWindowRefresh: true},
	"persona.presets":          {Authority: AuthorityRead, SkipLiveWindowRefresh: true},
	"persona.get":              {Fields: []string{"id"}, Required: []string{"id"}, Authority: AuthorityRead, SkipLiveWindowRefresh: true},
	"persona.lint":             {Fields: []string{"input"}, Required: []string{"input"}, Authority: AuthorityRead, SkipLiveWindowRefresh: true},
	"persona.import":           {Fields: []string{"input"}, Required: []string{"input"}, Authority: AuthorityAdmin},
	"persona.createFromPreset": {Fields: []string{"input"}, Required: []string{"input"}, Authority: AuthorityAdmin},
	"persona.delete":           {Fields: []string{"id"}, Required: []string{"id"}, Authority: AuthorityAdmin},
	"extension.list":           {Authority: AuthorityRead, SkipLiveWindowRefresh: true},
	"extension.import":         {Fields: []string{"input", "requestId"}, Required: []string{"input", "requestId"}, Authority: AuthorityAdmin},
	"extension.pin":            {Fields: []string{"profileId", "input", "requestId"}, Required: []string{"profileId", "input", "requestId"}, Authority: AuthorityAdmin},
	"extension.delete":         {Fields: []string{"id", "input"}, Required: []string{"id", "input"}, Authority: AuthorityAdmin},
	"sync.list":                {Authority: AuthorityRead, SkipLiveWindowRefresh: true},
	"sync.create":              {Fields: []string{"input", "requestId"}, Required: []string{"input", "requestId"}, Authority: AuthorityRun},
	"sync.pause":               {Fields: []string{"id"}, Required: []string{"id"}, Authority: AuthorityRun},
	"sync.resume":              {Fields: []string{"id"}, Required: []string{"id"}, Authority: AuthorityRun},
	"sync.delete":              {Fields: []string{"id"}, Required: []string{"id"}, Authority: AuthorityRun},
	"sync.dispatch":            {Fields: []string{"id", "input", "requestId"}, Required: []string{"id", "input", "requestId"}, Authority: AuthorityRun},
	"warmup.recipe":            {Fields: []string{"input"}, Required: []string{"input"}, Authority: AuthorityRead, SkipLiveWindowRefresh: true},
	"schedule.list":            {Authority: AuthorityRead, SkipLiveWindowRefresh: true},
	"schedule.save":            {Fields: []string{"input", "requestId"}, Required: []string{"input", "requestId"}, Authority: AuthorityAdmin},
	"schedule.setEnabled":      {Fields: []string{"id", "enabled", "requestId"}, Required: []string{"id", "enabled", "requestId"}, Authority: AuthorityAdmin},
	"schedule.delete":          {Fields: []string{"id"}, Required: []string{"id"}, Authority: AuthorityAdmin},
	"schedule.triggerNow":      {Fields: []string{"id", "requestId"}, Required: []string{"id", "requestId"}, Authority: AuthorityRun},
	"device.list":              {Authority: AuthorityRead, SkipLiveWindowRefresh: true},
	"device.discover":          {Authority: AuthorityAdmin},
	"device.bind":              {Fields: []string{"input", "requestId"}, Required: []string{"input", "requestId"}, Authority: AuthorityAdmin},
	"device.unbind":            {Fields: []string{"input", "requestId"}, Required: []string{"input", "requestId"}, Authority: AuthorityAdmin},
	"session.capture.stats":    {Fields: []string{"sessionId"}, Required: []string{"sessionId"}, Authority: AuthorityRead, SkipLiveWindowRefresh: true},
	"session.capture.export":   {Fields: []string{"sessionId", "lease", "requestId"}, Required: []string{"sessionId", "requestId"}, Authority: AuthorityAdmin, SkipLiveWindowRefresh: true},
	"capture.replay":           {Fields: []string{"artifactId", "input"}, Required: []string{"artifactId"}, Authority: AuthorityAdmin, SkipLiveWindowRefresh: true},
	"capture.lookup":           {Fields: []string{"artifactId", "input"}, Required: []string{"artifactId", "input"}, Authority: AuthorityAdmin, SkipLiveWindowRefresh: true},

	"collection.records":       {Fields: []string{"collectionId", "input"}, Required: []string{"collectionId"}, Authority: AuthorityRead, SkipLiveWindowRefresh: true},
	"operation.list":           {Fields: []string{"input"}, Authority: AuthorityRead, SkipLiveWindowRefresh: true},
	"session.bind":             {Fields: []string{"sessionId", "lease", "input", "requestId"}, Required: []string{"sessionId", "input", "requestId"}, Authority: AuthorityRun},
	"session.start":            {Fields: []string{"capture", "profileId", "pageLoading", "preset", "display", "headless", "inputMode", "allowedOrigins", "dialogs", "consoleCapture", "expectedProfile", "waitMs"}, Required: []string{"profileId"}, Authority: AuthorityRun},
	"pageLoading.preview":      {Fields: []string{"input"}, Required: []string{"input"}, Authority: AuthorityRead, SkipLiveWindowRefresh: true},
	"session.quick":            {Fields: []string{"capture", "url", "engine", "pageLoading", "preset", "display", "headless", "inputMode", "allowedOrigins", "dialogs", "consoleCapture", "waitMs"}, Authority: AuthorityRun},
	"session.show":             {Fields: []string{"sessionId"}, Required: []string{"sessionId"}, Authority: AuthorityHuman},
	"session.health":           {Fields: []string{"sessionId"}, Required: []string{"sessionId"}, Authority: AuthorityRead, SkipLiveWindowRefresh: true},
	"session.waitForChallenge": {Fields: []string{"sessionId", "timeoutMs"}, Required: []string{"sessionId"}, Authority: AuthorityRead, SkipLiveWindowRefresh: true},
	"session.fetch":            {Fields: []string{"sessionId", "input", "lease"}, Required: []string{"sessionId", "input"}, Authority: AuthorityRun},
	"session.pageLoading":      {Fields: []string{"sessionId", "input", "lease"}, Required: []string{"sessionId", "input"}, Authority: AuthorityRun},
	"profile.cloneWarm":        {Fields: []string{"profileId"}, Required: []string{"profileId"}, Authority: AuthorityAdmin},
	"session.reopen":           {Fields: []string{"sessionId", "display"}, Required: []string{"sessionId", "display"}, Authority: AuthorityHuman},
	"session.restart":          {Fields: []string{"sessionId", "lease", "waitMs"}, Required: []string{"sessionId"}, Authority: AuthorityRun},
	"session.stop":             {Fields: []string{"sessionId", "lease"}, Required: []string{"sessionId"}, Authority: AuthorityRun},
	"session.stopIdle":         {Fields: []string{"input"}, Authority: AuthorityHuman},
	"session.acquire":          {Fields: []string{"sessionId", "owner", "inputMode"}, Required: []string{"sessionId", "owner"}, Authority: AuthorityRun},
	"session.pacing":           {Fields: []string{"sessionId", "inputMode", "lease"}, Required: []string{"sessionId", "inputMode"}, Authority: AuthorityRun},
	"session.takeover":         {Fields: []string{"sessionId"}, Required: []string{"sessionId"}, Authority: AuthorityHuman},
	"session.resume":           {Fields: []string{"sessionId", "to", "note"}, Required: []string{"sessionId"}, Authority: AuthorityHuman},
	"session.release":          {Fields: []string{"sessionId", "lease"}, Required: []string{"sessionId"}, Authority: AuthorityRun},
	"session.attention":        {Fields: []string{"sessionId", "reason", "lease"}, Required: []string{"sessionId", "reason"}, Authority: AuthorityRun},
	"session.observe":          {Fields: []string{"sessionId", "pageId", "find", "scope", "interactiveOnly", "maxElements", "diff", "toFile"}, Required: []string{"sessionId"}, Authority: AuthorityRead},
	"session.act":              {Fields: []string{"sessionId", "action", "lease", "requestId", "expectedTarget"}, Required: []string{"sessionId", "action"}, Authority: AuthorityRun},
	"session.batch":            {Fields: []string{"sessionId", "input", "lease", "requestId"}, Required: []string{"sessionId", "input"}, Authority: AuthorityRun},
	"session.overrides":        {Fields: []string{"sessionId", "input", "lease"}, Required: []string{"sessionId", "input"}, Authority: AuthorityAdmin},
	"session.rows":             {Fields: []string{"sessionId", "input", "lease", "expectedTarget"}, Required: []string{"sessionId", "input"}, Authority: AuthorityRun},
	"session.extract":          {Fields: []string{"sessionId", "input", "lease", "expectedTarget"}, Required: []string{"sessionId", "input"}, Authority: AuthorityRun},
	"session.screenshot":       {Fields: []string{"sessionId", "image"}, Required: []string{"sessionId"}, Authority: AuthorityRun},
	"session.record":           {Fields: []string{"sessionId", "enabled"}, Required: []string{"sessionId", "enabled"}, Authority: AuthorityHuman},
	"profile.enginePolicy":     {Fields: []string{"profileId", "input", "requestId"}, Required: []string{"profileId", "input", "requestId"}, Authority: AuthorityHuman},
	"profile.keep":             {Fields: []string{"profileId", "name", "requestId"}, Required: []string{"profileId", "name", "requestId"}, Authority: AuthorityAdmin},
	"profile.create":           {Fields: []string{"input"}, Required: []string{"input"}, Authority: AuthorityAdmin},
	"profile.update":           {Fields: []string{"profileId", "input", "expectedProfile"}, Required: []string{"profileId", "input"}, Authority: AuthorityAdmin},
	"profile.duplicate":        {Fields: []string{"profileId"}, Required: []string{"profileId"}, Authority: AuthorityAdmin},
	"profile.delete":           {Fields: []string{"profileId"}, Required: []string{"profileId"}, Authority: AuthorityAdmin},
	"proposal.create":          {Fields: []string{"sessionId", "title", "action", "verification", "lease", "requestId"}, Required: []string{"sessionId", "title", "action", "verification"}, Authority: AuthorityRun},
	"proposal.approve":         {Fields: []string{"proposalId"}, Required: []string{"proposalId"}, Authority: AuthorityHuman},
	"proposal.reject":          {Fields: []string{"proposalId"}, Required: []string{"proposalId"}, Authority: AuthorityHuman},
	"proposal.verify":          {Fields: []string{"proposalId"}, Required: []string{"proposalId"}, Authority: AuthorityRun},
	"collection.export":        {Fields: []string{"collectionId", "format"}, Required: []string{"collectionId", "format"}, Authority: AuthorityRun},
	"collection.delete":        {Fields: []string{"collectionId"}, Required: []string{"collectionId"}, Authority: AuthorityAdmin},
	"checkpoint.create":        {Fields: []string{"profileId"}, Required: []string{"profileId"}, Authority: AuthorityAdmin},
	"checkpoint.restore":       {Fields: []string{"checkpointId", "name"}, Required: []string{"checkpointId"}, Authority: AuthorityAdmin},
	"settings.update":          {Fields: []string{"input"}, Required: []string{"input"}, Authority: AuthorityHuman},
	"retention.update":         {Fields: []string{"input"}, Required: []string{"input"}, Authority: AuthorityAdmin},
	"retention.preview":        {Authority: AuthorityAdmin, SkipLiveWindowRefresh: true},
	"retention.prune":          {Fields: []string{"previewId", "requestId"}, Required: []string{"previewId", "requestId"}, Authority: AuthorityAdmin},
	"task.defaults":            {Authority: AuthorityRead, SkipLiveWindowRefresh: true},
	"task.list":                {Fields: []string{"input"}, Authority: AuthorityRead, SkipLiveWindowRefresh: true},
	"task.get":                 {Fields: []string{"taskId"}, Required: []string{"taskId"}, Authority: AuthorityRead, SkipLiveWindowRefresh: true},
	"task.save":                {Fields: []string{"input", "requestId"}, Required: []string{"input", "requestId"}, Authority: AuthorityAdmin},
	"task.archive":             {Fields: []string{"taskId", "input", "requestId"}, Required: []string{"taskId", "input", "requestId"}, Authority: AuthorityAdmin},
	"task.preview":             {Fields: []string{"taskId", "sessionId", "lease", "input"}, Required: []string{"sessionId"}, Authority: AuthorityRun},
	"run.start":                {Fields: []string{"taskId", "input", "requestId", "expectedProfile", "captureRevision"}, Required: []string{"taskId", "requestId"}, Authority: AuthorityRun},
	"run.repeat":               {Fields: []string{"runId", "requestId", "captureRevision"}, Required: []string{"runId", "requestId"}, Authority: AuthorityRun},
	"run.get":                  {Fields: []string{"runId"}, Required: []string{"runId"}, Authority: AuthorityRead, SkipLiveWindowRefresh: true},
	"run.list":                 {Fields: []string{"input"}, Authority: AuthorityRead, SkipLiveWindowRefresh: true},
	"run.records":              {Fields: []string{"runId", "input"}, Required: []string{"runId"}, Authority: AuthorityRead, SkipLiveWindowRefresh: true},
	"run.events":               {Fields: []string{"runId", "input"}, Required: []string{"runId"}, Authority: AuthorityRead, SkipLiveWindowRefresh: true},
	"run.compare":              {Fields: []string{"runId", "input"}, Required: []string{"runId"}, Authority: AuthorityRead, SkipLiveWindowRefresh: true},
	"run.pause":                {Fields: []string{"runId", "requestId"}, Required: []string{"runId", "requestId"}, Authority: AuthorityRun},
	"run.cancel":               {Fields: []string{"runId", "requestId"}, Required: []string{"runId", "requestId"}, Authority: AuthorityRun},
	"run.resume":               {Fields: []string{"runId", "input", "requestId"}, Required: []string{"runId", "input", "requestId"}, Authority: AuthorityRun},
	"run.accept":               {Fields: []string{"runId", "input", "requestId"}, Required: []string{"runId", "input", "requestId"}, Authority: AuthorityHuman},
	"run.export":               {Fields: []string{"runId", "format", "requestId"}, Required: []string{"runId", "format", "requestId"}, Authority: AuthorityRun},
	"session.recover":          {Fields: []string{"sessionId", "requestId"}, Required: []string{"sessionId", "requestId"}, Authority: AuthorityRun},
	"session.dialog":           {Fields: []string{"sessionId", "dialogId", "accept", "promptText"}, Required: []string{"sessionId", "dialogId", "accept"}, Authority: AuthorityHuman},
	"session.downloads":        {Fields: []string{"sessionId"}, Required: []string{"sessionId"}, Authority: AuthorityRead},
	"session.pick":             {Fields: []string{"sessionId", "pageId", "point", "ref", "within", "revision", "allowedOrigins", "requestId"}, Required: []string{"sessionId"}, Authority: AuthorityHuman},
	"session.evaluate":         {Fields: []string{"sessionId", "pageId", "frame", "expression", "world", "timeoutMs", "requestId", "lease"}, Required: []string{"sessionId", "expression", "requestId"}, Authority: AuthorityRun},
	"session.console":          {Fields: []string{"sessionId", "pageId", "cursor", "limit"}, Required: []string{"sessionId"}, Authority: AuthorityRead},
	"session.network":          {Fields: []string{"sessionId", "pageId", "cursor", "limit"}, Required: []string{"sessionId"}, Authority: AuthorityRead},
	"session.files":            {Fields: []string{"sessionId", "pageId", "find", "limit", "timeoutMs"}, Required: []string{"sessionId"}, Authority: AuthorityRead},
	"session.attach":           {Fields: []string{"sessionId", "requestId"}, Required: []string{"sessionId", "requestId"}, Authority: AuthorityAdmin},
	"session.detach":           {Fields: []string{"sessionId"}, Required: []string{"sessionId"}, Authority: AuthorityAdmin},
	"profile.open":             {Fields: []string{"profileId", "url", "requestId", "lease"}, Required: []string{"profileId", "url", "requestId"}, Authority: AuthorityRun},
	"attention.list":           {Fields: []string{"cursor", "limit"}, Authority: AuthorityRead, SkipLiveWindowRefresh: true},
	"outcome.reconcile":        {Fields: []string{"kind", "id", "sessionId", "members", "outcome", "reason", "expectedRevision", "requestId"}, Required: []string{"kind", "outcome", "reason", "requestId"}, Authority: AuthorityHuman},
	"proxy.list":               {Fields: []string{"cursor", "limit"}, Authority: AuthorityRead, SkipLiveWindowRefresh: true},
	"proxy.check":              {Fields: []string{"proxyId"}, Required: []string{"proxyId"}, Authority: AuthorityRun},
	"proxy.create":             {Fields: []string{"input", "requestId"}, Required: []string{"input", "requestId"}, Authority: AuthorityAdmin},
	"proxy.update":             {Fields: []string{"proxyId", "input"}, Required: []string{"proxyId", "input"}, Authority: AuthorityAdmin},
	"proxy.delete":             {Fields: []string{"proxyId"}, Required: []string{"proxyId"}, Authority: AuthorityAdmin},
	"proxy.paste":              {Fields: []string{"input", "requestId"}, Required: []string{"input", "requestId"}, Authority: AuthorityAdmin},
	"proxy.rotate":             {Fields: []string{"proxyId", "input", "requestId"}, Required: []string{"proxyId", "requestId"}, Authority: AuthorityAdmin},
	"proxy.acceptCountry":      {Fields: []string{"proxyId", "input"}, Required: []string{"proxyId", "input"}, Authority: AuthorityHuman},
	"group.create":             {Fields: []string{"input"}, Required: []string{"input"}, Authority: AuthorityAdmin},
	"group.update":             {Fields: []string{"groupId", "input"}, Required: []string{"groupId", "input"}, Authority: AuthorityAdmin},
	"group.delete":             {Fields: []string{"groupId"}, Required: []string{"groupId"}, Authority: AuthorityAdmin},
	"profile.bulk":             {Fields: []string{"input", "requestId"}, Required: []string{"input", "requestId"}, Authority: AuthorityAdmin},
	"bulk.get":                 {Fields: []string{"operationId"}, Required: []string{"operationId"}, Authority: AuthorityRead, SkipLiveWindowRefresh: true},
	"template.create":          {Fields: []string{"input"}, Required: []string{"input"}, Authority: AuthorityAdmin},
	"template.update":          {Fields: []string{"templateId", "input"}, Required: []string{"templateId", "input"}, Authority: AuthorityAdmin},
	"template.delete":          {Fields: []string{"templateId"}, Required: []string{"templateId"}, Authority: AuthorityAdmin},
	"template.instantiate":     {Fields: []string{"templateId", "input", "requestId"}, Required: []string{"templateId", "input", "requestId"}, Authority: AuthorityAdmin},
	"profile.trash":            {Fields: []string{"profileId"}, Required: []string{"profileId"}, Authority: AuthorityAdmin},
	"profile.restore":          {Fields: []string{"profileId"}, Required: []string{"profileId"}, Authority: AuthorityAdmin},
	"profile.cleanupPlan":      {Fields: []string{"profileId"}, Required: []string{"profileId"}, Authority: AuthorityAdmin, SkipLiveWindowRefresh: true},
	"profile.purge":            {Fields: []string{"profileId", "requestId"}, Required: []string{"profileId", "requestId"}, Authority: AuthorityAdmin},
	"task.delete":              {Fields: []string{"taskId"}, Required: []string{"taskId"}, Authority: AuthorityAdmin},
	"run.delete":               {Fields: []string{"runId"}, Required: []string{"runId"}, Authority: AuthorityAdmin},
	"run.unaccept":             {Fields: []string{"runId"}, Required: []string{"runId"}, Authority: AuthorityHuman},
	"checkpoint.delete":        {Fields: []string{"checkpointId"}, Required: []string{"checkpointId"}, Authority: AuthorityAdmin},
	"artifact.delete":          {Fields: []string{"artifactId"}, Required: []string{"artifactId"}, Authority: AuthorityAdmin},
	"cookie.export":            {Fields: []string{"profileId", "format"}, Required: []string{"profileId", "format"}, Authority: AuthorityAdmin},
	"cookie.import":            {Fields: []string{"profileId", "input", "requestId"}, Required: []string{"profileId", "input", "requestId"}, Authority: AuthorityAdmin},
	"profile.importCsv":        {Fields: []string{"input", "requestId"}, Required: []string{"input", "requestId"}, Authority: AuthorityAdmin},
	"profile.identity":         {Fields: []string{"profileId"}, Required: []string{"profileId"}, Authority: AuthorityRead, SkipLiveWindowRefresh: true},
	"account.list":             {Fields: []string{"profileId"}, Required: []string{"profileId"}, Authority: AuthorityAdmin, SkipLiveWindowRefresh: true},
	"account.save":             {Fields: []string{"profileId", "input"}, Required: []string{"profileId", "input"}, Authority: AuthorityAdmin},
	"account.remove":           {Fields: []string{"profileId", "input"}, Required: []string{"profileId", "input"}, Authority: AuthorityAdmin},
	"account.find":             {Fields: []string{"input"}, Required: []string{"input"}, Authority: AuthorityRead, SkipLiveWindowRefresh: true},
}

// CommandAccepts reports whether the command type accepts the named field.
func CommandAccepts(kind, field string) bool {
	spec, ok := commandSpecs[kind]
	return ok && slices.Contains(spec.Fields, field)
}

// CommandAuthority fails closed for unknown commands.
func CommandAuthority(kind string) Authority { return commandSpecs[kind].Authority }

// CommandSkipsLiveWindowRefresh reports whether a metadata or report command
// must avoid triggering live window geometry refresh during state assembly.
func CommandSkipsLiveWindowRefresh(kind string) bool { return commandSpecs[kind].SkipLiveWindowRefresh }

func CommandSpecs() map[string]CommandSpec {
	specs := make(map[string]CommandSpec, len(commandSpecs))
	for kind, spec := range commandSpecs {
		specs[kind] = CommandSpec{
			Fields:                slices.Clone(spec.Fields),
			Required:              slices.Clone(spec.Required),
			Authority:             spec.Authority,
			SkipLiveWindowRefresh: spec.SkipLiveWindowRefresh,
		}
	}
	return specs
}

func ArtifactAuthority(kind string) Authority {
	switch kind {
	case "screenshot", "recording", "json", "csv", "markdown", "run-result", "download", "observation":
		return AuthorityRead
	case "checkpoint", "cookie-export", "cookie-rollback", "portable-archive", CaptureArtifactKind:
		return AuthorityAdmin
	default:
		return ""
	}
}

var actionFields = map[string][]string{
	"navigate":   {"url", "waitUntil"},
	"click":      {"ref", "selector", "frames", "shadow", "revision"},
	"fill":       {"ref", "selector", "frames", "shadow", "revision", "text"},
	"type":       {"ref", "selector", "frames", "shadow", "revision", "text"},
	"press":      {"key"},
	"scroll":     {"x", "y"},
	"back":       nil,
	"forward":    nil,
	"reload":     nil,
	"newPage":    {"url", "waitUntil"},
	"switchPage": {"pageId"},
	"closePage":  {"pageId"},
	"pointer":    {"x", "y", "button"},
	"upload":     {"ref", "selector", "frames", "shadow", "revision", "fileId"},
	"wait":       {"condition", "timeoutMs"},
	"hover":      {"ref", "selector", "frames", "shadow", "revision"},
	"select":     {"ref", "selector", "frames", "shadow", "revision", "values", "labels"},
	"dialog":     {"policy"},
}

var actionRequired = map[string][]string{
	"navigate":   {"url"},
	"fill":       {"text"},
	"type":       {"text"},
	"press":      {"key"},
	"scroll":     {"y"},
	"switchPage": {"pageId"},
	"closePage":  {"pageId"},
	"pointer":    {"x", "y"},
	"upload":     {"fileId"},
	"wait":       {"condition", "timeoutMs"},
	"dialog":     {"policy"},
}

func taggedFields(data []byte, kind string, fields []string, known bool, required []string) (map[string]json.RawMessage, error) {
	if !known {
		return nil, fmt.Errorf("unsupported type %q", kind)
	}
	values, err := objectFields(data)
	if err != nil {
		return nil, err
	}
	for key, value := range values {
		if key != "type" && !slices.Contains(fields, key) {
			return nil, fmt.Errorf("field %q is not valid for %s", key, kind)
		}
		if bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
			return nil, fmt.Errorf("field %q cannot be null", key)
		}
	}
	for _, key := range required {
		value, ok := values[key]
		if !ok || key != "text" && bytes.Equal(value, []byte(`""`)) {
			return nil, fmt.Errorf("field %q is required", key)
		}
	}
	return values, nil
}
func (c *Command) UnmarshalJSON(data []byte) error {
	type wire Command
	var value wire
	if err := DecodeStrict(bytes.NewReader(data), &value); err != nil {
		var header struct{ Type string }
		if json.Unmarshal(data, &header) == nil && isAccountCommand(header.Type) {
			return fmt.Errorf("invalid account command fields")
		}
		return err
	}
	spec, known := commandSpecs[value.Type]
	fields, err := taggedFields(data, value.Type, slices.Concat(spec.Fields, []string{"omitState"}), known, spec.Required)
	if err != nil {
		if isAccountCommand(value.Type) {
			return fmt.Errorf("invalid account command fields")
		}
		return err
	}
	if isAccountCommand(value.Type) {
		if _, err := DecodeAccountCommandInput(Command(value)); err != nil {
			return err
		}
	}
	if policy, present := fields["capture"]; present {
		if err := checkRequiredConfigFields(policy, value.Capture); err != nil {
			return fmt.Errorf("invalid capture settings: %w", err)
		}
	}
	if policy, present := fields["pageLoading"]; present {
		if err := checkRequiredConfigFields(policy, value.PageLoading); err != nil {
			return fmt.Errorf("invalid pageLoading settings: %w", err)
		}
	}
	if _, present := fields["preset"]; present {
		if _, ok := PageLoadingPreset(value.Preset); !ok {
			return fmt.Errorf("preset must be minimal-ssr or direct-static")
		}
		if _, hasLoading := fields["pageLoading"]; hasLoading {
			return fmt.Errorf("choose either preset or pageLoading, not both")
		}
	}
	for _, id := range []string{value.TaskID, value.RunID, value.ProfileID, value.SessionID, value.ProposalID, value.CollectionID, value.CheckpointID, value.Owner} {
		if len(id) > 120 {
			return fmt.Errorf("identifier exceeds 120 characters")
		}
	}
	if len(value.RequestID) > 200 {
		return fmt.Errorf("request ID exceeds 200 characters")
	}
	if value.InputMode != "" && !ValidInputMode(value.InputMode) {
		return fmt.Errorf("choose rules, instant, or natural inputMode")
	}
	if _, present := fields["requestId"]; present && value.RequestID == "" {
		return fmt.Errorf("request ID cannot be empty")
	}
	if _, present := fields["inputMode"]; present && value.InputMode == "" {
		return fmt.Errorf("inputMode cannot be empty")
	}
	if _, present := fields["display"]; present && !value.Display.Valid() {
		return fmt.Errorf("display must be window, background, or headless")
	}
	if value.Headless != nil && value.Display != "" {
		legacy := DisplayWindow
		if *value.Headless {
			legacy = DisplayHeadless
		}
		if legacy != value.Display {
			return fmt.Errorf("display conflicts with headless")
		}
	}
	if value.Type == "session.reopen" && value.Display == DisplayHeadless {
		return fmt.Errorf("display must be window or background when reopening")
	}
	if profile := value.ExpectedProfile; profile != nil {
		if profile.ID == "" || len(profile.ID) > 120 || profile.UpdatedAt == "" || len(profile.UpdatedAt) > 64 ||
			len(profile.ProxyID) > 120 || profile.ProxyRevision < 0 || (profile.ProxyID == "") != (profile.ProxyRevision == 0) {
			return fmt.Errorf("expectedProfile needs an ID, update time and, for a saved connection, its ID and positive revision")
		}
	}
	if target := value.ExpectedTarget; target != nil && target.ReviewedSnapshotID != "" {
		a := value.Action
		if value.Type != "session.act" || a == nil || a.Ref == "" || !a.SupportsControlReview() {
			return fmt.Errorf("reviewedSnapshotId needs a ref and a click, fill, hover or single selection by label")
		}
	}
	if err := validateWave2Command(Command(value), fields); err != nil {
		return err
	}
	if err := validateWave3Command(Command(value), fields); err != nil {
		return err
	}
	v4 := Command(value)
	if err := validateWave4Command(&v4, fields); err != nil {
		return err
	}
	*c = v4
	_, c.NameProvided = fields["name"]
	_, c.FindProvided = fields["find"]
	return nil
}
func (c Command) MarshalJSON() ([]byte, error) {
	type wire Command
	encoded, err := json.Marshal(wire(c))
	if err != nil || !c.NameProvided && !c.FindProvided {
		return encoded, err
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(encoded, &fields); err != nil {
		return nil, err
	}
	if c.NameProvided {
		fields["name"], err = json.Marshal(c.Name)
		if err != nil {
			return nil, err
		}
	}
	// Preserve an empty filter so a pending option cannot become a legacy read.
	if c.FindProvided {
		fields["find"], err = json.Marshal(c.Find)
		if err != nil {
			return nil, err
		}
	}
	return json.Marshal(fields)
}

func ValidateCommand(command Command) error {
	encoded, err := json.Marshal(command)
	if err != nil {
		return err
	}
	var checked Command
	return json.Unmarshal(encoded, &checked)
}
func (a BrowserAction) SupportsControlReview() bool {
	switch a.Type {
	case "click", "fill", "hover":
		return true
	case "select":
		return a.Labels != nil && len(*a.Labels) == 1 && (*a.Labels)[0] != "" && a.Values == nil
	}
	return false
}

func (a *BrowserAction) UnmarshalJSON(data []byte) error {
	type wire BrowserAction
	var value wire
	if err := DecodeStrict(bytes.NewReader(data), &value); err != nil {
		return err
	}
	fields, known := actionFields[value.Type]
	if _, err := taggedFields(data, value.Type, fields, known, actionRequired[value.Type]); err != nil {
		return err
	}
	if err := validateWave2Action(BrowserAction(value)); err != nil {
		return err
	}
	*a = BrowserAction(value)
	return nil
}
func (a BrowserAction) MarshalJSON() ([]byte, error) {
	type wire BrowserAction
	encoded, err := json.Marshal(wire(a))
	if err != nil {
		return nil, err
	}
	if (a.Type == "fill" || a.Type == "type") && a.Text == "" {
		var fields map[string]json.RawMessage
		_ = json.Unmarshal(encoded, &fields)
		fields["text"] = json.RawMessage(`""`)
		return json.Marshal(fields)
	}
	return encoded, nil
}

// CommandNeedsHuman lists conditional sub-operations independently of token scope.
func CommandNeedsHuman(c Command) bool {
	if c.Type == "account.find" {
		var fields map[string]json.RawMessage
		_ = json.Unmarshal(c.Input, &fields)
		_, loose := fields["query"]
		return loose
	}
	if c.Type == "session.act" && c.Action != nil && c.Action.Type == "dialog" {
		return c.Action.Policy != DialogAttention
	}
	if c.Type == "session.batch" || c.Type == "sync.dispatch" {
		var batch BatchInput
		_ = json.Unmarshal(c.Input, &batch)
		for _, a := range batch.Actions {
			if a.Type == "dialog" && a.Policy != DialogAttention {
				return true
			}
		}
	}
	if c.Type == "profile.create" || c.Type == "profile.update" {
		var input struct {
			AllowUnattendedWrites bool `json:"allowUnattendedWrites"`
		}
		_ = json.Unmarshal(c.Input, &input)
		return input.AllowUnattendedWrites
	}
	if c.Type == "run.resume" {
		var input struct {
			AttentionID string `json:"attentionId"`
		}
		_ = json.Unmarshal(c.Input, &input)
		return input.AttentionID != ""
	}
	return false
}

func CommandAuthorityFor(c Command) Authority {
	if CommandNeedsHuman(c) {
		return AuthorityHuman
	}
	if c.Type == "session.observe" && c.ToFile != nil && *c.ToFile {
		return AuthorityRun
	}
	if c.CaptureRevision != nil && (c.Type == "run.start" || c.Type == "run.repeat") {
		return AuthorityAdmin
	}
	if c.Capture != nil && (c.Type == "session.start" || c.Type == "session.quick") {
		return AuthorityAdmin
	}
	return CommandAuthority(c.Type)
}

package domain

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
)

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
	Fields    string
	Required  string
	Authority Authority
}

var commandSpecs = map[string]CommandSpec{
	"collection.records":   {Fields: "collectionId input", Required: "collectionId", Authority: AuthorityRead},
	"operation.list":       {Fields: "input", Authority: AuthorityRead},
	"session.bind":         {Fields: "sessionId lease input requestId", Required: "sessionId input requestId", Authority: AuthorityRun},
	"session.start":        {Fields: "profileId display headless inputMode allowedOrigins dialogs consoleCapture", Required: "profileId", Authority: AuthorityRun},
	"session.quick":        {Fields: "url engine display headless inputMode allowedOrigins dialogs consoleCapture", Required: "", Authority: AuthorityRun},
	"session.show":         {Fields: "sessionId", Required: "sessionId", Authority: AuthorityHuman},
	"session.reopen":       {Fields: "sessionId display", Required: "sessionId display", Authority: AuthorityHuman},
	"session.stop":         {Fields: "sessionId lease", Required: "sessionId", Authority: AuthorityRun},
	"session.acquire":      {Fields: "sessionId owner inputMode", Required: "sessionId owner", Authority: AuthorityRun},
	"session.pacing":       {Fields: "sessionId inputMode lease", Required: "sessionId inputMode", Authority: AuthorityRun},
	"session.takeover":     {Fields: "sessionId", Required: "sessionId", Authority: AuthorityHuman},
	"session.resume":       {Fields: "sessionId to note", Required: "sessionId", Authority: AuthorityHuman},
	"session.release":      {Fields: "sessionId lease", Required: "sessionId", Authority: AuthorityRun},
	"session.attention":    {Fields: "sessionId reason lease", Required: "sessionId reason", Authority: AuthorityRun},
	"session.observe":      {Fields: "sessionId pageId find scope interactiveOnly maxElements diff toFile", Required: "sessionId", Authority: AuthorityRead},
	"session.act":          {Fields: "sessionId action lease requestId", Required: "sessionId action", Authority: AuthorityRun},
	"session.batch":        {Fields: "sessionId input lease requestId", Required: "sessionId input", Authority: AuthorityRun},
	"session.extract":      {Fields: "sessionId input lease", Required: "sessionId input", Authority: AuthorityRun},
	"session.screenshot":   {Fields: "sessionId image", Required: "sessionId", Authority: AuthorityRun},
	"session.record":       {Fields: "sessionId enabled", Required: "sessionId enabled", Authority: AuthorityHuman},
	"profile.enginePolicy": {Fields: "profileId input requestId", Required: "profileId input requestId", Authority: AuthorityHuman},
	"profile.keep":         {Fields: "profileId name requestId", Required: "profileId name requestId", Authority: AuthorityAdmin},
	"profile.create":       {Fields: "input", Required: "input", Authority: AuthorityAdmin},
	"profile.update":       {Fields: "profileId input", Required: "profileId input", Authority: AuthorityAdmin},
	"profile.duplicate":    {Fields: "profileId", Required: "profileId", Authority: AuthorityAdmin},
	"profile.delete":       {Fields: "profileId", Required: "profileId", Authority: AuthorityAdmin},
	"proposal.create":      {Fields: "sessionId title action verification lease requestId", Required: "sessionId title action verification", Authority: AuthorityRun},
	"proposal.approve":     {Fields: "proposalId", Required: "proposalId", Authority: AuthorityHuman},
	"proposal.reject":      {Fields: "proposalId", Required: "proposalId", Authority: AuthorityHuman},
	"proposal.verify":      {Fields: "proposalId", Required: "proposalId", Authority: AuthorityRun},
	"collection.export":    {Fields: "collectionId format", Required: "collectionId format", Authority: AuthorityRun},
	"collection.delete":    {Fields: "collectionId", Required: "collectionId", Authority: AuthorityAdmin},
	"checkpoint.create":    {Fields: "profileId", Required: "profileId", Authority: AuthorityAdmin},
	"checkpoint.restore":   {Fields: "checkpointId name", Required: "checkpointId", Authority: AuthorityAdmin},
	"settings.update":      {Fields: "input", Required: "input", Authority: AuthorityHuman},
	"retention.update":     {Fields: "input", Required: "input", Authority: AuthorityAdmin},
	"retention.preview":    {Fields: "", Required: "", Authority: AuthorityAdmin},
	"retention.prune":      {Fields: "previewId requestId", Required: "previewId requestId", Authority: AuthorityAdmin},
	"task.defaults":        {Fields: "", Required: "", Authority: AuthorityRead},
	"task.list":            {Fields: "input", Required: "", Authority: AuthorityRead},
	"task.get":             {Fields: "taskId", Required: "taskId", Authority: AuthorityRead},
	"task.save":            {Fields: "input requestId", Required: "input requestId", Authority: AuthorityAdmin},
	"task.archive":         {Fields: "taskId input requestId", Required: "taskId input requestId", Authority: AuthorityAdmin},
	"task.preview":         {Fields: "taskId sessionId lease input", Required: "sessionId", Authority: AuthorityRun},
	"run.start":            {Fields: "taskId input requestId", Required: "taskId requestId", Authority: AuthorityRun},
	"run.repeat":           {Fields: "runId requestId", Required: "runId requestId", Authority: AuthorityRun},
	"run.get":              {Fields: "runId", Required: "runId", Authority: AuthorityRead},
	"run.list":             {Fields: "input", Required: "", Authority: AuthorityRead},
	"run.records":          {Fields: "runId input", Required: "runId", Authority: AuthorityRead},
	"run.events":           {Fields: "runId input", Required: "runId", Authority: AuthorityRead},
	"run.compare":          {Fields: "runId input", Required: "runId", Authority: AuthorityRead},
	"run.pause":            {Fields: "runId requestId", Required: "runId requestId", Authority: AuthorityRun},
	"run.cancel":           {Fields: "runId requestId", Required: "runId requestId", Authority: AuthorityRun},
	"run.resume":           {Fields: "runId input requestId", Required: "runId input requestId", Authority: AuthorityRun},
	"run.accept":           {Fields: "runId input requestId", Required: "runId input requestId", Authority: AuthorityHuman},
	"run.export":           {Fields: "runId format requestId", Required: "runId format requestId", Authority: AuthorityRun},
	"session.recover":      {Fields: "sessionId requestId", Required: "sessionId requestId", Authority: AuthorityRun},
	"session.dialog":       {Fields: "sessionId dialogId accept promptText", Required: "sessionId dialogId accept", Authority: AuthorityHuman},
	"session.downloads":    {Fields: "sessionId", Required: "sessionId", Authority: AuthorityRead},
	"session.pick":         {Fields: "sessionId pageId point ref within revision allowedOrigins requestId", Required: "sessionId", Authority: AuthorityHuman},
	"session.evaluate":     {Fields: "sessionId pageId frame expression world timeoutMs requestId lease", Required: "sessionId expression requestId", Authority: AuthorityRun},
	"session.console":      {Fields: "sessionId pageId cursor limit", Required: "sessionId", Authority: AuthorityRead},
	"session.network":      {Fields: "sessionId pageId cursor limit", Required: "sessionId", Authority: AuthorityRead},
	"session.attach":       {Fields: "sessionId requestId", Required: "sessionId requestId", Authority: AuthorityAdmin},
	"session.detach":       {Fields: "sessionId", Required: "sessionId", Authority: AuthorityAdmin},
	"profile.open":         {Fields: "profileId url requestId lease", Required: "profileId url requestId", Authority: AuthorityRun},
	"attention.list":       {Fields: "cursor limit", Authority: AuthorityRead},
	"outcome.reconcile":    {Fields: "kind id sessionId members outcome reason expectedRevision requestId", Required: "kind outcome reason requestId", Authority: AuthorityHuman},
	"proxy.list":           {Fields: "cursor limit", Authority: AuthorityRead},
	"proxy.check":          {Fields: "proxyId", Required: "proxyId", Authority: AuthorityRun},
	"proxy.create":         {Fields: "input requestId", Required: "input requestId", Authority: AuthorityAdmin},
	"proxy.update":         {Fields: "proxyId input", Required: "proxyId input", Authority: AuthorityAdmin},
	"proxy.delete":         {Fields: "proxyId", Required: "proxyId", Authority: AuthorityAdmin},
	"proxy.paste":          {Fields: "input requestId", Required: "input requestId", Authority: AuthorityAdmin},
	"proxy.rotate":         {Fields: "proxyId input requestId", Required: "proxyId requestId", Authority: AuthorityAdmin},
	"proxy.acceptCountry":  {Fields: "proxyId input", Required: "proxyId input", Authority: AuthorityHuman},
	"group.create":         {Fields: "input", Required: "input", Authority: AuthorityAdmin},
	"group.update":         {Fields: "groupId input", Required: "groupId input", Authority: AuthorityAdmin},
	"group.delete":         {Fields: "groupId", Required: "groupId", Authority: AuthorityAdmin},
	"profile.bulk":         {Fields: "input requestId", Required: "input requestId", Authority: AuthorityAdmin},
	"bulk.get":             {Fields: "operationId", Required: "operationId", Authority: AuthorityRead},
	"template.create":      {Fields: "input", Required: "input", Authority: AuthorityAdmin},
	"template.update":      {Fields: "templateId input", Required: "templateId input", Authority: AuthorityAdmin},
	"template.delete":      {Fields: "templateId", Required: "templateId", Authority: AuthorityAdmin},
	"template.instantiate": {Fields: "templateId input requestId", Required: "templateId input requestId", Authority: AuthorityAdmin},
	"profile.trash":        {Fields: "profileId", Required: "profileId", Authority: AuthorityAdmin},
	"profile.restore":      {Fields: "profileId", Required: "profileId", Authority: AuthorityAdmin},
	"profile.purge":        {Fields: "profileId requestId", Required: "profileId requestId", Authority: AuthorityAdmin},
	"task.delete":          {Fields: "taskId", Required: "taskId", Authority: AuthorityAdmin},
	"run.delete":           {Fields: "runId", Required: "runId", Authority: AuthorityAdmin},
	"run.unaccept":         {Fields: "runId", Required: "runId", Authority: AuthorityHuman},
	"checkpoint.delete":    {Fields: "checkpointId", Required: "checkpointId", Authority: AuthorityAdmin},
	"artifact.delete":      {Fields: "artifactId", Required: "artifactId", Authority: AuthorityAdmin},
	"cookie.export":        {Fields: "profileId format", Required: "profileId format", Authority: AuthorityAdmin},
	"cookie.import":        {Fields: "profileId input requestId", Required: "profileId input requestId", Authority: AuthorityAdmin},
	"profile.importCsv":    {Fields: "input requestId", Required: "input requestId", Authority: AuthorityAdmin},
	"profile.identity":     {Fields: "profileId", Required: "profileId", Authority: AuthorityRead},
}

// CommandAccepts reports whether the command type accepts the named field.
func CommandAccepts(kind, field string) bool {
	spec, ok := commandSpecs[kind]
	return ok && strings.Contains(" "+spec.Fields+" ", " "+field+" ")
}

// CommandAuthority fails closed for unknown commands.
func CommandAuthority(kind string) Authority { return commandSpecs[kind].Authority }

func CommandSpecs() map[string]CommandSpec {
	specs := make(map[string]CommandSpec, len(commandSpecs))
	for kind, spec := range commandSpecs {
		specs[kind] = spec
	}
	return specs
}

func ArtifactAuthority(kind string) Authority {
	switch kind {
	case "screenshot", "recording", "json", "csv", "markdown", "run-result", "download", "observation":
		return AuthorityRead
	case "checkpoint", "cookie-export", "cookie-rollback", "portable-archive":
		return AuthorityAdmin
	default:
		return ""
	}
}

var actionFields = map[string]string{
	"navigate": "url", "click": "ref selector frames shadow revision", "fill": "ref selector frames shadow revision text", "type": "ref selector frames shadow revision text", "press": "key", "scroll": "x y",
	"back": "", "forward": "", "reload": "", "newPage": "url", "switchPage": "pageId", "closePage": "pageId", "pointer": "x y button", "upload": "ref selector frames shadow revision fileId",
	"wait": "condition timeoutMs", "hover": "ref selector frames shadow revision", "select": "ref selector frames shadow revision values labels", "dialog": "policy",
}

func taggedFields(data []byte, kind, fields string, known bool, required string) error {
	if !known {
		return fmt.Errorf("unsupported type %q", kind)
	}
	var values map[string]json.RawMessage
	if err := json.Unmarshal(data, &values); err != nil {
		return err
	}
	names := " type " + fields + " "
	for key, value := range values {
		if !strings.Contains(names, " "+key+" ") {
			return fmt.Errorf("field %q is not valid for %s", key, kind)
		}
		if bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
			return fmt.Errorf("field %q cannot be null", key)
		}
	}
	for _, key := range strings.Fields(required) {
		value, ok := values[key]
		if !ok || key != "text" && bytes.Equal(value, []byte(`""`)) {
			return fmt.Errorf("field %q is required", key)
		}
	}
	return nil
}
func (c *Command) UnmarshalJSON(data []byte) error {
	type wire Command
	var value wire
	if err := DecodeStrict(bytes.NewReader(data), &value); err != nil {
		return err
	}
	spec, known := commandSpecs[value.Type]
	if err := taggedFields(data, value.Type, spec.Fields+" omitState", known, spec.Required); err != nil {
		return err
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
	var fields map[string]json.RawMessage
	_ = json.Unmarshal(data, &fields)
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
func (a *BrowserAction) UnmarshalJSON(data []byte) error {
	type wire BrowserAction
	var value wire
	if err := DecodeStrict(bytes.NewReader(data), &value); err != nil {
		return err
	}
	required := map[string]string{"navigate": "url", "fill": "text", "type": "text", "press": "key", "scroll": "y", "switchPage": "pageId", "closePage": "pageId", "pointer": "x y", "upload": "fileId", "wait": "condition timeoutMs", "dialog": "policy"}[value.Type]
	fields, known := actionFields[value.Type]
	if err := taggedFields(data, value.Type, fields, known, required); err != nil {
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
	if c.Type == "session.act" && c.Action != nil && c.Action.Type == "dialog" {
		return c.Action.Policy != DialogAttention
	}
	if c.Type == "session.batch" {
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
	return CommandAuthority(c.Type)
}

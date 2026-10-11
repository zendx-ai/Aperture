package domain

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
)

// Scope is the least token authority that may send a command. An unknown or
// unlisted command requires admin.
type Scope string

const (
	ScopeRead  Scope = "read"
	ScopeRun   Scope = "run"
	ScopeAdmin Scope = "admin"
)

// CommandSpec is the whole wire contract for one command: the fields it
// accepts, the fields it requires and the token scope that may send it. The
// wire contract is a tagged union: a field valid for one command must not be
// silently ignored by another. Adapters and direct Workspace calls share it.
type CommandSpec struct {
	Fields   string
	Required string
	Scope    Scope
}

var commandSpecs = map[string]CommandSpec{
	"collection.records":   {Fields: "collectionId input", Required: "collectionId", Scope: ScopeRead},
	"operation.list":       {Fields: "input", Scope: ScopeRead},
	"session.bind":         {Fields: "sessionId lease input requestId", Required: "sessionId input requestId", Scope: ScopeRun},
	"session.start":        {Fields: "profileId display headless inputMode", Required: "profileId", Scope: ScopeRun},
	"session.quick":        {Fields: "url engine display headless inputMode", Required: "", Scope: ScopeRun},
	"session.show":         {Fields: "sessionId", Required: "sessionId", Scope: ScopeAdmin},
	"session.reopen":       {Fields: "sessionId display", Required: "sessionId display", Scope: ScopeAdmin},
	"session.stop":         {Fields: "sessionId lease", Required: "sessionId", Scope: ScopeRun},
	"session.acquire":      {Fields: "sessionId owner inputMode", Required: "sessionId owner", Scope: ScopeRun},
	"session.pacing":       {Fields: "sessionId inputMode lease", Required: "sessionId inputMode", Scope: ScopeRun},
	"session.takeover":     {Fields: "sessionId", Required: "sessionId", Scope: ScopeAdmin},
	"session.resume":       {Fields: "sessionId", Required: "sessionId", Scope: ScopeAdmin},
	"session.release":      {Fields: "sessionId lease", Required: "sessionId", Scope: ScopeRun},
	"session.attention":    {Fields: "sessionId reason lease", Required: "sessionId reason", Scope: ScopeRun},
	"session.observe":      {Fields: "sessionId pageId", Required: "sessionId", Scope: ScopeRead},
	"session.act":          {Fields: "sessionId action lease requestId", Required: "sessionId action", Scope: ScopeRun},
	"session.extract":      {Fields: "sessionId input lease", Required: "sessionId input", Scope: ScopeRun},
	"session.screenshot":   {Fields: "sessionId", Required: "sessionId", Scope: ScopeRun},
	"session.record":       {Fields: "sessionId enabled", Required: "sessionId enabled", Scope: ScopeRun},
	"profile.enginePolicy": {Fields: "profileId input requestId", Required: "profileId input requestId", Scope: ScopeAdmin},
	"profile.keep":         {Fields: "profileId name requestId", Required: "profileId name requestId", Scope: ScopeAdmin},
	"profile.create":       {Fields: "input", Required: "input", Scope: ScopeAdmin},
	"profile.update":       {Fields: "profileId input", Required: "profileId input", Scope: ScopeAdmin},
	"profile.duplicate":    {Fields: "profileId", Required: "profileId", Scope: ScopeAdmin},
	"profile.delete":       {Fields: "profileId", Required: "profileId", Scope: ScopeAdmin},
	"proposal.create":      {Fields: "sessionId title action verification lease requestId", Required: "sessionId title action verification", Scope: ScopeRun},
	"proposal.approve":     {Fields: "proposalId", Required: "proposalId", Scope: ScopeAdmin},
	"proposal.reject":      {Fields: "proposalId", Required: "proposalId", Scope: ScopeAdmin},
	"proposal.verify":      {Fields: "proposalId", Required: "proposalId", Scope: ScopeRun},
	"collection.export":    {Fields: "collectionId format", Required: "collectionId format", Scope: ScopeRun},
	"collection.delete":    {Fields: "collectionId", Required: "collectionId", Scope: ScopeAdmin},
	"checkpoint.create":    {Fields: "profileId", Required: "profileId", Scope: ScopeAdmin},
	"checkpoint.restore":   {Fields: "checkpointId name", Required: "checkpointId", Scope: ScopeAdmin},
	"settings.update":      {Fields: "input", Required: "input", Scope: ScopeAdmin},
	"task.defaults":        {Fields: "", Required: "", Scope: ScopeRead},
	"task.list":            {Fields: "input", Required: "", Scope: ScopeRead},
	"task.get":             {Fields: "taskId", Required: "taskId", Scope: ScopeRead},
	"task.save":            {Fields: "input requestId", Required: "input requestId", Scope: ScopeAdmin},
	"task.archive":         {Fields: "taskId input requestId", Required: "taskId input requestId", Scope: ScopeAdmin},
	"task.preview":         {Fields: "taskId sessionId lease input", Required: "sessionId", Scope: ScopeRun},
	"run.start":            {Fields: "taskId input requestId", Required: "taskId requestId", Scope: ScopeRun},
	"run.repeat":           {Fields: "runId requestId", Required: "runId requestId", Scope: ScopeRun},
	"run.get":              {Fields: "runId", Required: "runId", Scope: ScopeRead},
	"run.list":             {Fields: "input", Required: "", Scope: ScopeRead},
	"run.records":          {Fields: "runId input", Required: "runId", Scope: ScopeRead},
	"run.events":           {Fields: "runId input", Required: "runId", Scope: ScopeRead},
	"run.compare":          {Fields: "runId input", Required: "runId", Scope: ScopeRead},
	"run.pause":            {Fields: "runId requestId", Required: "runId requestId", Scope: ScopeRun},
	"run.cancel":           {Fields: "runId requestId", Required: "runId requestId", Scope: ScopeRun},
	"run.resume":           {Fields: "runId input requestId", Required: "runId input requestId", Scope: ScopeRun},
	"run.accept":           {Fields: "runId input requestId", Required: "runId input requestId", Scope: ScopeRun},
	"run.export":           {Fields: "runId format requestId", Required: "runId format requestId", Scope: ScopeRun},
}

// CommandAccepts reports whether the command type accepts the named field.
func CommandAccepts(kind, field string) bool {
	spec, ok := commandSpecs[kind]
	return ok && strings.Contains(" "+spec.Fields+" ", " "+field+" ")
}

// CommandScope returns the token scope that may send the command type.
func CommandScope(kind string) Scope {
	if spec, ok := commandSpecs[kind]; ok && spec.Scope != "" {
		return spec.Scope
	}
	return ScopeAdmin
}

var actionFields = map[string]string{
	"navigate": "url", "click": "ref selector revision", "fill": "ref selector revision text", "type": "ref selector revision text", "press": "key", "scroll": "x y",
	"back": "", "forward": "", "reload": "", "newPage": "url", "switchPage": "pageId", "closePage": "pageId", "pointer": "x y button", "upload": "ref selector revision fileId",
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
	if err := taggedFields(data, value.Type, spec.Fields, known, spec.Required); err != nil {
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
	*c = Command(value)
	_, c.NameProvided = fields["name"]
	return nil
}
func (c Command) MarshalJSON() ([]byte, error) {
	type wire Command
	if !c.NameProvided {
		return json.Marshal(wire(c))
	}
	return json.Marshal(struct {
		wire
		Name string `json:"name"`
	}{wire(c), c.Name})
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
	required := map[string]string{"navigate": "url", "fill": "text", "type": "text", "press": "key", "scroll": "y", "switchPage": "pageId", "closePage": "pageId", "pointer": "x y", "upload": "fileId"}[value.Type]
	fields, known := actionFields[value.Type]
	if err := taggedFields(data, value.Type, fields, known, required); err != nil {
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

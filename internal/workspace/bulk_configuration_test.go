package workspace_test

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"aperture/internal/domain"
	"aperture/internal/workspace"
)

func TestBulkConfigurationRejectsAmbiguityBeforeScheduling(t *testing.T) {
	for _, tc := range []struct{ name, action, params string }{
		{"missing assignment", "assignProxies", `{}`},
		{"conflicting assignment", "assignProxies", `{"proxyId":"%s","proxyIds":[]}`},
		{"duplicate assignment", "assignProxies", `{"proxyIds":["%s"],"proxyIds":[]}`},
		{"wrong case", "assignProxies", `{"proxyIDs":[]}`},
		{"missing group", "setGroup", `{}`},
		{"duplicate group", "setGroup", `{"groupId":null,"groupId":null}`},
		{"conflicting tags", "addTags", `{"tags":["first"],"tags":["second"]}`},
		{"empty display", "start", `{"display":""}`},
		{"empty dialog policy", "start", `{"dialogs":""}`},
		{"empty input mode", "start", `{"inputMode":""}`},
		{"unknown display", "start", `{"display":"unsupported"}`},
		{"empty origins", "start", `{"allowedOrigins":[]}`},
		{"conflicting profile selection", "trash", `{}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w, err := workspace.New(t.TempDir(), newFake())
			if err != nil {
				t.Fatal(err)
			}
			defer w.Close()
			proxy := run(t, w, domain.Command{Type: "proxy.create", RequestID: "proxy", Input: raw(map[string]any{"name": "Private", "line": "http://example.test:8080"})}, human).Data.Proxy
			profile := run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]any{"name": "Profile", "proxyId": proxy.ID})}, human).Data.Profile
			params := strings.ReplaceAll(tc.params, "%s", proxy.ID)
			selection := fmt.Sprintf(`"profileIds":[%q]`, profile.ID)
			if tc.name == "conflicting profile selection" {
				selection = `"profileIds":["other"],` + selection
			}
			input := json.RawMessage(fmt.Sprintf(`{"action":%q,%s,"params":%s}`, tc.action, selection, params))
			result, err := w.Execute(context.Background(), domain.Command{Type: "profile.bulk", RequestID: "ambiguous", Input: input}, human)
			if result.Data.Bulk != nil {
				waitBulkSettled(t, w, result.Data.Bulk.ID)
			}
			if code(err) != "validation_error" || result.Data.Bulk != nil {
				t.Error("ambiguous bulk settings were scheduled")
			}
			state, err := w.StateFor(context.Background(), human)
			if err != nil {
				t.Fatal(err)
			}
			if len(state.Profiles) != 1 || state.Profiles[0].ProxyID == nil || *state.Profiles[0].ProxyID != proxy.ID || len(state.Profiles[0].Tags) != 0 || len(state.Sessions) != 0 {
				t.Error("invalid input changed a profile or started a session")
			}
		})
	}
}

func TestBulkConfigurationExplicitClearOnlyAffectsSelectedProfile(t *testing.T) {
	w, err := workspace.New(t.TempDir(), newFake())
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	proxy := run(t, w, domain.Command{Type: "proxy.create", RequestID: "connection", Input: raw(map[string]any{"name": "Saved", "line": "http://example.test:8080"})}, human).Data.Proxy
	group := run(t, w, domain.Command{Type: "group.create", Input: raw(map[string]any{"name": "Team"})}, human).Data.Group
	create := func(name string) string {
		return run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]any{"name": name, "groupId": group.ID, "proxyId": proxy.ID})}, human).Data.Profile.ID
	}
	first, other := create("Selected"), create("Other")
	for _, step := range []struct {
		action string
		params any
	}{
		{"assignProxies", map[string]any{"proxyIds": []string{}}},
		{"setGroup", map[string]any{"groupId": nil}},
	} {
		op := run(t, w, domain.Command{Type: "profile.bulk", RequestID: "clear-" + step.action, Input: raw(map[string]any{"action": step.action, "profileIds": []string{first}, "params": step.params})}, human).Data.Bulk
		if finished := waitBulkSettled(t, w, op.ID); finished.Counts.Succeeded != 1 {
			t.Fatalf("%s did not finish", step.action)
		}
	}
	state, err := w.StateFor(context.Background(), human)
	if err != nil {
		t.Fatal(err)
	}
	if len(state.Profiles) != 2 {
		t.Fatal("profile count changed")
	}
	for _, profile := range state.Profiles {
		if profile.ID == first && (profile.ProxyID != nil || profile.GroupID != nil) {
			t.Error("explicit clear did not take effect")
		}
		if profile.ID == other && (profile.ProxyID == nil || *profile.ProxyID != proxy.ID || profile.GroupID == nil || *profile.GroupID != group.ID) {
			t.Error("unselected profile changed")
		}
	}
}

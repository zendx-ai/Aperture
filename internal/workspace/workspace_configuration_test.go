package workspace_test

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"aperture/internal/domain"
	"aperture/internal/workspace"
)

func TestWorkspaceConfigurationRejectsAmbiguousSettings(t *testing.T) {
	for _, input := range []string{
		`{"defaultEngine":"chromium","defaultEngine":"fingerprint"}`,
		`{"maxSessions":2,"maxSessions":3}`,
		`{"inputRules":[{"hostname":"example.test","mode":"instant","Mode":"natural"}]}`,
		`{"inputRules":[{"hostname":"example.test","hostname":"other.test","mode":"instant"}]}`,
		`{"expectedInputRules":[],"expectedInputRules":[],"maxSessions":2}`,
	} {
		t.Run(input, func(t *testing.T) {
			w, err := workspace.New(t.TempDir(), newFake())
			if err != nil {
				t.Fatal(err)
			}
			defer w.Close()
			before, err := w.StateFor(context.Background(), human)
			if err != nil {
				t.Fatal(err)
			}
			_, err = w.Execute(context.Background(), domain.Command{Type: "settings.update", Input: json.RawMessage(input)}, human)
			if code(err) != "validation_error" {
				t.Errorf("accepted ambiguous settings: %v", err)
			}
			after, err := w.StateFor(context.Background(), human)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(before.Settings, after.Settings) {
				t.Fatal("rejected settings changed persisted configuration")
			}
		})
	}
}

func TestWorkspaceConfigurationRejectsAmbiguousProxyAndTemplate(t *testing.T) {
	for _, kind := range []string{"proxy", "template"} {
		inputs := []string{`{"name":"First","name":"Second"}`, `{"Name":"Alias"}`}
		if kind == "proxy" {
			inputs = append(inputs, `{"line":"http://proxy.example.test:8080","Line":"http://other.example.test:8080"}`, `{"changeIPUrl":"https://example.test/rotate"}`)
		} else {
			inputs = append(inputs, `{"settings":{"startURL":"about:blank"}}`, `{"settings":{"viewport":{"width":900,"width":1000,"height":700}}}`)
		}
		for _, input := range inputs {
			t.Run(kind+input, func(t *testing.T) {
				w, err := workspace.New(t.TempDir(), newFake())
				if err != nil {
					t.Fatal(err)
				}
				defer w.Close()
				var id string
				if kind == "proxy" {
					id = run(t, w, domain.Command{Type: "proxy.create", RequestID: "original", Input: raw(map[string]any{"name": "Original", "line": "http://proxy.example.test:8080"})}, human).Data.Proxy.ID
				} else {
					id = run(t, w, domain.Command{Type: "template.create", Input: raw(map[string]any{"name": "Original", "settings": map[string]any{"startUrl": "about:blank"}})}, human).Data.Template.ID
				}
				before, err := w.StateFor(context.Background(), human)
				if err != nil {
					t.Fatal(err)
				}
				for _, action := range []string{"create", "update"} {
					payload := input
					if action == "create" {
						if kind == "proxy" {
							payload = `{"name":"Created","line":"http://proxy.example.test:8080",` + input[1:]
						} else {
							payload = `{"name":"Created","settings":{},` + input[1:]
						}
					}
					command := domain.Command{Type: kind + "." + action, Input: json.RawMessage(payload)}
					if kind == "proxy" {
						if action == "create" {
							command.RequestID = "rejected"
						} else {
							command.ProxyID = id
						}
					} else if action == "update" {
						command.TemplateID = id
					}
					_, err = w.Execute(context.Background(), command, human)
					if code(err) != "validation_error" {
						t.Errorf("%s accepted ambiguous configuration: %v", command.Type, err)
					}
				}
				after, err := w.StateFor(context.Background(), human)
				if err != nil {
					t.Fatal(err)
				}
				if !reflect.DeepEqual(before.Proxies, after.Proxies) || !reflect.DeepEqual(before.Templates, after.Templates) {
					t.Fatal("rejected configuration changed persisted objects")
				}
			})
		}
	}
}

func TestWorkspaceConfigurationCanonicalRoundTrip(t *testing.T) {
	w, err := workspace.New(t.TempDir(), newFake())
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	configured := run(t, w, domain.Command{Type: "settings.update", Input: raw(map[string]any{"maxSessions": 4, "defaultEngine": "chromium", "defaultInteraction": "instant", "echoIpField": "address", "inputRules": []domain.InputRule{{Hostname: "example.test", Mode: "instant"}}})}, human).State.Settings
	updated := run(t, w, domain.Command{Type: "settings.update", Input: raw(map[string]any{"echoIpField": nil, "expectedInputRules": configured.InputRules})}, human).State.Settings
	configured.EchoIPField = "ip"
	if !reflect.DeepEqual(configured, updated) {
		t.Fatalf("canonical settings update lost omitted fields: before=%+v after=%+v", configured, updated)
	}
	proxy := run(t, w, domain.Command{Type: "proxy.create", RequestID: "canonical", Input: raw(map[string]any{"name": "Canonical", "line": "http://proxy.example.test:8080", "changeIpUrl": "https://example.test/rotate", "tags": []string{"keep"}})}, human).Data.Proxy
	patchedProxy := run(t, w, domain.Command{Type: "proxy.update", ProxyID: proxy.ID, Input: raw(map[string]any{"name": "Renamed", "changeIpUrl": nil})}, human).Data.Proxy
	if patchedProxy.Name != "Renamed" || patchedProxy.ChangeIPURLSet || !reflect.DeepEqual(patchedProxy.Tags, proxy.Tags) || patchedProxy.ProxyEndpoint != proxy.ProxyEndpoint {
		t.Fatal("canonical proxy update lost omitted fields or failed to clear setting")
	}
	template := run(t, w, domain.Command{Type: "template.create", Input: raw(map[string]any{"name": "Canonical", "settings": map[string]any{"startUrl": "https://example.test/", "tags": []string{"keep"}}})}, human).Data.Template
	patchedTemplate := run(t, w, domain.Command{Type: "template.update", TemplateID: template.ID, Input: raw(map[string]any{"name": "Renamed", "settings": map[string]any{"tags": []string{}}})}, human).Data.Template
	if patchedTemplate.Name != "Renamed" || len(patchedTemplate.Settings.Tags) != 0 || !reflect.DeepEqual(patchedTemplate.Settings.StartURL, template.Settings.StartURL) {
		t.Fatal("canonical template update lost omitted fields")
	}
}

func TestAmbiguousConfigurationCannotCreateOrReplaceState(t *testing.T) {
	w, err := workspace.New(t.TempDir(), newFake())
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	saved := run(t, w, domain.Command{Type: "template.create", Input: raw(map[string]any{"name": "Saved", "settings": map[string]any{"startUrl": "about:blank"}})}, human).Data.Template
	for _, tc := range []domain.Command{
		{Type: "template.instantiate", RequestID: "count", TemplateID: saved.ID, Input: json.RawMessage(`{"count":1,"count":2}`)},
		{Type: "group.create", Input: json.RawMessage(`{"name":"Work","Name":"Other"}`)},
		{Type: "proxy.paste", RequestID: "paste", Input: json.RawMessage(`{"lines":["http://one.test:8000"],"lines":["http://two.test:8000"]}`)},
		{Type: "retention.update", Input: json.RawMessage(`{"enabled":false,"enabled":true,"operationsDays":30,"runsDays":60,"artifactsDays":30}`)},
		{Type: "profile.enginePolicy", ProfileID: "absent", RequestID: "policy", Input: json.RawMessage(`{"family":"regular","keychain":"system","acknowledged":false,"acknowledged":true}`)},
		{Type: "profile.importCsv", RequestID: "csv", Input: json.RawMessage(`{"fileId":"one","fileId":"two"}`)},
		{Type: "cookie.import", RequestID: "cookies", ProfileID: "absent", Input: json.RawMessage(`{"fileId":"one","format":"json","mode":"merge","mode":"replace"}`)},
	} {
		t.Run(tc.Type, func(t *testing.T) {
			before, err := w.StateFor(context.Background(), human)
			if err != nil {
				t.Fatal(err)
			}
			if _, err = w.Execute(context.Background(), tc, human); code(err) != "validation_error" {
				t.Errorf("expected rejection before lookup or mutation, got code %q", code(err))
			}
			after, err := w.StateFor(context.Background(), human)
			if err != nil {
				t.Fatal(err)
			}
			if len(after.Profiles) != len(before.Profiles) || len(after.Groups) != len(before.Groups) || after.ProxyCount != before.ProxyCount || after.Settings.Retention != before.Settings.Retention {
				t.Error("ambiguous request changed stored state")
			}
		})
	}
}

func TestTaskConfigurationRejectsAmbiguousRowsAndBindings(t *testing.T) {
	w, err := workspace.New(t.TempDir(), newFake())
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	profile := run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]any{"name": "Settings"})}, human).Data.Profile
	config := taskConfig(profile.ID)
	value := "correct"
	config.Source.Bindings = []domain.FieldBinding{{Selector: "#query", Value: domain.ValueRef{Kind: "text", Text: &value}}}
	original := string(raw(map[string]any{"name": "Exact", "config": config}))
	const rows = `"rows":"[data-record]"`
	for _, tc := range []struct{ name, from, replacement string }{
		{"duplicate rows", rows, `"rows":"first","rows":"second"`},
		{"alias rows", rows, `"Rows":"second"`},
		{"locator selector", rows, `"rows":{"selector":"first","selector":"second"}`},
		{"locator alias", rows, `"rows":{"Selector":"second"}`},
		{"nested field", `"selector":"h2"`, `"selector":"h2","selector":"h3"`},
		{"binding value", `"text":"correct"`, `"text":"first","text":"second"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			payload := strings.Replace(original, tc.from, tc.replacement, 1)
			if payload == original || !json.Valid([]byte(payload)) {
				t.Fatal("fixture did not produce its intended variant")
			}
			_, err := w.Execute(context.Background(), domain.Command{Type: "task.save", RequestID: "reject-" + tc.name, Input: json.RawMessage(payload)}, human)
			if code(err) != "validation_error" {
				t.Errorf("ambiguous setting accepted or misclassified: %q", code(err))
			}
		})
	}
	st, err := w.StateFor(context.Background(), human)
	if err != nil || st.TaskCount != 0 {
		t.Fatal("rejected settings created a saved task")
	}
	for _, input := range []string{original, strings.Replace(original, rows, `"rows":{"selector":"[data-record]"}`, 1)} {
		checked := run(t, w, domain.Command{Type: "task.save", RequestID: fmt.Sprintf("save-%d", len(input)), Input: json.RawMessage(input)}, human).Data.Task
		if checked.Config.Collection.Rows != "[data-record]" || *checked.Config.Source.Bindings[0].Value.Text != value {
			t.Fatal("valid locator or binding changed")
		}
	}
}

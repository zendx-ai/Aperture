package workspace_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"

	"aperture/internal/api"
	"aperture/internal/domain"
	"aperture/internal/workspace"
)

type locatorBindingRuntime struct {
	*fakeBrowser
	locator domain.Locator
	value   string
	file    domain.BindingFile
	reads   []domain.BindingTarget
}

func (b *locatorBindingRuntime) ReadBindingTarget(_ context.Context, _ string, target domain.BindingTarget) (domain.BindingValue, error) {
	if !reflect.DeepEqual(domain.Locator{Ref: target.Ref, Selector: target.Selector, Frames: target.Frames, Shadow: target.Shadow}, b.locator) {
		return domain.BindingValue{}, fmt.Errorf("binding read did not address the requested locator: %+v", target)
	}
	b.reads = append(b.reads, target)
	value := domain.BindingValue{Value: b.value, PageID: "page-1", Revision: 1, Kind: "text"}
	if b.file.Name != "" && len(b.actions) > 0 {
		value.Files = []domain.BindingFile{b.file}
	}
	return value, nil
}

func (b *locatorBindingRuntime) Act(ctx context.Context, sid string, action domain.BrowserAction, policies ...domain.InputPolicy) error {
	if !reflect.DeepEqual(domain.Locator{Ref: action.Ref, Selector: action.Selector, Frames: action.Frames, Shadow: action.Shadow}, b.locator) {
		return fmt.Errorf("input did not address the requested locator: %+v", action)
	}
	b.value = action.Text
	return b.fakeBrowser.Act(ctx, sid, action, policies...)
}

func TestSharedLocatorsReachBindingsAndActions(t *testing.T) {
	for _, locator := range []domain.Locator{{Ref: "page-1:frame:1"}, {Selector: "#draft", Frames: []string{"iframe#pay"}, Shadow: "open"}} {
		for _, kind := range []string{"text", "file"} {
			t.Run(fmt.Sprintf("%s/%s%s", kind, locator.Ref, locator.Selector), func(t *testing.T) {
				dir := t.TempDir()
				b := &locatorBindingRuntime{fakeBrowser: newFake(), locator: locator}
				w, err := workspace.New(dir, b)
				if err != nil {
					t.Fatal(err)
				}
				defer w.Close()
				started := run(t, w, domain.Command{Type: "session.quick"}, agent)
				text := "000123 中文 é 👩‍🚀"
				value := domain.ValueRef{Kind: "text", Text: &text}
				if kind == "file" {
					service, err := api.New(w, api.Options{DataDir: dir})
					if err != nil {
						t.Fatal(err)
					}
					defer service.Close()
					server := httptest.NewServer(service.Handler())
					defer server.Close()
					cookie := bootstrapHuman(t, service, server.URL)
					var body bytes.Buffer
					form := multipart.NewWriter(&body)
					part, err := form.CreateFormFile("file", "draft.txt")
					if err != nil {
						t.Fatal(err)
					}
					if _, err = part.Write([]byte(text)); err != nil {
						t.Fatal(err)
					}
					if err = form.Close(); err != nil {
						t.Fatal(err)
					}
					request, err := http.NewRequest(http.MethodPost, server.URL+"/api/uploads", &body)
					if err != nil {
						t.Fatal(err)
					}
					request.AddCookie(cookie)
					request.Header.Set("Content-Type", form.FormDataContentType())
					response, err := http.DefaultClient.Do(request)
					if err != nil {
						t.Fatal(err)
					}
					defer response.Body.Close()
					var uploaded struct {
						FileID string `json:"fileId"`
						Bytes  int64  `json:"bytes"`
						SHA256 string `json:"sha256"`
					}
					if err := json.NewDecoder(response.Body).Decode(&uploaded); err != nil || response.StatusCode != 200 {
						t.Fatalf("upload: status=%d error=%v", response.StatusCode, err)
					}
					value = domain.ValueRef{Kind: "file", FileID: uploaded.FileID, SizeBytes: uploaded.Bytes, Digest: uploaded.SHA256}
					b.file = domain.BindingFile{Name: "draft.txt", Size: uploaded.Bytes, Digest: uploaded.SHA256}
				}
				binding := domain.FieldBinding{Ref: locator.Ref, Selector: locator.Selector, Frames: locator.Frames, Shadow: locator.Shadow, Value: value}
				receipt := run(t, w, domain.Command{Type: "session.bind", SessionID: started.Data.Session.ID, Lease: started.Data.Lease, RequestID: "bind", Input: raw(binding)}, agent).Data.Binding
				if receipt == nil || !receipt.Verified || len(b.reads) != 2 || len(b.actions) != 1 {
					t.Fatalf("exact binding was not verified: %+v reads=%d actions=%d", receipt, len(b.reads), len(b.actions))
				}
				if b.reads[1].PageID != "page-1" || b.reads[1].Revision == nil || *b.reads[1].Revision != 1 || b.actions[0].Revision == nil || *b.actions[0].Revision != 1 {
					t.Fatal("binding lost document identity")
				}
				if kind == "text" {
					run(t, w, domain.Command{Type: "session.act", SessionID: started.Data.Session.ID, Lease: started.Data.Lease, Action: &domain.BrowserAction{Type: "fill", Ref: locator.Ref, Selector: locator.Selector, Frames: locator.Frames, Shadow: locator.Shadow, Text: text}}, agent)
				}
			})
		}
	}
}

func TestTaskAcceptsSharedLocatorsAndRejectsMixedTargets(t *testing.T) {
	w, err := workspace.New(t.TempDir(), newFake())
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	profile := run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]any{"name": "Frame task"})}, human).Data.Profile
	config := detailTaskConfig(profile.ID)
	config.Source.Ready = &domain.PageCondition{Selector: "#ready", Frames: []string{"iframe#pay"}, Shadow: "open", State: "visible"}
	config.Source.AuthAttention = &domain.PageCondition{Selector: "#login", Frames: []string{"iframe#pay"}, Shadow: "open", State: "visible"}
	config.Source.Bindings = []domain.FieldBinding{{Selector: "#query", Frames: []string{"iframe#pay"}, Shadow: "open", Value: domain.ValueRef{Kind: "parameter", Name: "query"}}}
	config.Source.ApplyFilter = &domain.FilterAction{Selector: "#apply", Ready: config.Source.Ready}
	config.Collection.Empty = config.Source.AuthAttention
	config.Collection.Next.Ready = config.Source.Ready
	config.Collection.Detail.Ready = config.Source.AuthAttention
	command := domain.Command{Type: "task.save", RequestID: "locators", Input: raw(map[string]any{"name": "Frame task", "config": config})}
	task := run(t, w, command, human).Data.Task
	if !reflect.DeepEqual(task.Config.Source.Ready, config.Source.Ready) || !reflect.DeepEqual(task.Config.Source.Bindings, config.Source.Bindings) {
		t.Fatal("saved task lost locator")
	}
	for _, invalid := range []string{"condition", "binding"} {
		bad := task.Config
		if invalid == "condition" {
			bad.Source.Ready = &domain.PageCondition{Ref: "ref", Selector: "#both", State: "visible"}
		} else {
			bad.Source.Bindings = []domain.FieldBinding{{Ref: "ref", Selector: "#both", Value: domain.ValueRef{Kind: "parameter", Name: "query"}}}
		}
		if _, err := w.Execute(context.Background(), domain.Command{Type: "task.save", RequestID: "bad-" + invalid, Input: raw(map[string]any{"name": "Invalid", "config": bad})}, human); code(err) != "invalid_request" {
			t.Fatalf("invalid %s locator was not rejected: %v", invalid, err)
		}
	}
}

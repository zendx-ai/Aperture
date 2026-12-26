package browser

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"aperture/internal/domain"
	"github.com/google/uuid"
)

// Real-browser coverage is compiled by implementers and run by the parent.
func TestObservationV2FramesShadowsAndBaselines(t *testing.T) {
	requireNativeChrome(t)
	child := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		marker := "First frame"
		if r.URL.Path == "/second" {
			marker = "Second frame"
		}
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(`<!doctype html><p id="marker">` + marker + `</p><input id="pay"><button id="inside" onclick="document.querySelector('#receipt').textContent='Frame clicked'">Frame Submit</button><p id="receipt"></p>`))
	}))
	defer child.Close()
	childURL := strings.Replace(child.URL, "127.0.0.1", "localhost", 1)
	top := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(`<!doctype html><title>Observation fixture</title><input id="draft"><button id="top" onclick="document.querySelector('#topReceipt').textContent='Top clicked'">Top Submit</button><p id="topReceipt"></p><button id="next" onclick="document.querySelector('#payframe').src='` + childURL + `/second'">Next frame</button><iframe id="payframe" src="` + childURL + `"></iframe><div id="shadow"></div><script>document.querySelector('#shadow').attachShadow({mode:'open'}).innerHTML='<button id="shadowButton" onclick="this.textContent=\'Shadow clicked\'">Shadow Submit</button>'</script>`))
	}))
	defer top.Close()
	root := t.TempDir()
	prepareTestDirectories(t, root)
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	id := uuid.NewString()
	r, _, err := startSession(t, root, ctx, id, domain.Profile{Engine: "chromium", Locale: "en-US", Timezone: "UTC", Viewport: domain.Viewport{Width: 1000, Height: 800}, Interaction: "instant", StartURL: top.URL})
	if err != nil {
		t.Fatal(err)
	}
	options := domain.ObserveOptions{InteractiveOnly: new(true)}
	first, err := r.Observe(ctx, id, "", options)
	if err != nil {
		t.Fatal(err)
	}
	byName := func(ob domain.Observation, name string) domain.ElementReference {
		t.Helper()
		for _, element := range ob.Elements {
			if element.Name == name {
				return element
			}
		}
		t.Fatalf("missing %q: %#v", name, ob)
		return domain.ElementReference{}
	}
	topRef := byName(first, "Top Submit")
	frameRef := byName(first, "Frame Submit")
	shadowRef := byName(first, "Shadow Submit")
	if len(frameRef.Frame.Path) == 0 || frameRef.Frame.Origin != childURL || first.Coverage == nil || first.Coverage.Frames != 2 {
		t.Fatalf("missing frame coverage: %#v", first)
	}
	for _, ref := range []string{frameRef.Ref, shadowRef.Ref} {
		if err = r.Act(ctx, id, domain.BrowserAction{Type: "click", Ref: ref}); err != nil {
			t.Fatal(err)
		}
	}
	frameResult, err := r.Verify(ctx, id, domain.Verification{Selector: "#receipt", Frames: []string{"iframe#payframe"}, Text: "Frame clicked"})
	if err != nil || !frameResult.Confirmed {
		t.Fatalf("frame click: %#v %v", frameResult, err)
	}
	shadowResult, err := r.Verify(ctx, id, domain.Verification{Selector: "#shadowButton", Shadow: "open", Text: "Shadow clicked"})
	if err != nil || !shadowResult.Confirmed {
		t.Fatalf("shadow click: %#v %v", shadowResult, err)
	}
	// Establish a baseline after the click changes, then change one input.
	base, err := r.Observe(ctx, id, "", options)
	if err != nil {
		t.Fatal(err)
	}
	if err = r.Act(ctx, id, domain.BrowserAction{Type: "fill", Selector: "#draft", Text: "One change"}); err != nil {
		t.Fatal(err)
	}
	options.Diff = new(true)
	options.ToFile = new(true)
	changed, err := r.Observe(ctx, id, "", options)
	if err != nil {
		t.Fatal(err)
	}
	if changed.Baseline != "compatible" || changed.BaseID != base.SnapshotID || changed.Diff == nil || len(changed.Diff.Changed) != 1 || len(changed.Diff.Added) != 0 || len(changed.Diff.Removed) != 0 || changed.Diff.Changed[0].Value != "One change" {
		t.Fatalf("wrong diff: %#v", changed)
	}
	if changed.Artifact == nil {
		t.Fatal("diff omitted full-snapshot artifact")
	}
	fullBytes, e := os.ReadFile(filepath.Join(root, "artifacts", changed.Artifact.ID))
	if e != nil {
		t.Fatal(e)
	}
	var full domain.Observation
	if e = json.Unmarshal(fullBytes, &full); e != nil {
		t.Fatal(e)
	}
	if full.Baseline != "compatible" || full.Diff != nil || full.SnapshotID != changed.SnapshotID || len(full.Elements) == 0 {
		t.Fatalf("diff export was not full: %#v", full)
	}

	if err = r.Act(ctx, id, domain.BrowserAction{Type: "fill", Selector: "#pay", Frames: []string{"iframe#payframe"}, Text: "Payment draft"}); err != nil {
		t.Fatal(err)
	}
	binding, err := r.ReadBindingTarget(ctx, id, domain.BindingTarget{Selector: "#pay", Frames: []string{"iframe#payframe"}})
	if err != nil || binding.Value != "Payment draft" {
		t.Fatalf("frame binding: %#v %v", binding, err)
	}
	if err = r.Act(ctx, id, domain.BrowserAction{Type: "click", Selector: "#next"}); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		verified, e := r.Verify(ctx, id, domain.Verification{Selector: "#marker", Frames: []string{"iframe#payframe"}, Text: "Second frame", TimeoutMS: new(100)})
		if e == nil && verified.Confirmed {
			break
		}
		if ctx.Err() != nil {
			t.Fatal(ctx.Err())
		}
		time.Sleep(30 * time.Millisecond)
	}
	if err = r.Act(ctx, id, domain.BrowserAction{Type: "click", Ref: frameRef.Ref}); err == nil {
		t.Fatal("old iframe reference survived navigation")
	}
	if err = r.Act(ctx, id, domain.BrowserAction{Type: "click", Ref: topRef.Ref}); err != nil {
		t.Fatalf("top reference expired with iframe: %v", err)
	}
	after, err := r.Observe(ctx, id, "", options)
	if err != nil {
		t.Fatal(err)
	}
	if after.Diff != nil || len(after.Elements) == 0 {
		t.Fatalf("replacement did not return a full snapshot: %#v", after)
	}
	wire, _ := json.Marshal(after)
	var fields map[string]json.RawMessage
	_ = json.Unmarshal(wire, &fields)
	if string(fields["baseline"]) != `"incompatible"` {
		t.Fatalf("missing explicit incompatible baseline: %s", wire)
	}
}

func TestObservationV2FiltersScopeExportAndAmbiguity(t *testing.T) {
	requireNativeChrome(t)
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(`<!doctype html><title>Filters</title><section id="scope"><p>Scoped words</p><button>Scoped Submit</button><input type="password" value="private-password-value"><textarea autocomplete="current-password">private-textarea-value</textarea></section><p>Outside words</p><button>Outside Submit</button><button>A</button><button>B</button><button>C</button><button>D</button><button>E</button><button>F</button><iframe class="duplicate" srcdoc="<input id='pay'>"></iframe><iframe class="duplicate" srcdoc="<input id='pay'>"></iframe>`))
	}))
	defer site.Close()
	root := t.TempDir()
	prepareTestDirectories(t, root)
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	id := uuid.NewString()
	r, _, err := startSession(t, root, ctx, id, domain.Profile{Engine: "chromium", Locale: "en-US", Timezone: "UTC", Viewport: domain.Viewport{Width: 1000, Height: 800}, Interaction: "instant", StartURL: site.URL})
	if err != nil {
		t.Fatal(err)
	}
	found, err := r.Observe(ctx, id, "", domain.ObserveOptions{Find: "Submit", InteractiveOnly: new(true)})
	if err != nil {
		t.Fatal(err)
	}
	if len(found.Elements) != 2 {
		t.Fatalf("find did not filter: %#v", found.Elements)
	}
	for _, element := range found.Elements {
		if !strings.Contains(element.Name, "Submit") {
			t.Fatalf("nonmatching find element: %#v", element)
		}
	}
	secretSearch, err := r.Observe(ctx, id, "", domain.ObserveOptions{Find: "private-password-value", InteractiveOnly: new(false)})
	if err != nil {
		t.Fatal(err)
	}
	if len(secretSearch.Elements) != 0 {
		t.Fatal("search matched a sensitive value")
	}
	all, err := r.Observe(ctx, id, "", domain.ObserveOptions{InteractiveOnly: new(false)})
	if err != nil {
		t.Fatal(err)
	}
	var scopeRef string
	for _, element := range all.Elements {
		if element.Tag == "section" {
			scopeRef = element.Ref
			break
		}
	}
	if scopeRef == "" {
		t.Fatal("missing scope reference")
	}
	scoped, err := r.Observe(ctx, id, "", domain.ObserveOptions{Scope: &domain.ObservationScope{Ref: scopeRef}, InteractiveOnly: new(true), ToFile: new(true)})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(scoped.Text, "Outside words") || !strings.Contains(scoped.Text, "Scoped words") || scoped.Artifact == nil {
		t.Fatalf("scope missed text or artifact: %#v", scoped)
	}
	data, err := os.ReadFile(filepath.Join(root, "artifacts", scoped.Artifact.ID))
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"private-password-value", "private-textarea-value", "Outside words"} {
		if strings.Contains(string(data), secret) {
			t.Fatalf("export leaked %q", secret)
		}
	}
	var exported domain.Observation
	if err = json.Unmarshal(data, &exported); err != nil {
		t.Fatal(err)
	}
	if exported.SnapshotID != scoped.SnapshotID || exported.Text != scoped.Text || len(exported.Elements) != len(scoped.Elements) {
		t.Fatalf("export is not the bounded filtered snapshot: %#v", exported)
	}
	limited, err := r.Observe(ctx, id, "", domain.ObserveOptions{MaxElements: new(5), InteractiveOnly: new(true)})
	if err != nil {
		t.Fatal(err)
	}
	if len(limited.Elements) != 5 || !limited.Truncated {
		t.Fatalf("wrong cap: %#v", limited)
	}
	err = r.Act(ctx, id, domain.BrowserAction{Type: "fill", Selector: "#pay", Frames: []string{"iframe.duplicate"}, Text: "must not dispatch"})
	coded, ok := err.(interface{ CodeValue() string })
	if !ok || !strings.EqualFold(coded.CodeValue(), "target_ambiguous") {
		t.Fatalf("ambiguous frame: %v", err)
	}
}

func TestObservationRefsSurviveHandleCleanupAndListRefresh(t *testing.T) {
	requireNativeChrome(t)
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(`<!doctype html><main></main><output id="picked"></output>
   <script>
   let revision=0;
   function render(){
    const list=document.querySelector("main");
    list.replaceChildren();
    revision++;
    for(let i=0;i<400;i++){
     const b=document.createElement("button");
     b.textContent="Choice "+revision+" / "+i;
     b.onclick=()=>{document.querySelector("#picked").textContent=b.textContent;render()};
     list.append(b)
    }
   }
   render()
   </script>`))
	}))
	defer origin.Close()
	root := t.TempDir()
	prepareTestDirectories(t, root)
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	const id = "large-observation"
	r, _, err := startSession(t, root, ctx, id, domain.Profile{Engine: "chromium", Locale: "en-US", Timezone: "UTC", Interaction: "instant", Viewport: domain.Viewport{Width: 1200, Height: 800}, StartURL: origin.URL})
	if err != nil {
		t.Fatal(err)
	}
	observe := func(scoped bool) domain.Observation {
		t.Helper()
		opts := domain.ObserveOptions{InteractiveOnly: new(true), MaxElements: new(450)}
		if scoped {
			opts.Scope = &domain.ObservationScope{Selector: "main"}
		}
		result, e := r.Observe(ctx, id, "", opts)
		if e != nil || len(result.Elements) != 400 {
			t.Fatalf("read %d controls: %v", len(result.Elements), e)
		}
		return result
	}
	first := observe(false)
	same := observe(true)
	if first.Elements[10].Ref == "" || same.Elements[10].Ref != first.Elements[10].Ref {
		t.Fatal("scope changed the same node reference")
	}
	click := func(ref string) error { return r.Act(ctx, id, domain.BrowserAction{Type: "click", Ref: ref}) }
	if err := click(first.Elements[10].Ref); err != nil {
		t.Fatal("reference unusable after capture", err)
	}
	second := observe(false)
	if !strings.Contains(second.Text, "Choice 1 / 10") || second.Elements[10].Name != "Choice 2 / 10" || second.Elements[10].Ref == first.Elements[10].Ref {
		t.Fatal("old reference or page data reused after a dynamic list refresh")
	}
	if err := click(first.Elements[10].Ref); err == nil {
		t.Fatal("a replaced control was activated")
	}
	if err := click(second.Elements[10].Ref); err != nil {
		t.Fatal("a current control was evicted", err)
	}
	if choice := observe(false); !strings.Contains(choice.Text, "Choice 2 / 10") {
		t.Fatal("the wrong item was activated")
	}
}

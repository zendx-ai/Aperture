package browser

import (
	"aperture/internal/workspace"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"aperture/internal/domain"
)

func TestWave12RealEvaluationValuesWorldsAndTimeout(t *testing.T) {
	r, id, _, ctx := wave11Session(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `<!doctype html><title>Evaluate fixture</title><script>window.pageOnly=42</script>`)
	}))
	cases := []struct {
		expression, kind, value string
		world                   domain.EvaluationWorld
		truncated               bool
	}{
		{`document.title`, "json", `"Evaluate fixture"`, domain.WorldIsolated, false},
		{`Promise.resolve(7)`, "json", `7`, domain.WorldIsolated, false},
		{`({answer:42})`, "json", `{"answer":42}`, domain.WorldPage, false},
		{`new Promise(resolve => setTimeout(() => resolve(9), 3000))`, "json", `9`, domain.WorldIsolated, false},
		{`undefined`, "undefined", ``, domain.WorldIsolated, false},
		{`-0`, "json", `0`, domain.WorldPage, false},
		{`12345678901234567890n`, "bigint", `"12345678901234567890"`, domain.WorldIsolated, false},
		{`typeof pageOnly`, "json", `"undefined"`, domain.WorldIsolated, false},
		{`pageOnly`, "json", `42`, domain.WorldPage, false},
		{`'x'.repeat(100*1024)`, "json", ``, domain.WorldIsolated, true},
	}
	for _, c := range cases {
		t.Run(c.expression, func(t *testing.T) {
			v, err := r.Evaluate(ctx, id, domain.EvaluateInput{Expression: c.expression, World: c.world, TimeoutMS: 5000})
			if err != nil {
				t.Fatal(err)
			}
			if v.Type != c.kind || v.Truncated != c.truncated || !c.truncated && string(v.Value) != c.value {
				t.Fatalf("value: %#v", v)
			}
			if c.truncated && (v.Bytes != 102402 || len(v.Preview) > 2048 || !strings.HasPrefix(v.Preview, `"xxx`)) {
				t.Fatalf("truncation: %#v", v)
			}
		})
	}
	for _, c := range []struct {
		expression, code string
		timeout          int
	}{{`(()=>{let x={};x.self=x;return x})()`, "serialization_error", 5000}, {`(()=>{throw new Error('fixture failure')})()`, "evaluation_error", 5000}, {`while(true){}`, "browser_timeout", 200}, {`new Promise(resolve=>setTimeout(()=>resolve(99),800))`, "browser_timeout", 200}} {
		started := time.Now()
		_, err := r.Evaluate(ctx, id, domain.EvaluateInput{Expression: c.expression, TimeoutMS: c.timeout})
		var coded interface{ CodeValue() string }
		var dispatched interface{ DispatchedValue() bool }
		if !errors.As(err, &coded) || coded.CodeValue() != c.code || !errors.As(err, &dispatched) || !dispatched.DispatchedValue() {
			t.Fatalf("%s: %v", c.expression, err)
		}
		if time.Since(started) > 3*time.Second {
			t.Fatal("evaluation exceeded adapter deadline")
		}
	}
	v, err := r.Evaluate(ctx, id, domain.EvaluateInput{Expression: `document.title`})
	if err != nil || string(v.Value) != `"Evaluate fixture"` {
		t.Fatalf("session not usable after timeout: %v %#v", err, v)
	}
}

func TestWave12RealFrameEvaluationScope(t *testing.T) {
	outside := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, `<!doctype html><title>Outside</title>`) }))
	defer outside.Close()
	r, id, _, ctx := wave11Session(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprintf(w, `<!doctype html><iframe id="outside" src="%s"></iframe>`, outside.URL)
	}))
	info, err := r.Info(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	origin, err := domain.CanonicalOrigin(info.Pages[0].URL)
	if err != nil {
		t.Fatal(err)
	}
	if err = r.SetRunScope(ctx, id, []string{origin}); err != nil {
		t.Fatal(err)
	}
	_, err = r.Evaluate(ctx, id, domain.EvaluateInput{Frame: []string{"#outside"}, Expression: `document.title`})
	var coded interface{ CodeValue() string }
	var dispatched interface{ DispatchedValue() bool }
	if !errors.As(err, &coded) || coded.CodeValue() != "frame_out_of_scope" || !errors.As(err, &dispatched) || dispatched.DispatchedValue() {
		t.Fatalf("scope: %v", err)
	}
}

func TestWave12RealConsoleAndNetworkRedactionAndLoss(t *testing.T) {
	r, id, _, ctx := wave11Session(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `<!doctype html><script>console.log('token=abc123');fetch('https://x.test/a?key=secret#frag').catch(()=>{})</script>`)
	}), func(in *domain.RuntimeLaunch) { in.ConsoleCapture = true })
	var logs, network domain.DiagnosticPage
	for {
		var err error
		logs, err = r.Console(ctx, id, domain.DiagnosticQuery{Limit: 200})
		if err != nil {
			t.Fatal(err)
		}
		network, err = r.Network(ctx, id, domain.DiagnosticQuery{Limit: 200})
		if err != nil {
			t.Fatal(err)
		}
		if len(logs.Items) > 0 && len(network.Items) > 1 {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal("diagnostic events missing")
		case <-time.After(20 * time.Millisecond):
		}
	}
	for _, entry := range logs.Items {
		if strings.Contains(entry.Text, "abc123") {
			t.Fatalf("console leak: %#v", entry)
		}
	}
	found := false
	for _, entry := range network.Items {
		if entry.URL == "https://x.test/a" {
			found = true
		}
		if strings.Contains(entry.URL, "?") || strings.Contains(entry.URL, "#") {
			t.Fatalf("URL leak: %#v", entry)
		}
	}
	if !found {
		t.Fatalf("request missing: %#v", network)
	}
	_, err := r.Evaluate(ctx, id, domain.EvaluateInput{Expression: `for(let i=0;i<600;i++)console.log('entry '+i)`})
	if err != nil {
		t.Fatal(err)
	}
	// Diagnostics are a live feed. Reading through a cursor while entries
	// are still arriving can legitimately span more than one ring window.
	// Wait for this producer's final entry before counting the retained set.
	settled, stop := context.WithTimeout(ctx, 5*time.Second)
	defer stop()
	query := domain.DiagnosticQuery{Cursor: logs.NextCursor, Limit: 200}
	for {
		batch, e := r.Console(settled, id, query)
		if e != nil {
			t.Fatalf("waiting for the last console entry: %v", e)
		}
		if n := len(batch.Items); n > 0 && batch.Items[n-1].Text == "entry 599" {
			break
		}
		if len(batch.Items) == 0 {
			if e := pauseInput(settled, 10*time.Millisecond); e != nil {
				t.Fatal("final console entry did not arrive")
			}
		}
		query.Cursor = batch.NextCursor
	}
	var items []domain.DiagnosticEntry
	cursor := ""
	var dropped int64
	for {
		page, e := r.Console(ctx, id, domain.DiagnosticQuery{Cursor: cursor, Limit: 200})
		if e != nil {
			t.Fatal(e)
		}
		items = append(items, page.Items...)
		dropped = page.DroppedBefore
		if page.NextCursor == cursor || len(page.Items) == 0 {
			break
		}
		cursor = page.NextCursor
	}
	if len(items) != 500 || dropped == 0 {
		t.Fatalf("ring/loss: %d %d", len(items), dropped)
	}
	for i, item := range items {
		if item.Text != fmt.Sprintf("entry %d", i+100) || i > 0 && item.ID <= items[i-1].ID {
			t.Fatalf("retained console entry %d is missing, repeated or out of order", i)
		}
	}
}

func TestWave12RealNetworkCursorReceivesCompletion(t *testing.T) {
	gate := make(chan struct{})
	var once sync.Once
	defer once.Do(func() { close(gate) })
	r, id, _, ctx := wave11Session(t, http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		if request.URL.Path == "/slow" {
			<-gate
			fmt.Fprint(w, "response payload")
			return
		}
		fmt.Fprint(w, `<!doctype html><title>Slow request</title>`)
	}))
	if _, err := r.Evaluate(ctx, id, domain.EvaluateInput{Expression: `fetch('/slow'); 'started'`}); err != nil {
		t.Fatal(err)
	}
	cursor := ""
	for {
		page, err := r.Network(ctx, id, domain.DiagnosticQuery{Limit: 200})
		if err != nil {
			t.Fatal(err)
		}
		for _, entry := range page.Items {
			if strings.HasSuffix(entry.URL, "/slow") && entry.FinishedAt == "" {
				cursor = page.NextCursor
			}
		}
		if cursor != "" {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal("request start missing")
		case <-time.After(20 * time.Millisecond):
		}
	}
	once.Do(func() { close(gate) })
	for {
		page, err := r.Network(ctx, id, domain.DiagnosticQuery{Cursor: cursor, Limit: 200})
		if err != nil {
			t.Fatal(err)
		}
		for _, entry := range page.Items {
			if strings.HasSuffix(entry.URL, "/slow") && entry.Status == 200 && entry.FinishedAt != "" && entry.Bytes > 0 {
				return
			}
		}
		select {
		case <-ctx.Done():
			t.Fatal("completion absent from continuation")
		case <-time.After(20 * time.Millisecond):
		}
	}
}

func TestWave12RealDiagnosticSessionBudgetAcrossClosedPages(t *testing.T) {
	r, id, _, ctx := wave11Session(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, `<!doctype html><title>Budget</title>`) }), func(in *domain.RuntimeLaunch) { in.ConsoleCapture = true })
	for i := 0; i < 6; i++ {
		if err := r.Act(ctx, id, domain.BrowserAction{Type: "newPage", URL: "about:blank"}); err != nil {
			t.Fatal(err)
		}
		if _, err := r.Evaluate(ctx, id, domain.EvaluateInput{Expression: `for(let i=0;i<600;i++)console.log('x'.repeat(2048))`}); err != nil {
			t.Fatal(err)
		}
		info, err := r.Info(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		if err = r.Act(ctx, id, domain.BrowserAction{Type: "closePage", PageID: *info.ActivePageID}); err != nil {
			t.Fatal(err)
		}
	}
	total := 0
	cursor := ""
	var dropped int64
	for {
		page, err := r.Console(ctx, id, domain.DiagnosticQuery{Cursor: cursor, Limit: 200})
		if err != nil {
			t.Fatal(err)
		}
		for _, entry := range page.Items {
			raw, _ := json.Marshal(entry)
			total += len(raw)
		}
		dropped = page.DroppedBefore
		if len(page.Items) == 0 {
			break
		}
		cursor = page.NextCursor
	}
	if total > 4<<20 || dropped == 0 {
		t.Fatalf("session budget/loss: %d bytes, dropped %d", total, dropped)
	}
}

func TestWave12RealExceptionRedactionAndConsoleWithoutGetters(t *testing.T) {
	r, id, _, ctx := wave11Session(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `<!doctype html><script>window.getterCalls=0;console.log({get token(){window.getterCalls++;return 'getter-secret'}})</script>`)
	}), func(in *domain.RuntimeLaunch) { in.ConsoleCapture = true })
	value, err := r.Evaluate(ctx, id, domain.EvaluateInput{Expression: `getterCalls`, World: domain.WorldPage})
	if err != nil || string(value.Value) != `0` {
		t.Fatalf("console executed a getter: %v %#v", err, value)
	}
	secret := "boundary-sensitive-known-value"
	r.RememberDiagnosticSecrets(id, secret)
	_, err = r.Evaluate(ctx, id, domain.EvaluateInput{Expression: `(()=>{throw new Error('x'.repeat(2040)+'boundary-sensitive-known-value')})()`})
	var coded interface {
		MessageValue() string
		CodeValue() string
	}
	if !errors.As(err, &coded) || coded.CodeValue() != "evaluation_error" || strings.Contains(coded.MessageValue(), "boundary-") || len(coded.MessageValue()) > 2048 {
		t.Fatalf("exception redaction: %v", err)
	}
}

func TestWave12RealWorkspaceEvaluationReceipts(t *testing.T) {
	requireNativeChrome(t)
	outside := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, `<!doctype html><title>Excluded</title>`) }))
	defer outside.Close()
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprintf(w, `<!doctype html><title>Receipts</title><iframe id="excluded" src="%s"></iframe>`, outside.URL)
	}))
	defer site.Close()
	root := t.TempDir()
	runtime := New(root)
	w, err := workspace.New(root, runtime)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	human := domain.Principal{Kind: "human", ID: "local-user"}
	agent := domain.Principal{Kind: "agent", ID: "evaluate-receipts", CredentialID: "test-credential"}
	input, _ := json.Marshal(map[string]any{"name": "Evaluation receipts", "engine": "chromium", "startUrl": site.URL})
	profile, err := w.Execute(ctx, domain.Command{Type: "profile.create", Input: input}, human)
	if err != nil {
		t.Fatal(err)
	}
	origins := []string{site.URL}
	start, err := w.Execute(ctx, domain.Command{Type: "session.start", ProfileID: profile.Data.Profile.ID, Display: domain.DisplayHeadless, AllowedOrigins: &origins}, agent)
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		request, expression, code, status string
		frame                             []string
		timeout                           int
	}{
		{"excluded", `document.title`, "frame_out_of_scope", "failed", []string{"#excluded"}, 5000},
		{"exception", `(()=>{throw new Error('receipt failure')})()`, "evaluation_error", "uncertain", nil, 5000},
		{"cyclic", `(()=>{let x={};x.x=x;return x})()`, "serialization_error", "uncertain", nil, 5000},
		{"timeout", `while(true){}`, "browser_timeout", "uncertain", nil, 200},
	} {
		_, err := w.Execute(ctx, domain.Command{Type: "session.evaluate", SessionID: start.Data.Session.ID, Lease: start.Data.Lease, Frame: test.frame, Expression: test.expression, RequestID: test.request, TimeoutMS: &test.timeout}, agent)
		var problem *workspace.Error
		if !errors.As(err, &problem) || problem.Code != test.code {
			t.Fatalf("%s error: %v", test.request, err)
		}
		state, err := w.State(ctx)
		if err != nil {
			t.Fatal(err)
		}
		found := false
		for _, operation := range state.Operations {
			if operation.ID == problem.OperationID {
				found = true
				if operation.Status != test.status {
					t.Fatalf("%s receipt: %#v", test.request, operation)
				}
			}
		}
		if !found {
			t.Fatal("evaluation receipt missing")
		}
	}
	result, err := w.Execute(ctx, domain.Command{Type: "session.evaluate", SessionID: start.Data.Session.ID, Lease: start.Data.Lease, Expression: `document.title`, RequestID: "after-timeout"}, agent)
	if err != nil || result.Data.Evaluation == nil || string(result.Data.Evaluation.Value) != `"Receipts"` {
		t.Fatalf("usable session: %v %#v", err, result.Data)
	}
}

func TestWave12RealFrameWorldsWithoutConsoleCapture(t *testing.T) {
	outside := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `<!doctype html><title>Other frame</title><input id="field"><script>window.frameOnly=42</script>`)
	}))
	defer outside.Close()
	cross := strings.Replace(outside.URL, "127.0.0.1", "localhost", 1)
	r, id, _, ctx := wave11Session(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprintf(w, `<!doctype html><title>Top</title><iframe id="same" srcdoc="&lt;title&gt;Same frame&lt;/title&gt;&lt;input id='field'&gt;&lt;script&gt;window.frameOnly=42&lt;/script&gt;"></iframe><iframe id="other" src="%s"></iframe>`, cross)
	}))
	s, err := r.get(id)
	if err != nil {
		t.Fatal(err)
	}
	for _, frame := range []string{"#same", "#other"} {
		for _, world := range []domain.EvaluationWorld{domain.WorldIsolated, domain.WorldPage} {
			value, err := r.Evaluate(ctx, id, domain.EvaluateInput{Frame: []string{frame}, World: world, Expression: `typeof frameOnly`})
			if err != nil {
				t.Fatal(err)
			}
			want := `"undefined"`
			if world == domain.WorldPage {
				want = `"number"`
			}
			if string(value.Value) != want {
				t.Fatalf("%s %s: %#v", frame, world, value)
			}
		}
		if err := r.Act(ctx, id, domain.BrowserAction{Type: "fill", Selector: "#field", Frames: []string{frame}, Text: "checked"}); err != nil {
			t.Fatal(err)
		}
		value, err := r.Evaluate(ctx, id, domain.EvaluateInput{Frame: []string{frame}, Expression: `document.querySelector('#field').value`})
		if err != nil || string(value.Value) != `"checked"` {
			t.Fatalf("frame input: %v %#v", err, value)
		}
	}
	if _, err := r.Observe(ctx, id, "", domain.ObserveOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Evaluate(ctx, id, domain.EvaluateInput{World: domain.WorldPage, Expression: `window.stackGetterCalls=0;let e=new Error('probe');Object.defineProperty(e,'stack',{get(){window.stackGetterCalls++;return 'probe'}});console.debug(e);console.log('no Runtime listener');stackGetterCalls`}); err != nil {
		t.Fatal(err)
	}
	disabled, err := r.Console(ctx, id, domain.DiagnosticQuery{})
	if err != nil || disabled.Enabled || len(disabled.Items) != 0 {
		t.Fatalf("console capture default: %v %#v", err, disabled)
	}
	// Verify site isolation was exercised, rather than silently testing two local frames.
	p, _ := s.current("")
	top, err := p.topDocument(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, frame := range []string{"#same", "#other"} {
		el, _, err := p.queryUnique(ctx, top, frame, "")
		if err != nil {
			t.Fatal(err)
		}
		doc, err := p.enterFrame(ctx, top, el, []string{frame})
		_ = el.Release()
		if err != nil {
			t.Fatal(err)
		}
		if (doc.session != top.session) != (frame == "#other") {
			t.Fatalf("frame process coverage: %s session %s top %s", frame, doc.session, top.session)
		}
	}
}

func TestWave12RealPostAwaitLoopTerminationAndCancellation(t *testing.T) {
	r, id, _, ctx := wave11Session(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, `<!doctype html><title>Usable</title>`) }))
	for _, world := range []domain.EvaluationWorld{domain.WorldIsolated, domain.WorldPage} {
		for _, cancelled := range []bool{false, true} {
			evaluation, done := context.WithCancel(ctx)
			var beforeDispatch func() error
			if cancelled {
				beforeDispatch = func() error { time.AfterFunc(150*time.Millisecond, done); return nil }
			}
			started := time.Now()
			_, err := r.Evaluate(evaluation, id, domain.EvaluateInput{World: world, BeforeDispatch: beforeDispatch, Expression: `(async()=>{await Promise.resolve();while(true){}})()`, TimeoutMS: 200})
			done()
			var coded interface{ CodeValue() string }
			want := "browser_timeout"
			if cancelled {
				want = "action_interrupted"
			}
			if !errors.As(err, &coded) || coded.CodeValue() != want || time.Since(started) > 3*time.Second {
				t.Fatalf("bounded termination: %v", err)
			}
			value, err := r.Evaluate(ctx, id, domain.EvaluateInput{Expression: `document.title`})
			if err != nil || string(value.Value) != `"Usable"` {
				t.Fatalf("session wedged: %v %#v", err, value)
			}
		}
	}
}

func TestWave12RealConsoleFloodDoesNotBlockCoordinator(t *testing.T) {
	r, id, _, ctx := wave11Session(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `<!doctype html><title>Flood</title><script>const large='x'.repeat(9*1024*1024);window.flood=setInterval(()=>console.log(large),100)</script>`)
	}), func(in *domain.RuntimeLaunch) { in.ConsoleCapture = true })
	started, err := r.Info(ctx, id)
	if err != nil || len(started.Pages) != 1 {
		t.Fatalf("flood page: %v %#v", err, started)
	}
	// Ensure a large event actually reached the shared reader before timing
	// the second page. Loss must be visible even with no retained entries.
	deadline := time.Now().Add(5 * time.Second)
	for {
		logs, err := r.Console(ctx, id, domain.DiagnosticQuery{Limit: 1})
		if err != nil {
			t.Fatal(err)
		}
		if logs.DroppedBefore != 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("oversized console frames produced no loss indicator")
		}
		time.Sleep(20 * time.Millisecond)
	}
	bounded, done := context.WithTimeout(ctx, 3*time.Second)
	defer done()
	if err := r.Act(bounded, id, domain.BrowserAction{Type: "newPage", URL: started.Pages[0].URL}); err != nil {
		t.Fatalf("console flood blocked target readiness: %v", err)
	}
	info, err := r.Info(bounded, id)
	if err != nil || len(info.Pages) < 2 {
		t.Fatalf("coordinator stalled: %v %#v", err, info)
	}
	page, err := r.Console(ctx, id, domain.DiagnosticQuery{Limit: 200})
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range page.Items {
		if len(entry.Text) > 2048 {
			t.Fatal("oversized console entry")
		}
	}
}

func TestWave12RealDiagnosticDocumentKeysMatchCoordinator(t *testing.T) {
	r, id, _, ctx := wave11Session(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `<!doctype html><title>Document key</title><script>console.log('document-ready')</script>`)
	}), func(in *domain.RuntimeLaunch) { in.ConsoleCapture = true })
	s, err := r.get(id)
	if err != nil {
		t.Fatal(err)
	}
	p, err := s.current("")
	if err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	target := s.targetSessions[p.page.SessionID]
	key := fmt.Sprintf("%s:%d", target.session, target.documentEpoch)
	s.mu.Unlock()
	var documentFound, consoleFound bool
	for !documentFound || !consoleFound {
		network, err := r.Network(ctx, id, domain.DiagnosticQuery{Limit: 200})
		if err != nil {
			t.Fatal(err)
		}
		console, err := r.Console(ctx, id, domain.DiagnosticQuery{Limit: 200})
		if err != nil {
			t.Fatal(err)
		}
		for _, entry := range network.Items {
			if entry.Type == "Document" && entry.PageID == p.id {
				documentFound = true
				if entry.DocKey != key {
					t.Fatalf("navigation document key %s != %s", entry.DocKey, key)
				}
			}
		}
		for _, entry := range console.Items {
			if entry.Text == "document-ready" {
				consoleFound = true
				if entry.DocKey != key {
					t.Fatalf("console document key %s != %s", entry.DocKey, key)
				}
			}
		}
		if err := pauseInput(ctx, 10*time.Millisecond); err != nil {
			t.Fatal("missing diagnostic document evidence")
		}
	}
}

func TestWave12RealGlobalDeclarationsPersistAcrossEvaluation(t *testing.T) {
	r, id, _, ctx := wave11Session(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `<!doctype html><title>Global declarations</title>`)
	}))
	for _, world := range []domain.EvaluationWorld{domain.WorldIsolated, domain.WorldPage} {
		first, err := r.Evaluate(ctx, id, domain.EvaluateInput{World: world, Expression: `let apertureRetained=41;apertureRetained`})
		if err != nil || string(first.Value) != `41` {
			t.Fatalf("first declaration: %v %#v", err, first)
		}
		second, err := r.Evaluate(ctx, id, domain.EvaluateInput{World: world, Expression: `apertureRetained+1`})
		if err != nil || string(second.Value) != `42` {
			t.Fatalf("native lexical declaration did not persist: %v %#v", err, second)
		}
		_, err = r.Evaluate(ctx, id, domain.EvaluateInput{World: world, Expression: `let apertureRetained=99`})
		var coded interface{ CodeValue() string }
		if !errors.As(err, &coded) || coded.CodeValue() != "evaluation_error" {
			t.Fatalf("native lexical redeclaration was accepted: %v", err)
		}
	}
}

func TestWave12RealRuntimeEnabledOnlyForExplicitPageWorld(t *testing.T) {
	r, id, _, ctx := wave11Session(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `<!doctype html><title>Runtime opt-in</title><script>window.pageValue=42</script>`)
	}))
	s, _ := r.get(id)
	listening, stop := s.browser.WithCancel()
	defer stop()
	events := listening.Event()
	runtimeEvents := make(chan string, 1)
	go func() {
		for message := range events {
			if strings.HasPrefix(message.Method, "Runtime.") {
				select {
				case runtimeEvents <- message.Method:
				default:
				}
			}
		}
	}()
	for range 2 {
		value, err := r.Evaluate(ctx, id, domain.EvaluateInput{Expression: `typeof pageValue`})
		if err != nil || string(value.Value) != `"undefined"` {
			t.Fatalf("isolated result: %v %#v", err, value)
		}
	}
	info, err := r.Info(ctx, id)
	if err != nil || info.RuntimeEnabled || info.RuntimeEnabledReason != "" {
		t.Fatalf("isolated evaluation enabled Runtime: %v %+v", err, info)
	}
	select {
	case event := <-runtimeEvents:
		t.Fatalf("isolated session received %s", event)
	case <-time.After(100 * time.Millisecond):
	}
	value, err := r.Evaluate(ctx, id, domain.EvaluateInput{World: domain.WorldPage, Expression: `pageValue`})
	if err != nil || string(value.Value) != `42` {
		t.Fatalf("page result: %v %#v", err, value)
	}
	info, err = r.Info(ctx, id)
	if err != nil || !info.RuntimeEnabled || info.RuntimeEnabledReason != domain.RuntimePageEvaluation {
		t.Fatalf("page opt-in not exposed: %v %+v", err, info)
	}
	if _, err = r.Evaluate(ctx, id, domain.EvaluateInput{Expression: `1`}); err != nil {
		t.Fatal(err)
	}
	info, err = r.Info(ctx, id)
	if err != nil || !info.RuntimeEnabled {
		t.Fatal("Runtime opt-in was not sticky")
	}
	console, err := r.Console(ctx, id, domain.DiagnosticQuery{})
	if err != nil || console.Enabled || len(console.Items) != 0 {
		t.Fatal("page-world use implicitly enabled console capture")
	}
	select {
	case <-runtimeEvents:
	case <-ctx.Done():
		t.Fatal("page world did not enable Runtime events")
	}
}

func TestWave12RealPageCannotBypassPublishedResultCap(t *testing.T) {
	r, id, _, ctx := wave11Session(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `<!doctype html><title>Hostile serializer</title>`)
	}))
	_, err := r.Evaluate(ctx, id, domain.EvaluateInput{World: domain.WorldPage, Expression: `window.TextEncoder=class{encode(){return new Uint8Array(1)}};window.TextDecoder=class{decode(){return '"'+'x'.repeat(100*1024)+'"'}};({answer:42})`})
	var coded interface{ CodeValue() string }
	var dispatched interface{ DispatchedValue() bool }
	if !errors.As(err, &coded) || coded.CodeValue() != "serialization_error" || !errors.As(err, &dispatched) || !dispatched.DispatchedValue() {
		t.Fatalf("page-controlled byte count bypassed the published cap: %v", err)
	}
}

func TestWave12RealDocumentReplacementReportsStaleAfterDispatch(t *testing.T) {
	r, id, _, ctx := wave11Session(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `<!doctype html><title>Original document</title>`)
	}))
	for _, world := range []domain.EvaluationWorld{domain.WorldIsolated, domain.WorldPage} {
		_, err := r.Evaluate(ctx, id, domain.EvaluateInput{World: world, Expression: `new Promise(resolve=>{document.open();document.write('<title>Replacement</title>');document.close();setTimeout(()=>resolve('effect'),100)})`})
		var coded interface{ CodeValue() string }
		var dispatched interface{ DispatchedValue() bool }
		if !errors.As(err, &coded) || coded.CodeValue() != "stale_observation" || !errors.As(err, &dispatched) || !dispatched.DispatchedValue() {
			t.Fatalf("%s replacement returned a settled result: %v", world, err)
		}
	}
}

func TestWave12RealImmediateDocumentOpenReportsStaleAfterDispatch(t *testing.T) {
	r, id, _, ctx := wave11Session(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `<!doctype html><title>Original document</title>`)
	}))
	for _, world := range []domain.EvaluationWorld{domain.WorldIsolated, domain.WorldPage} {
		for _, withBeforeDispatch := range []bool{false, true} {
			var hook func() error
			if withBeforeDispatch {
				hook = func() error { return nil }
			}
			_, err := r.Evaluate(ctx, id, domain.EvaluateInput{
				World:          world,
				BeforeDispatch: hook,
				Expression:     `(()=>{document.open();document.write('<title>Immediate</title>');document.close();return 'effect'})()`,
			})
			var coded interface{ CodeValue() string }
			var dispatched interface{ DispatchedValue() bool }
			if !errors.As(err, &coded) || coded.CodeValue() != "stale_observation" || !errors.As(err, &dispatched) || !dispatched.DispatchedValue() {
				t.Fatalf("%s (beforeDispatch=%t) immediate document.open() returned a settled result: %v", world, withBeforeDispatch, err)
			}
		}
	}
}

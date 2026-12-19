package browser

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"aperture/internal/domain"
)

func TestTargetedApprovalRejectsChangedFrameDraft(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, `<!doctype html><iframe id="child" srcdoc="<input id='amount' value='10'><select id='stage' onchange='parent.document.getElementById(&quot;result&quot;).textContent=this.value'><option>a</option><option>b</option></select>"></iframe><p id=result>unchanged</p>`)
	}))
	t.Cleanup(server.Close)
	ws := newHeadlessTestWorkspace(t)
	_, request := testCommands(t, ws)
	profile := request(domain.Command{Type: "profile.create", Input: json.RawMessage(`{"name":"Draft integrity","interaction":"instant"}`)}).Profile
	sid := request(domain.Command{Type: "session.start", ProfileID: profile.ID}).Session.ID
	for _, actionType := range []string{"select", "hover"} {
		t.Run(actionType, func(t *testing.T) {
			_, request := testCommands(t, ws)
			request(domain.Command{Type: "session.act", SessionID: sid, Action: &domain.BrowserAction{Type: "navigate", URL: server.URL}})
			action := &domain.BrowserAction{Type: actionType, Frames: []string{"#child"}, Selector: "#stage"}
			if actionType == "select" {
				action.Values = new([]string{"b"})
			}
			prop := request(domain.Command{Type: "proposal.create", SessionID: sid, Title: "test", Action: action, Verification: &domain.Verification{Selector: "#result", Text: "b"}}).Proposal
			request(domain.Command{Type: "session.act", SessionID: sid, Action: &domain.BrowserAction{Type: "fill", Frames: []string{"#child"}, Selector: "#amount", Text: "20"}})
			result := request(domain.Command{Type: "proposal.approve", ProposalID: prop.ID}).Proposal
			if result == nil || result.Status != "failed" || result.Error == nil || !strings.Contains(*result.Error, "Draft inputs changed") {
				t.Fatalf("expected changed draft failure before dispatch, got %+v", result)
			}
		})
	}
}

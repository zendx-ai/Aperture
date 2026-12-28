package workspace_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"aperture/internal/domain"
	"aperture/internal/workspace"
)

func TestWebsiteAccountDirectoryLifecycle(t *testing.T) {
	dir := t.TempDir()
	browser := newFake()
	w := openAccountWorkspace(t, dir, browser)
	defer w.Close()
	profile := accountProfile(t, w, "Browser A")
	other := accountProfile(t, w, "Browser B")
	list := accountCommand("list", profile)
	create := accountCommand("save", profile, "platform", " Fixture Portal ", "username", " Tester-A ", "email", " TESTER-A@example.test ")
	lookup := accountCommand("find", "", "platform", "fixture portal", "username", "tester-a")
	items := run(t, w, list, human).Data.Accounts
	if items.ProfileID != profile || items.Items == nil || len(items.Items) != 0 {
		t.Fatalf("empty list: %+v", items)
	}

	running := run(t, w, domain.Command{Type: "session.start", ProfileID: profile, OmitState: true}, human).Data.Session
	before, err := w.State(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	saved := run(t, w, create, human).Data.Accounts
	if len(saved.Items) != 1 {
		t.Fatalf("saved list: %+v", saved)
	}
	first := saved.Items[0]
	if first.ID == "" || first.Revision != 1 || first.Platform != "Fixture Portal" || first.Username != "Tester-A" || first.Email != "TESTER-A@example.test" {
		t.Fatalf("saved label: %+v", first)
	}
	retry := run(t, w, accountCommand("save", profile, "platform", "fixture portal", "username", "tester-a", "email", "tester-a@example.test"), human).Data.Accounts
	if !slices.Equal(retry.Items, saved.Items) {
		t.Fatalf("create retry changed account: %+v", retry.Items)
	}
	partial := run(t, w, accountCommand("save", profile, "platform", "Fixture Portal", "username", "Tester-A", "email", "tester-b@example.test"), human).Data.Accounts
	if len(partial.Items) != 2 || partial.Items[0] != first || partial.Items[1].ID == first.ID {
		t.Fatalf("partial match overwrote another label: %+v", partial)
	}
	run(t, w, accountCommand("save", other, "platform", "Fixture Portal", "username", "Tester-A"), human)
	found := run(t, w, lookup, agent).Data.AccountMatches
	want := []domain.AccountMatch{
		{ProfileID: profile, ProfileName: "Browser A", Platform: "Fixture Portal"},
		{ProfileID: other, ProfileName: "Browser B", Platform: "Fixture Portal"},
	}
	if found.Total != 2 || found.Truncated || !slices.Equal(found.Items, want) {
		t.Fatalf("lookup did not return distinct profiles: %+v", found)
	}
	run(t, w, accountCommand("save", other, "platform", "Fixture Portal", "username", "Tester-B", "email", first.Email), human)
	both := accountCommand("find", "", "platform", " Fixture portal ", "username", " TESTER-a ", "email", " tester-a@example.test ")
	found = run(t, w, both, agent).Data.AccountMatches
	if found.Total != 1 || !slices.Equal(found.Items, want[:1]) {
		t.Fatalf("identifiers matched across entries: %+v", found)
	}
	loose := accountCommand("find", "", "query", " STER-a@EX ")
	found = run(t, w, loose, human).Data.AccountMatches
	if found.Total != 2 {
		t.Fatalf("human substring lookup: %+v", found)
	}
	assertAccountError(t, w, loose, agent, "human_required")

	edited := run(t, w, accountCommand("save", profile, "id", first.ID, "expectedRevision", 1, "platform", first.Platform, "email", first.Email), human).Data.Accounts
	if len(edited.Items) != 2 || edited.Items[0].ID != first.ID || edited.Items[0].Revision != 2 || edited.Items[0].Username != "" {
		t.Fatalf("edit did not advance revision or remove omitted username: %+v", edited.Items)
	}
	assertAccountError(t, w, accountCommand("remove", profile, "id", first.ID, "expectedRevision", 1), human, "account_conflict")
	assertAccountError(t, w, accountCommand("remove", other, "id", first.ID, "expectedRevision", 2), human, "account_not_found")
	remaining := run(t, w, accountCommand("remove", profile, "id", partial.Items[1].ID, "expectedRevision", 1), human).Data.Accounts
	if !slices.Equal(remaining.Items, edited.Items[:1]) {
		t.Fatalf("remove changed an unrelated label: %+v", remaining)
	}
	after, err := w.State(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(browser.launches) != 1 || !slices.EqualFunc(after.Profiles, before.Profiles, func(a, b domain.Profile) bool {
		return a.ID == b.ID && a.UpdatedAt == b.UpdatedAt && a.ProxyID == nil && b.ProxyID == nil
	}) {
		t.Fatal("account metadata changed profiles or launched a browser")
	}
	state, err := json.Marshal(after)
	if err != nil || strings.Contains(string(state), "Tester-A") || strings.Contains(string(state), first.Email) || strings.Contains(string(state), first.Platform) {
		t.Fatal("ordinary state disclosed saved account metadata")
	}

	sub := w.SubscribeEvents("", human, nil)
	defer sub.Close()
	run(t, w, list, human)
	run(t, w, lookup, agent)
	run(t, w, loose, human)
	lookup.OmitState = false
	browser.closed = true
	withState := run(t, w, lookup, agent)
	browser.closed = false
	if withState.State == nil || !slices.ContainsFunc(withState.State.Sessions, func(session domain.Session) bool {
		return session.ID == running.ID && session.Status == "running"
	}) {
		t.Fatal("included state triggered live session reconciliation")
	}
	select {
	case event := <-sub.Events():
		t.Fatalf("account read published an event: %+v", event)
	default:
	}

	run(t, w, domain.Command{Type: "session.stop", SessionID: running.ID, OmitState: true}, human)
	duplicate := run(t, w, domain.Command{Type: "profile.duplicate", ProfileID: profile, OmitState: true}, human).Data.Profile
	if copy := run(t, w, accountCommand("list", duplicate.ID), human).Data.Accounts; len(copy.Items) != 0 {
		t.Fatal("duplicated profile contains account metadata")
	}
	run(t, w, domain.Command{Type: "profile.trash", ProfileID: profile, OmitState: true}, human)
	assertAccountError(t, w, list, human, "profile_trashed")
	assertAccountError(t, w, create, human, "profile_trashed")
	emailOnly := accountCommand("find", "", "platform", first.Platform, "email", first.Email)
	if matches := run(t, w, emailOnly, agent).Data.AccountMatches; matches.Total != 1 || matches.Items[0].ProfileID != other {
		t.Fatalf("lookup included a profile in Trash: %+v", matches)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	w = openAccountWorkspace(t, dir, newFake())
	defer w.Close()
	assertAccountError(t, w, list, human, "profile_trashed")
	run(t, w, domain.Command{Type: "profile.restore", ProfileID: profile, OmitState: true}, human)
	if restored := run(t, w, list, human).Data.Accounts; !slices.Equal(restored.Items, remaining.Items) {
		t.Fatalf("reopened and restored labels: %+v", restored)
	}

	db, err := sql.Open("sqlite", filepath.Join(dir, "workspace.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var doc, sealed string
	if err := db.QueryRow("SELECT data,secret FROM documents WHERE kind='profile-accounts' AND id=?", profile).Scan(&doc, &sealed); err != nil {
		t.Fatal(err)
	}
	if doc != "{}" || sealed == "" || strings.Contains(sealed, first.Email) {
		t.Fatal("account data was not confined to the sealed value")
	}
	run(t, w, domain.Command{Type: "profile.trash", ProfileID: profile, OmitState: true}, human)
	run(t, w, domain.Command{Type: "profile.purge", ProfileID: profile, RequestID: "purge-account-fixture", OmitState: true}, human)
	assertAccountError(t, w, list, human, "profile_not_found")
	var rows int
	if err := db.QueryRow("SELECT count(*) FROM documents WHERE kind='profile-accounts' AND id=?", profile).Scan(&rows); err != nil || rows != 0 {
		t.Fatalf("purge left %d sealed account rows: %v", rows, err)
	}
}

func TestWebsiteAccountDirectoryQuickAndUnreadable(t *testing.T) {
	dir := t.TempDir()
	w := openAccountWorkspace(t, dir, newFake())
	defer w.Close()
	quick := run(t, w, domain.Command{Type: "session.quick", OmitState: true}, human).Data.Session
	create := accountCommand("save", quick.ProfileID, "platform", "Fixture Portal", "username", "Local-Tester")
	assertAccountError(t, w, create, human, "profile_not_saved")
	run(t, w, domain.Command{Type: "profile.keep", ProfileID: quick.ProfileID, Name: "Kept", RequestID: "keep-account-fixture", OmitState: true}, human)
	run(t, w, create, human)
	other := accountProfile(t, w, "Browser B")
	run(t, w, accountCommand("save", other, "platform", "Fixture Portal", "username", "Other-Tester"), human)

	db, err := sql.Open("sqlite", filepath.Join(dir, "workspace.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`UPDATE documents SET secret=(SELECT secret FROM documents WHERE kind='profile-accounts' AND id=?)
		WHERE kind='profile-accounts' AND id=?`, quick.ProfileID, other); err != nil {
		t.Fatal(err)
	}
	assertAccountError(t, w, accountCommand("list", other), human, "account_data_unreadable")
	assertAccountError(t, w, accountCommand("save", other, "platform", "Fixture Portal", "username", "New-Tester"), human, "account_data_unreadable")
	assertAccountError(t, w, accountCommand("find", "", "platform", "Fixture Portal", "username", "Local-Tester"), agent, "account_data_unreadable")
	if _, err := db.Exec("UPDATE documents SET secret=NULL WHERE kind='profile-accounts' AND id=?", other); err != nil {
		t.Fatal(err)
	}
	assertAccountError(t, w, accountCommand("list", other), human, "account_data_unreadable")
}

func TestWebsiteAccountFindLimitAndEmpty(t *testing.T) {
	w := openAccountWorkspace(t, t.TempDir(), newFake())
	defer w.Close()
	find := accountCommand("find", "", "platform", "Fixture Portal", "username", "Local-Tester")
	empty := run(t, w, find, agent).Data.AccountMatches
	if empty.Items == nil || len(empty.Items) != 0 || empty.Total != 0 || empty.Truncated {
		t.Fatalf("unexpected empty lookup: %+v", empty)
	}
	for i := 200; i >= 0; i-- {
		profile := accountProfile(t, w, fmt.Sprintf("Browser %03d", i))
		run(t, w, accountCommand("save", profile, "platform", "Fixture Portal", "username", "Local-Tester"), human)
	}
	matches := run(t, w, find, agent).Data.AccountMatches
	if matches.Total != 201 || !matches.Truncated || len(matches.Items) != 200 {
		t.Fatalf("unexpected lookup bounds: total %d, items %d, truncated %t", matches.Total, len(matches.Items), matches.Truncated)
	}
	for i, match := range matches.Items {
		if match.ProfileName != fmt.Sprintf("Browser %03d", i) {
			t.Fatalf("match %d out of order: %+v", i, match)
		}
	}
}

func TestWebsiteAccountConcurrentCreateAndEdit(t *testing.T) {
	w := openAccountWorkspace(t, t.TempDir(), newFake())
	defer w.Close()
	profile := accountProfile(t, w, "Browser A")
	create := accountCommand("save", profile, "platform", "Fixture Portal", "username", "Original")
	var group sync.WaitGroup
	for range 8 {
		group.Go(func() {
			if result, err := w.Execute(context.Background(), create, human); err != nil || len(result.Data.Accounts.Items) != 1 {
				t.Errorf("concurrent create: %v", err)
			}
		})
	}
	group.Wait()
	list := accountCommand("list", profile)
	first := run(t, w, list, human).Data.Accounts.Items[0]
	errs := make(chan error, 2)
	for _, name := range []string{"Edit-A", "Edit-B"} {
		group.Go(func() {
			_, err := w.Execute(context.Background(), accountCommand("save", profile,
				"id", first.ID, "expectedRevision", first.Revision, "platform", first.Platform, "username", name), human)
			errs <- err
		})
	}
	group.Wait()
	close(errs)
	ok, conflicts := 0, 0
	for err := range errs {
		if err == nil {
			ok++
		} else if code(err) == "account_conflict" {
			conflicts++
		} else {
			t.Fatal(err)
		}
	}
	remaining := run(t, w, list, human).Data.Accounts.Items
	if ok != 1 || conflicts != 1 || len(remaining) != 1 || remaining[0].Revision != 2 {
		t.Fatalf("concurrent edits: %d success, %d conflict, labels %+v", ok, conflicts, remaining)
	}
	if removed := run(t, w, accountCommand("remove", profile, "id", first.ID, "expectedRevision", 2), human).Data.Accounts; removed.Items == nil || len(removed.Items) != 0 {
		t.Fatalf("final removal: %+v", removed)
	}
}

func openAccountWorkspace(t *testing.T, dir string, runtime domain.BrowserRuntime) *workspace.Workspace {
	t.Helper()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	w, err := workspace.New(dir, runtime)
	if err != nil {
		t.Fatal(err)
	}
	return w
}

func accountProfile(t *testing.T, w *workspace.Workspace, name string) string {
	t.Helper()
	return run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]string{"name": name}), OmitState: true}, human).Data.Profile.ID
}

func accountCommand(action, profileID string, fields ...any) domain.Command {
	command := domain.Command{Type: "account." + action, ProfileID: profileID, OmitState: true}
	if len(fields) > 0 {
		input := make(map[string]any, len(fields)/2)
		for i := 0; i < len(fields); i += 2 {
			input[fields[i].(string)] = fields[i+1]
		}
		command.Input = raw(input)
	}
	return command
}

func assertAccountError(t *testing.T, w *workspace.Workspace, command domain.Command, principal domain.Principal, want string) {
	t.Helper()
	if _, err := w.Execute(context.Background(), command, principal); code(err) != want {
		t.Fatalf("%s returned %v, want %s", command.Type, err, want)
	}
}

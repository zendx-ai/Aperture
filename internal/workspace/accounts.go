package workspace

import (
	"cmp"
	"context"
	"slices"
	"strings"

	"aperture/internal/domain"
	"aperture/internal/store"
	"golang.org/x/text/cases"
)

const accountDocument = store.ProfileAccountDocument
const accountMatchLimit = 200

func (w *Workspace) accountCommand(ctx context.Context, c domain.Command) (domain.CommandData, error) {
	input, err := domain.DecodeAccountCommandInput(c)
	if err != nil {
		return domain.CommandData{}, fail("validation_error", err.Error(), 400)
	}

	if c.Type == "account.find" {
		matches, err := w.findAccounts(ctx, input)
		return domain.CommandData{AccountMatches: matches}, err
	}

	// Serialize labels with profile edits and Trash transitions. A live session
	// does not reserve the directory, which is independent of browser state.
	w.lifecycleMu.Lock()
	defer w.lifecycleMu.Unlock()
	if err := ctx.Err(); err != nil {
		return domain.CommandData{}, err
	}
	profile, err := w.profile(c.ProfileID)
	if err != nil {
		return domain.CommandData{}, err
	}
	switch {
	case profile.Purging:
		return domain.CommandData{}, fail("profile_purging", "Profile is being permanently deleted.", 409)
	case profile.TrashedAt != nil:
		return domain.CommandData{}, fail("profile_trashed", "Restore this profile to manage its website accounts.", 409)
	case profile.Disposable:
		return domain.CommandData{}, fail("profile_not_saved", "Keep the Quick session before adding website accounts.", 409)
	}

	items, err := w.readAccountsLocked(c.ProfileID)
	if err != nil {
		return domain.CommandData{}, err
	}
	list := &domain.ProfileAccounts{ProfileID: profile.ID, ExpectedProxyIP: profile.ExpectedProxyIP}
	if profile.ProxyID != nil {
		list.LastVerifiedExit, err = w.store.LastVerifiedExit(ctx, profile.ID, *profile.ProxyID)
		if err != nil {
			return domain.CommandData{}, err
		}
	}
	if c.Type == "account.save" || c.Type == "account.remove" {
		items, err = w.changeAccountsLocked(c.Type, c.ProfileID, items, input)
		if err != nil {
			return domain.CommandData{}, err
		}
	}
	list.Items = items
	return domain.CommandData{Accounts: list}, nil
}

func (w *Workspace) readAccountsLocked(profileID string) ([]domain.WebsiteAccount, error) {
	sealed, found, err := w.store.LookupSecret(accountDocument, profileID)
	if err != nil {
		return nil, err
	}
	if !found {
		return []domain.WebsiteAccount{}, nil
	}
	return w.decodeAccounts(profileID, sealed)
}

func (w *Workspace) decodeAccounts(profileID, sealed string) ([]domain.WebsiteAccount, error) {
	var items []domain.WebsiteAccount
	if sealed == "" || w.unsealWithAD(sealed, accountDocument+":"+profileID, &items) != nil || items == nil {
		return nil, fail("account_data_unreadable", "Saved website accounts could not be read. Restore the workspace data from a backup.", 409)
	}
	return items, nil
}

func (w *Workspace) changeAccountsLocked(kind, profileID string, items []domain.WebsiteAccount, input domain.AccountCommandInput) ([]domain.WebsiteAccount, error) {
	index := -1
	revision := 1
	if input.ID != "" {
		index = slices.IndexFunc(items, func(item domain.WebsiteAccount) bool { return item.ID == input.ID })
		if index == -1 {
			return nil, fail("account_not_found", "Website account no longer exists on this profile.", 404)
		}
		if items[index].Revision != input.ExpectedRevision {
			return nil, fail("account_conflict", "Website account changed elsewhere. Reload the list and try again.", 409)
		}
		revision = items[index].Revision + 1
	}
	if kind == "account.remove" {
		items = slices.Delete(items, index, index+1)
	} else {
		for i, item := range items {
			if i == index || !sameAccountLabel(item, input) {
				continue
			}
			if index == -1 {
				return items, nil
			}
			return nil, fail("account_duplicate", "This website account already exists on this profile.", 409)
		}
		item := domain.WebsiteAccount{
			ID: input.ID, Revision: revision, Platform: input.Platform, Username: input.Username, Email: input.Email,
		}
		if index == -1 {
			item.ID = newID()
			items = append(items, item)
		} else {
			items[index] = item
		}
	}

	if len(items) == 0 {
		return items, w.store.Remove(accountDocument, profileID)
	}
	sealed, err := w.sealWithAD(items, accountDocument+":"+profileID)
	if err != nil {
		return nil, err
	}
	return items, w.store.Set(accountDocument, profileID, struct{}{}, &sealed)
}

func sameAccountLabel(item domain.WebsiteAccount, input domain.AccountCommandInput) bool {
	return strings.EqualFold(item.Platform, input.Platform) &&
		strings.EqualFold(item.Username, input.Username) && strings.EqualFold(item.Email, input.Email)
}

func (w *Workspace) findAccounts(ctx context.Context, input domain.AccountCommandInput) (*domain.AccountMatches, error) {
	matches := &domain.AccountMatches{Items: []domain.AccountMatch{}}
	fold := cases.Fold()
	query := fold.String(input.Query)
	err := w.store.WalkProfileAccounts(ctx, func(profile domain.Profile, sealed string) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if profile.Disposable || profile.TrashedAt != nil || profile.Purging {
			return nil
		}
		items, err := w.decodeAccounts(profile.ID, sealed)
		if err != nil {
			return err
		}
		for _, item := range items {
			match := strings.EqualFold(item.Platform, input.Platform) &&
				(input.Username == "" || strings.EqualFold(item.Username, input.Username)) &&
				(input.Email == "" || strings.EqualFold(item.Email, input.Email))
			if query != "" {
				match = strings.Contains(fold.String(item.Platform), query) ||
					strings.Contains(fold.String(item.Username), query) ||
					strings.Contains(fold.String(item.Email), query)
			}
			if match {
				matches.Items = append(matches.Items, domain.AccountMatch{
					ProfileID: profile.ID, ProfileName: profile.Name, Platform: item.Platform,
				})
				break
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	slices.SortFunc(matches.Items, func(a, b domain.AccountMatch) int {
		if direction := cmp.Compare(a.ProfileName, b.ProfileName); direction != 0 {
			return direction
		}
		return cmp.Compare(a.ProfileID, b.ProfileID)
	})
	matches.Total = len(matches.Items)
	matches.Truncated = matches.Total > accountMatchLimit
	matches.Items = matches.Items[:min(matches.Total, accountMatchLimit)]
	return matches, nil
}

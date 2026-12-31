package workspace

import (
	"bytes"
	"crypto/subtle"
	"encoding/csv"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"aperture/internal/domain"
	"aperture/internal/store"
	"aperture/internal/theme"
	"aperture/internal/uploads"
)

const maxCSVRows = 1000

var allowedCSVColumns = map[string]string{
	"name":     "name",
	"group":    "group",
	"tags":     "tags",
	"starturl": "startUrl",
	"locale":   "locale",
	"timezone": "timezone",
	"proxy":    "proxy",
	"notes":    "notes",
}

func (w *Workspace) importProfilesCSV(c domain.Command, principal domain.Principal) (domain.CommandData, error) {
	var in struct {
		FileID     string `json:"fileId"`
		Duplicates string `json:"duplicates,omitempty"`
	}
	if err := strict(c.Input, &in); err != nil {
		return domain.CommandData{}, err
	}
	if in.FileID == "" {
		return domain.CommandData{}, fail("validation_error", "fileId is required.", 400)
	}
	dupPolicy := in.Duplicates
	if dupPolicy == "" {
		dupPolicy = "error"
	}
	if dupPolicy != "error" && dupPolicy != "create" && dupPolicy != "reuse" {
		return domain.CommandData{}, fail("validation_error", "duplicates must be error, create, or reuse.", 400)
	}

	w.lifecycleMu.Lock()
	defer w.lifecycleMu.Unlock()
	if retry, e := w.taskRetry(c, principal); e != nil {
		return domain.CommandData{}, e
	} else if retry != nil {
		return w.taskRequestResult(*retry)
	}

	rawBytes, err := w.readStagedUploadBytes(in.FileID)
	if err != nil {
		return domain.CommandData{}, err
	}
	defer func() {
		_ = uploads.Consume(filepath.Join(w.dataDir, "uploads"), in.FileID)
	}()

	// Strip optional UTF-8 BOM emitted by spreadsheet exports.
	rawBytes = bytes.TrimPrefix(rawBytes, []byte{0xEF, 0xBB, 0xBF})

	cr := csv.NewReader(bytes.NewReader(rawBytes))
	cr.FieldsPerRecord = -1
	header, err := cr.Read()
	if err != nil {
		return domain.CommandData{}, fail("invalid_file", "CSV header could not be read.", 400)
	}
	colIndex := map[string]int{}
	for idx, rawCol := range header {
		key := strings.ToLower(strings.TrimSpace(rawCol))
		canon, ok := allowedCSVColumns[key]
		if !ok {
			return domain.CommandData{}, fail("validation_error", fmt.Sprintf("Unsupported CSV column %q.", rawCol), 400)
		}
		if _, seen := colIndex[canon]; seen {
			return domain.CommandData{}, fail("validation_error", fmt.Sprintf("Duplicate CSV column %q.", canon), 400)
		}
		colIndex[canon] = idx
	}
	if _, hasName := colIndex["name"]; !hasName {
		return domain.CommandData{}, fail("validation_error", "CSV requires a name column.", 400)
	}

	var rows [][]string
	for {
		rec, readErr := cr.Read()
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			return domain.CommandData{}, fail("invalid_file", "CSV row could not be parsed: "+readErr.Error(), 400)
		}
		if len(rec) != len(header) {
			return domain.CommandData{}, fail("validation_error", fmt.Sprintf("CSV row %d column count does not match header.", len(rows)+1), 400)
		}
		rows = append(rows, rec)
		if len(rows) > maxCSVRows {
			return domain.CommandData{}, fail("validation_error", fmt.Sprintf("CSV import is limited to %d rows.", maxCSVRows), 400)
		}
	}

	var existingProxies []domain.Proxy
	if err := w.store.List("proxy", &existingProxies); err != nil {
		return domain.CommandData{}, err
	}
	type proxyEntry struct {
		proxy  domain.Proxy
		secret domain.ProxySecret
	}
	proxiesByCanonical := map[string][]proxyEntry{}
	proxiesByDupKey := map[string]proxyEntry{}
	for _, px := range existingProxies {
		var sec domain.ProxySecret
		if enc, sErr := w.store.Secret("proxy", px.ID); sErr == nil && enc != "" {
			_ = w.unsealProxySecret(px.ID, enc, &sec)
		}
		entry := proxyEntry{proxy: px, secret: sec}
		canon := px.Canonical()
		proxiesByCanonical[canon] = append(proxiesByCanonical[canon], entry)
		dk := w.dupKeyFor(px.ProxyEndpoint, sec.Username)
		if _, exists := proxiesByDupKey[dk]; !exists {
			proxiesByDupKey[dk] = entry
		}
	}

	var existingGroups []domain.Group
	if err := w.store.List("group", &existingGroups); err != nil {
		return domain.CommandData{}, err
	}
	groupByName := make(map[string]domain.Group, len(existingGroups))
	for _, g := range existingGroups {
		groupByName[strings.ToLower(strings.TrimSpace(g.Name))] = g
	}

	var existingProfiles []domain.Profile
	if err := w.store.List("profile", &existingProfiles); err != nil {
		return domain.CommandData{}, err
	}
	usedSeeds := make(map[int]bool, len(existingProfiles))
	for _, p := range existingProfiles {
		usedSeeds[p.Seed] = true
	}

	settings, _ := w.settings()
	ts := now()

	type pendingProxy struct {
		proxy  domain.Proxy
		sealed string
	}
	var newGroups []domain.Group
	var newProxies []pendingProxy
	var createdProfiles []domain.Profile
	var createdDirs []string
	var outcomes []domain.ItemOutcome
	addedCount := 0
	dupCount := 0

	col := func(row []string, name string) string {
		if idx, ok := colIndex[name]; ok && idx < len(row) {
			return strings.TrimSpace(row[idx])
		}
		return ""
	}

	for i, row := range rows {
		rowKey := col(row, "name")
		if rowKey == "" {
			rowKey = fmt.Sprintf("row-%d", i+1)
		}
		name := col(row, "name")
		if name == "" || domain.UTF16Len(name) > 100 {
			outcomes = append(outcomes, domain.ItemOutcome{
				Index:   i,
				Key:     rowKey,
				Status:  "failed",
				Code:    "validation_error",
				Message: "Profile name must be 1 to 100 characters.",
			})
			continue
		}

		// Parse optional group without mutating shared maps until the whole row succeeds.
		var groupID *string
		var rowNewGroup *domain.Group
		var rowGroupKey string
		if gName := col(row, "group"); gName != "" {
			if domain.UTF16Len(gName) > 60 {
				outcomes = append(outcomes, domain.ItemOutcome{
					Index:   i,
					Key:     rowKey,
					Status:  "failed",
					Code:    "validation_error",
					Message: "Group name must be at most 60 characters.",
				})
				continue
			}
			lk := strings.ToLower(gName)
			if existing, ok := groupByName[lk]; ok {
				gid := existing.ID
				groupID = &gid
			} else {
				g := domain.Group{
					ID:    newID(),
					Name:  gName,
					Color: theme.ProfileDefault(),
					Order: len(existingGroups) + len(newGroups),
				}
				rowGroupKey = lk
				rowNewGroup = &g
				gid := g.ID
				groupID = &gid
			}
		}

		// Parse tags (comma or semicolon separated)
		var tags []string
		if rawTags := col(row, "tags"); rawTags != "" {
			rawTags = strings.ReplaceAll(rawTags, ";", ",")
			var parts []string
			for _, part := range strings.Split(rawTags, ",") {
				if trimmed := strings.TrimSpace(part); trimmed != "" {
					parts = append(parts, trimmed)
				}
			}
			clean, tagErr := normalizeTags(parts)
			if tagErr != nil {
				ce := asError(tagErr)
				outcomes = append(outcomes, domain.ItemOutcome{
					Index:   i,
					Key:     rowKey,
					Status:  "failed",
					Code:    ce.Code,
					Message: ce.Message,
				})
				continue
			}
			tags = clean
		} else {
			tags = []string{}
		}

		locale := col(row, "locale")
		if locale == "" {
			locale = "en-US"
		}
		tz := col(row, "timezone")
		if tz == "" {
			tz = "UTC"
		}
		var canonicalTZ string
		var tzErr error
		if canonicalTZ, tzErr = domain.CanonicalTimezone(tz); tzErr != nil {
			outcomes = append(outcomes, domain.ItemOutcome{
				Index:   i,
				Key:     rowKey,
				Status:  "failed",
				Code:    "invalid_locale",
				Message: "Timezone is invalid.",
			})
			continue
		}
		startURL := col(row, "startUrl")
		if startURL == "" {
			startURL = "about:blank"
		}
		notes := col(row, "notes")

		// Parse optional proxy column before mutating shared lookup maps.
		var rowProxyID *string
		var rowNewProxy *pendingProxy
		var rowProxyEntry *proxyEntry
		var rowProxyCanon, rowProxyDupKey string
		if pxLine := col(row, "proxy"); pxLine != "" {
			ep, user, pass, parseErr := domain.ParseProxyLine(pxLine)
			if parseErr != nil {
				ce := asCodedWorkspaceError(parseErr, "invalid_proxy", 400).(*Error)
				outcomes = append(outcomes, domain.ItemOutcome{
					Index:   i,
					Key:     rowKey,
					Status:  "failed",
					Code:    ce.Code,
					Message: ce.Message,
				})
				continue
			}
			if credErr := validateProxyCredentialPair(ep.Scheme, user, pass); credErr != nil {
				ce := asError(credErr)
				outcomes = append(outcomes, domain.ItemOutcome{
					Index:   i,
					Key:     rowKey,
					Status:  "failed",
					Code:    ce.Code,
					Message: ce.Message,
				})
				continue
			}
			if accErr := settings.DefaultEngine.AcceptsProxy(ep.Scheme, user != "" || pass != ""); accErr != nil {
				outcomes = append(outcomes, domain.ItemOutcome{
					Index:   i,
					Key:     rowKey,
					Status:  "failed",
					Code:    "proxy_unsupported",
					Message: accErr.Error(),
				})
				continue
			}

			canon := ep.Canonical()
			sameEndpoint := proxiesByCanonical[canon]
			dk := w.dupKeyFor(ep, user)
			switch dupPolicy {
			case "error":
				if len(sameEndpoint) > 0 {
					dupCount++
					outcomes = append(outcomes, domain.ItemOutcome{
						Index:       i,
						Key:         rowKey,
						Status:      "failed",
						DuplicateOf: sameEndpoint[0].proxy.ID,
						Code:        "duplicate_proxy",
						Message:     "Proxy matches an existing workspace proxy.",
					})
					continue
				}
			case "reuse":
				if user == "" && pass == "" {
					// Never silently reuse credentials when the CSV row omitted them.
					var unauthed []*proxyEntry
					var hasAuthed bool
					for idx := range sameEndpoint {
						e := sameEndpoint[idx]
						if e.proxy.HasUsername || e.proxy.HasPassword {
							hasAuthed = true
							continue
						}
						unauthed = append(unauthed, &e)
					}
					if len(unauthed) > 1 {
						dupCount++
						outcomes = append(outcomes, domain.ItemOutcome{
							Index:       i,
							Key:         rowKey,
							Status:      "failed",
							DuplicateOf: unauthed[0].proxy.ID,
							Code:        "duplicate_proxy",
							Message:     "Multiple unauthenticated proxies match this endpoint; choose create or assign manually.",
						})
						continue
					}
					if len(unauthed) == 1 {
						pid := unauthed[0].proxy.ID
						rowProxyID = &pid
					} else if hasAuthed {
						dupCount++
						outcomes = append(outcomes, domain.ItemOutcome{
							Index:       i,
							Key:         rowKey,
							Status:      "failed",
							DuplicateOf: sameEndpoint[0].proxy.ID,
							Code:        "duplicate_proxy",
							Message:     "Existing proxy with this endpoint holds saved credentials; supply matching credentials or choose create.",
						})
						continue
					}
				} else if existing, ok := proxiesByDupKey[dk]; ok {
					// Same endpoint and username: verify password matches before reusing so credentials are never silently swapped or reused on mismatch.
					passMatches := len(existing.secret.Password) == len(pass) &&
						subtle.ConstantTimeCompare([]byte(existing.secret.Password), []byte(pass)) == 1
					if !passMatches {
						dupCount++
						outcomes = append(outcomes, domain.ItemOutcome{
							Index:       i,
							Key:         rowKey,
							Status:      "failed",
							DuplicateOf: existing.proxy.ID,
							Code:        "duplicate_proxy",
							Message:     "Existing proxy with this endpoint and username uses different credentials.",
						})
						continue
					}
					pid := existing.proxy.ID
					rowProxyID = &pid
				}
			}

			if rowProxyID == nil {
				px := domain.Proxy{
					ID:            newID(),
					Name:          name + " proxy",
					ProxyEndpoint: ep,
					HasUsername:   user != "",
					HasPassword:   pass != "",
					Tags:          []string{},
					Revision:      1,
					CreatedAt:     ts,
					UpdatedAt:     ts,
				}
				if domain.UTF16Len(px.Name) > 100 {
					px.Name = canon
				}
				sec := domain.ProxySecret{
					V:        2,
					Username: user,
					Password: pass,
					DupKey:   dk,
				}
				sealed, sealErr := w.sealWithAD(sec, "proxy:"+px.ID)
				if sealErr != nil {
					return domain.CommandData{}, sealErr
				}
				rowNewProxy = &pendingProxy{proxy: px, sealed: sealed}
				pid := px.ID
				rowProxyID = &pid
				entry := proxyEntry{proxy: px, secret: sec}
				rowProxyEntry = &entry
				rowProxyCanon = canon
				rowProxyDupKey = dk
			}
		}

		s := seed()
		for usedSeeds[s] {
			s = seed()
		}
		usedSeeds[s] = true

		hwMode := settings.DefaultHardwareMode
		if !settings.DefaultEngine.IsNative() && hwMode == domain.HardwareSameClass {
			hwMode = domain.HardwareNative
		}
		matchTZ := rowProxyID != nil && *rowProxyID != "" && settings.DefaultMatchProxyTimezone
		matchLoc := rowProxyID != nil && *rowProxyID != "" && settings.DefaultMatchProxyLocale
		p := domain.Profile{
			ID:                    newID(),
			Name:                  name,
			Notes:                 notes,
			Tags:                  tags,
			Color:                 theme.ProfileDefault(),
			Engine:                settings.DefaultEngine,
			Locale:                locale,
			Timezone:              canonicalTZ,
			Viewport:              domain.Viewport{Width: 1365, Height: 900},
			Seed:                  s,
			Interaction:           settings.DefaultInteraction,
			HardwareMode:          hwMode,
			BehaviorMode:          settings.DefaultBehaviorMode,
			MatchProxyTimezone:    matchTZ,
			MatchProxyLocale:      matchLoc,
			ProxyID:               rowProxyID,
			GroupID:               groupID,
			IdentitySources:       &domain.IdentityProvenance{Locale: "manual", Timezone: "manual"},
			StartURL:              startURL,
			AllowUnattendedWrites: false,
			CreatedAt:             ts,
			UpdatedAt:             ts,
		}
		if err := validateProfile(p); err != nil {
			ce := asError(err)
			outcomes = append(outcomes, domain.ItemOutcome{
				Index:   i,
				Key:     rowKey,
				Status:  "failed",
				Code:    ce.Code,
				Message: ce.Message,
			})
			continue
		}

		dir := filepath.Join(w.dataDir, "profiles", p.ID)
		if err := os.Mkdir(dir, 0700); err != nil {
			for _, d := range createdDirs {
				_ = os.RemoveAll(d)
			}
			return domain.CommandData{}, err
		}
		createdDirs = append(createdDirs, dir)
		if rowNewGroup != nil {
			groupByName[rowGroupKey] = *rowNewGroup
			newGroups = append(newGroups, *rowNewGroup)
		}
		if rowNewProxy != nil {
			newProxies = append(newProxies, *rowNewProxy)
			if rowProxyEntry != nil {
				proxiesByCanonical[rowProxyCanon] = append(proxiesByCanonical[rowProxyCanon], *rowProxyEntry)
				if _, exists := proxiesByDupKey[rowProxyDupKey]; !exists {
					proxiesByDupKey[rowProxyDupKey] = *rowProxyEntry
				}
			}
		}
		createdProfiles = append(createdProfiles, p)
		addedCount++
		outcomes = append(outcomes, domain.ItemOutcome{
			Index:  i,
			Key:    rowKey,
			Status: "created",
			ID:     p.ID,
		})
	}

	createdIDs := make([]string, len(createdProfiles))
	for i, p := range createdProfiles {
		createdIDs[i] = p.ID
	}

	err = w.store.Transaction(func(tx *store.Tx) error {
		for _, g := range newGroups {
			if e := tx.Set("group", g.ID, g, nil); e != nil {
				return e
			}
		}
		for _, px := range newProxies {
			if e := tx.Set("proxy", px.proxy.ID, px.proxy, &px.sealed); e != nil {
				return e
			}
		}
		for _, p := range createdProfiles {
			if e := tx.Set("profile", p.ID, p, new("")); e != nil {
				return e
			}
		}
		return w.saveTaskRequestLocked(tx, c, principal, taskRequest{
			InstantiatedIDs: createdIDs,
			ImportOutcomes:  outcomes,
			Added:           &addedCount,
			Duplicates:      &dupCount,
		})
	})
	if err != nil {
		for _, d := range createdDirs {
			_ = os.RemoveAll(d)
		}
		return domain.CommandData{}, err
	}

	return domain.CommandData{
		Profiles:       createdProfiles,
		ImportOutcomes: outcomes,
		Added:          &addedCount,
		Duplicates:     &dupCount,
	}, nil
}

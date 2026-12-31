package workspace

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"aperture/internal/domain"
	"aperture/internal/store"
	"aperture/internal/uploads"
)

const maxCookieFileBytes = 20 << 20

func maintenanceDisplayFor(engine domain.EngineKind) domain.DisplayMode {
	if engine.SupportsDisplay(domain.DisplayHeadless) {
		return domain.DisplayHeadless
	}
	modes := engine.DisplayModes()
	if len(modes) > 0 {
		return modes[0]
	}
	return domain.DisplayWindow
}

func (w *Workspace) withMaintenanceSession(ctx context.Context, profileID string, principal domain.Principal, fn func(sessionID string) error) error {
	// Pass an empty display mode so startReserved selects the supported mode from the admitted profile snapshot.
	data, err := w.startScoped(ctx, profileID, principal, "", "rules", nil, "", sessionStartOptions{
		Purpose:      domain.LaunchMaintenance,
		OpenStartURL: false,
	})
	if err != nil {
		return err
	}
	if data.Session == nil {
		return fail("engine_launch_failed", "Maintenance session did not return a session ID.", 500)
	}
	sid := data.Session.ID
	var fnErr error
	func() {
		fnErr = fn(sid)
	}()
	stopCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 20*time.Second)
	defer cancel()
	if _, stopErr := w.stop(stopCtx, sid); stopErr != nil && fnErr == nil {
		return asError(stopErr)
	}
	return fnErr
}

func (w *Workspace) exportCookies(ctx context.Context, profileID, format string, principal domain.Principal) (*domain.CookieExportResult, error) {
	if format != "json" && format != "netscape" && format != "storageState" {
		return nil, fail("validation_error", "Cookie export format must be json, netscape, or storageState.", 400)
	}
	var cookies []domain.Cookie
	var origins []domain.StorageStateOrigin
	if err := w.withMaintenanceSession(ctx, profileID, principal, func(sid string) error {
		read, err := w.runtime.Cookies(ctx, sid)
		if err != nil {
			return asError(err)
		}
		cookies = read
		if format == "storageState" {
			readOrigins, oErr := w.runtime.ExportOriginStorage(ctx, sid, originsFromCookies(read))
			if oErr != nil && !errors.Is(oErr, domain.ErrNotImplemented) {
				return asError(oErr)
			}
			origins = readOrigins
			if origins == nil {
				origins = []domain.StorageStateOrigin{}
			}
		}
		return nil
	}); err != nil {
		return nil, err
	}

	var raw []byte
	var loss *domain.CookieLossCounts
	ext := "json"
	mimeType := "application/json"
	if format == "json" {
		var opaqueCount int
		for _, c := range cookies {
			if c.PartitionKey != nil && c.PartitionKey.Opaque {
				opaqueCount++
			}
		}
		if opaqueCount > 0 {
			loss = &domain.CookieLossCounts{Partition: opaqueCount}
		}
		b, err := json.MarshalIndent(cookies, "", "  ")
		if err != nil {
			return nil, err
		}
		raw = b
	} else if format == "storageState" {
		var opaqueCount int
		for _, c := range cookies {
			if c.PartitionKey != nil && c.PartitionKey.Opaque {
				opaqueCount++
			}
		}
		if opaqueCount > 0 {
			loss = &domain.CookieLossCounts{Partition: opaqueCount}
		}
		b, err := json.MarshalIndent(domain.StorageStateDocument{
			Cookies: cookies,
			Origins: origins,
		}, "", "  ")
		if err != nil {
			return nil, err
		}
		raw = b
	} else {
		ext = "txt"
		mimeType = "text/plain"
		b, l := encodeCookiesNetscape(cookies)
		raw = b
		loss = &l
	}

	staged, err := w.stageArtifact(ctx, maxCookieFileBytes, func(out io.Writer) error {
		_, e := out.Write(raw)
		return e
	})
	if err != nil {
		return nil, err
	}
	defer staged.discard()
	staged.Name = fmt.Sprintf("cookies-%s-%d.%s", profileID[:min(8, len(profileID))], time.Now().Unix(), ext)
	staged.Kind = "cookie-export"
	staged.ProfileID = &profileID
	staged.Owner = &domain.ArtifactOwner{Kind: "profile", ID: profileID}
	staged.MIMEType = mimeType
	staged.CreatedAt = now()

	if err := w.store.Transaction(func(tx *store.Tx) error {
		return staged.commit(tx)
	}); err != nil {
		return nil, err
	}
	staged.committed = true
	return &domain.CookieExportResult{
		Format:   format,
		Artifact: &staged.Artifact,
		Count:    len(cookies),
		Loss:     loss,
	}, nil
}

func (w *Workspace) importCookies(ctx context.Context, c domain.Command, principal domain.Principal) (*domain.CookieImportResult, error) {
	var in struct {
		Format string `json:"format"`
		Mode   string `json:"mode"`
		FileID string `json:"fileId"`
	}
	if err := strict(c.Input, &in); err != nil {
		return nil, err
	}
	if in.Format != "json" && in.Format != "netscape" && in.Format != "storageState" {
		return nil, fail("validation_error", "Cookie import format must be json, netscape, or storageState.", 400)
	}
	if in.Mode != "merge" && in.Mode != "replace" {
		return nil, fail("validation_error", "Cookie import mode must be merge or replace.", 400)
	}
	if in.FileID == "" {
		return nil, fail("validation_error", "fileId is required.", 400)
	}

	pending := taskRequest{ProfileID: c.ProfileID, OutcomeCode: "cookie_import_in_progress"}
	replayErr := func(r *taskRequest) error {
		switch r.OutcomeCode {
		case "cookie_import_in_progress":
			return fail("request_in_progress", "This cookie import request is already running. Wait for it to finish before retrying.", 409)
		case "operation_uncertain":
			return fail("operation_uncertain", "Cookie import outcome is uncertain. Inspect profile cookies before retrying.", 409)
		default:
			return nil
		}
	}
	if c.RequestID != "" {
		w.lifecycleMu.Lock()
		if retry, e := w.taskRetry(c, principal); e != nil {
			w.lifecycleMu.Unlock()
			return nil, e
		} else if retry != nil {
			w.lifecycleMu.Unlock()
			if err := replayErr(retry); err != nil {
				return nil, err
			}
			if retry.CookieImport != nil {
				res := *retry.CookieImport
				return &res, nil
			}
			return nil, fail("operation_uncertain", "Cookie import receipt is incomplete. Inspect profile cookies before retrying.", 409)
		}
		reserveErr := w.store.Transaction(func(tx *store.Tx) error {
			return w.saveTaskRequestLocked(tx, c, principal, pending)
		})
		if reserveErr != nil {
			retry, retryErr := w.taskRetry(c, principal)
			w.lifecycleMu.Unlock()
			if retryErr != nil {
				return nil, retryErr
			}
			if retry != nil {
				if err := replayErr(retry); err != nil {
					return nil, err
				}
				if retry.CookieImport != nil {
					res := *retry.CookieImport
					return &res, nil
				}
			}
			return nil, reserveErr
		}
		w.lifecycleMu.Unlock()
	}
	releaseReservation := func() error {
		if c.RequestID == "" {
			return nil
		}
		err := w.store.Transaction(func(tx *store.Tx) error {
			return tx.RemoveRequest(requestKey(c, principal), w.requestFingerprint(c), pending)
		})
		if err != nil {
			log.Print("cookie import reservation release failed; reservation will recover on restart")
		}
		return err
	}
	markUncertain := func() {
		if c.RequestID == "" {
			return
		}
		if err := w.store.Transaction(func(tx *store.Tx) error {
			return tx.CompleteRequest(requestKey(c, principal), w.requestFingerprint(c), pending, taskRequest{ProfileID: c.ProfileID, OutcomeCode: "operation_uncertain"})
		}); err != nil {
			log.Print("cookie import uncertain marker write failed; reservation will recover on restart")
		}
	}

	raw, err := w.readStagedUploadBytes(in.FileID)
	if err != nil {
		if relErr := releaseReservation(); relErr != nil {
			return nil, fail("storage_error", "Cookie import made no changes, but its request reservation could not be cleared. Restart the workspace before retrying.", 500)
		}
		return nil, err
	}

	var mutated bool
	res, err := w.importCookiesFromBytes(ctx, c.ProfileID, in.Format, in.Mode, raw, principal, &mutated)
	if err != nil {
		if !mutated {
			if relErr := releaseReservation(); relErr != nil {
				return nil, fail("storage_error", "Cookie import made no changes, but its request reservation could not be cleared. Restart the workspace before retrying.", 500)
			}
		} else {
			markUncertain()
		}
		return nil, err
	}
	if c.RequestID != "" {
		if txErr := w.store.Transaction(func(tx *store.Tx) error {
			return tx.CompleteRequest(requestKey(c, principal), w.requestFingerprint(c), pending, taskRequest{CookieImport: res})
		}); txErr != nil {
			if !mutated {
				if relErr := releaseReservation(); relErr != nil {
					return nil, fail("storage_error", "Cookie import made no changes, but its request reservation could not be cleared. Restart the workspace before retrying.", 500)
				}
				return nil, fail("storage_error", "Cookie import made no changes, and its replay receipt could not be saved. Retry the request.", 500)
			}
			markUncertain()
			return nil, fail("operation_uncertain", "Cookie import finished, but its replay receipt could not be saved. Inspect profile cookies before retrying.", 409)
		}
	}
	_ = uploads.Consume(filepath.Join(w.dataDir, "uploads"), in.FileID)
	return res, nil
}

func (w *Workspace) readStagedUploadBytes(fileID string) ([]byte, error) {
	f, release, err := uploads.Open(filepath.Join(w.dataDir, "uploads"), fileID)
	if err != nil {
		return nil, fail("invalid_file", err.Error(), 400)
	}
	defer release()
	raw, err := io.ReadAll(io.LimitReader(f, maxCookieFileBytes+1))
	if err != nil {
		return nil, fail("invalid_file", "The staged upload could not be read.", 400)
	}
	if int64(len(raw)) > maxCookieFileBytes {
		return nil, fail("invalid_file", "Staged upload exceeds 20 MiB.", 400)
	}
	return raw, nil
}

func (w *Workspace) importCookiesFromBytes(ctx context.Context, profileID, format, mode string, raw []byte, principal domain.Principal, mutated *bool) (*domain.CookieImportResult, error) {
	var cookies []domain.Cookie
	var origins []domain.StorageStateOrigin
	var parseOutcomes []domain.ItemOutcome
	var fatalErr error
	if format == "storageState" {
		var doc domain.StorageStateDocument
		doc, parseOutcomes, fatalErr = parseStorageStatePayload(raw)
		cookies = doc.Cookies
		origins = doc.Origins
	} else {
		cookies, parseOutcomes, fatalErr = parseCookiesPayload(format, raw)
	}
	if fatalErr != nil {
		return nil, fatalErr
	}

	result := &domain.CookieImportResult{
		Format: format,
		Mode:   mode,
		Items:  make([]domain.ItemOutcome, 0, len(cookies)+len(parseOutcomes)),
	}

	err := w.withMaintenanceSession(ctx, profileID, principal, func(sid string) error {
		var backupArtifactID string
		var original []domain.Cookie
		if mode == "replace" {
			var readErr error
			original, readErr = w.runtime.Cookies(ctx, sid)
			if readErr != nil {
				return asError(readErr)
			}
			backupBytes, marshalErr := json.MarshalIndent(original, "", "  ")
			if marshalErr != nil {
				return marshalErr
			}
			staged, stageErr := w.stageArtifact(ctx, maxCookieFileBytes, func(out io.Writer) error {
				_, e := out.Write(backupBytes)
				return e
			})
			if stageErr != nil {
				return stageErr
			}
			staged.Name = fmt.Sprintf("cookies-rollback-%s-%d.json", profileID[:min(8, len(profileID))], time.Now().Unix())
			staged.Kind = "cookie-rollback"
			staged.ProfileID = &profileID
			staged.Owner = &domain.ArtifactOwner{Kind: "profile", ID: profileID}
			staged.MIMEType = "application/json"
			staged.CreatedAt = now()
			if txErr := w.store.Transaction(func(tx *store.Tx) error {
				return staged.commit(tx)
			}); txErr != nil {
				staged.discard()
				return txErr
			}
			staged.committed = true
			backupArtifactID = staged.ID
			result.BackupArtifactID = backupArtifactID

			if len(parseOutcomes) > 0 {
				result.Items = append(result.Items, parseOutcomes...)
				for _, p := range parseOutcomes {
					if p.Status == "failed" {
						result.Failed++
					} else {
						result.Skipped++
					}
				}
				return nil
			}
			if mutated != nil {
				*mutated = true
			}
			if clearErr := w.runtime.ClearCookies(ctx, sid); clearErr != nil {
				return asError(clearErr)
			}
		}

		var setOutcomes []domain.ItemOutcome
		if len(cookies) > 0 {
			if mutated != nil {
				*mutated = true
			}
			var setErr error
			setOutcomes, setErr = w.runtime.SetCookies(ctx, sid, cookies)
			if setErr != nil {
				if mode == "replace" {
					if restoreErr := w.restoreOriginalCookies(ctx, sid, original, backupArtifactID); restoreErr != nil {
						return restoreErr
					}
				}
				return asError(setErr)
			}
		}

		allOutcomes := make([]domain.ItemOutcome, 0, len(parseOutcomes)+len(setOutcomes))
		allOutcomes = append(allOutcomes, parseOutcomes...)
		allOutcomes = append(allOutcomes, setOutcomes...)
		if format == "storageState" && len(origins) > 0 {
			storageOutcomes, sErr := w.runtime.ImportOriginStorage(ctx, sid, origins)
			if !errors.Is(sErr, domain.ErrNotImplemented) {
				if mutated != nil {
					*mutated = true
				}
				if sErr != nil {
					allOutcomes = append(allOutcomes, domain.ItemOutcome{
						Index:   len(allOutcomes),
						Key:     "storageState.origins",
						Status:  "failed",
						Code:    asError(sErr).Code,
						Message: asError(sErr).Message,
					})
				} else {
					allOutcomes = append(allOutcomes, storageOutcomes...)
				}
			}
		}
		result.Items = allOutcomes

		hasFailure := false
		for _, it := range allOutcomes {
			switch it.Status {
			case "applied", "succeeded":
				result.Applied++
			case "skipped":
				result.Skipped++
			default:
				result.Failed++
				hasFailure = true
			}
		}

		if mode == "replace" && hasFailure {
			if restoreErr := w.restoreOriginalCookies(ctx, sid, original, backupArtifactID); restoreErr != nil {
				return restoreErr
			}
			result.Applied = 0
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}

func (w *Workspace) restoreOriginalCookies(ctx context.Context, sid string, original []domain.Cookie, backupArtifactID string) error {
	restoreCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
	defer cancel()
	if err := w.runtime.ClearCookies(restoreCtx, sid); err != nil {
		return fail("cookie_restore_failed", "Replacing cookies failed and clearing partial state during rollback failed; recover from backup artifact "+backupArtifactID+".", 500)
	}
	if len(original) == 0 {
		return nil
	}
	outcomes, restoreErr := w.runtime.SetCookies(restoreCtx, sid, original)
	if restoreErr != nil {
		return fail("cookie_restore_failed", "Replacing cookies failed and restoring the original backup failed; recover from backup artifact "+backupArtifactID+".", 500)
	}
	for _, it := range outcomes {
		if it.Status != "applied" && it.Status != "succeeded" {
			return fail("cookie_restore_failed", "Replacing cookies failed and at least one original cookie could not be restored; recover from backup artifact "+backupArtifactID+".", 500)
		}
	}
	return nil
}

func encodeCookiesNetscape(cookies []domain.Cookie) ([]byte, domain.CookieLossCounts) {
	var buf bytes.Buffer
	buf.WriteString("# Netscape HTTP Cookie File\n")
	var loss domain.CookieLossCounts
	for _, c := range cookies {
		if c.SameSite != "" {
			loss.SameSite++
		}
		if c.Priority != "" {
			loss.Priority++
		}
		if c.PartitionKey != nil && c.PartitionKey.TopLevelSite != "" {
			loss.Partition++
		}
		domainField := c.Domain
		if c.HTTPOnly {
			domainField = "#HttpOnly_" + domainField
		}
		subdomains := "FALSE"
		if strings.HasPrefix(c.Domain, ".") {
			subdomains = "TRUE"
		}
		path := c.Path
		if path == "" {
			path = "/"
		}
		secure := "FALSE"
		if c.Secure {
			secure = "TRUE"
		}
		exp := int64(0)
		if c.Expires != nil && *c.Expires > 0 {
			exp = int64(math.Round(*c.Expires))
		}
		fmt.Fprintf(&buf, "%s\t%s\t%s\t%s\t%d\t%s\t%s\n", domainField, subdomains, path, secure, exp, c.Name, c.Value)
	}
	return buf.Bytes(), loss
}

var allowedCookieJSONKeys = map[string]bool{
	"name": true, "value": true, "domain": true, "path": true,
	"expires": true, "httpOnly": true, "secure": true, "sameSite": true,
	"priority": true, "sourceScheme": true, "sourcePort": true, "partitionKey": true,
}

var allowedPartitionKeyJSONKeys = map[string]bool{
	"topLevelSite": true, "hasCrossSiteAncestor": true, "opaque": true,
}

func parseCookiesPayload(format string, raw []byte) ([]domain.Cookie, []domain.ItemOutcome, error) {
	if format == "json" {
		trimmed := bytes.TrimSpace(raw)
		if len(trimmed) == 0 || trimmed[0] != '[' {
			return nil, nil, fail("invalid_file", "Cookie JSON file must be a JSON array.", 400)
		}
		var rawItems []json.RawMessage
		dec := json.NewDecoder(bytes.NewReader(trimmed))
		if err := dec.Decode(&rawItems); err != nil {
			return nil, nil, fail("invalid_file", "Cookie JSON file could not be decoded.", 400)
		}
		var trailing any
		if dec.Decode(&trailing) != io.EOF {
			return nil, nil, fail("invalid_file", "Cookie JSON file contains trailing data after the array.", 400)
		}
		out := make([]domain.Cookie, 0, len(rawItems))
		var bad []domain.ItemOutcome
		for i, itemRaw := range rawItems {
			var obj map[string]json.RawMessage
			if err := json.Unmarshal(itemRaw, &obj); err != nil || obj == nil {
				bad = append(bad, domain.ItemOutcome{
					Index:   i,
					Key:     fmt.Sprintf("cookie#%d", i),
					Status:  "failed",
					Code:    "invalid_cookie",
					Message: "Cookie entry must be a JSON object.",
				})
				continue
			}
			var item domain.Cookie
			itemDec := json.NewDecoder(bytes.NewReader(itemRaw))
			if err := itemDec.Decode(&item); err != nil {
				bad = append(bad, domain.ItemOutcome{
					Index:   i,
					Key:     fmt.Sprintf("cookie#%d", i),
					Status:  "failed",
					Code:    "invalid_cookie",
					Message: "Cookie JSON entry is invalid.",
				})
				continue
			}
			keyLabel := fmt.Sprintf("cookie#%d", i)
			if item.Name != "" || item.Domain != "" {
				p := item.Path
				if p == "" {
					p = "/"
				}
				keyLabel = fmt.Sprintf("%s@%s%s", item.Name, item.Domain, p)
			}
			var unsupported []string
			for k := range obj {
				if !allowedCookieJSONKeys[k] {
					unsupported = append(unsupported, k)
				}
			}
			if rawPK, hasPK := obj["partitionKey"]; hasPK && !bytes.Equal(bytes.TrimSpace(rawPK), []byte("null")) {
				var pkObj map[string]json.RawMessage
				if err := json.Unmarshal(rawPK, &pkObj); err != nil || pkObj == nil {
					unsupported = append(unsupported, "partitionKey")
				} else {
					for pk := range pkObj {
						if !allowedPartitionKeyJSONKeys[pk] {
							unsupported = append(unsupported, "partitionKey."+pk)
						}
					}
				}
			}
			if len(unsupported) > 0 {
				bad = append(bad, domain.ItemOutcome{
					Index:   i,
					Key:     keyLabel,
					Status:  "failed",
					Code:    "unsupported_cookie_attribute",
					Message: "Cookie contains unsupported attributes that would be dropped: " + strings.Join(unsupported, ", "),
				})
				continue
			}
			out = append(out, item)
		}
		return out, bad, nil
	}

	var out []domain.Cookie
	var bad []domain.ItemOutcome
	scanner := bufio.NewScanner(bytes.NewReader(raw))
	scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	lineNo := 0
	for scanner.Scan() {
		lineNo++
		line := strings.TrimRight(scanner.Text(), "\r\n")
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		httpOnly := false
		if strings.HasPrefix(line, "#HttpOnly_") {
			httpOnly = true
			line = strings.TrimPrefix(line, "#HttpOnly_")
		} else if strings.HasPrefix(trimmed, "#") {
			continue
		}
		parts := strings.Split(line, "\t")
		if len(parts) < 7 {
			bad = append(bad, domain.ItemOutcome{
				Index:   lineNo - 1,
				Key:     fmt.Sprintf("line-%d", lineNo),
				Status:  "failed",
				Code:    "invalid_cookie",
				Message: "Expected 7 tab-separated Netscape cookie columns.",
			})
			continue
		}
		expInt, err := strconv.ParseInt(strings.TrimSpace(parts[4]), 10, 64)
		if err != nil {
			bad = append(bad, domain.ItemOutcome{
				Index:   lineNo - 1,
				Key:     fmt.Sprintf("line-%d", lineNo),
				Status:  "failed",
				Code:    "invalid_cookie",
				Message: "Invalid cookie expiration timestamp.",
			})
			continue
		}
		var expPtr *float64
		if expInt > 0 {
			v := float64(expInt)
			expPtr = &v
		}
		dom := strings.TrimSpace(parts[0])
		incSub := strings.TrimSpace(parts[1])
		if strings.EqualFold(incSub, "TRUE") {
			if dom != "" && !strings.HasPrefix(dom, ".") {
				dom = "." + dom
			}
		} else if strings.EqualFold(incSub, "FALSE") {
			dom = strings.TrimPrefix(dom, ".")
		} else {
			bad = append(bad, domain.ItemOutcome{
				Index:   lineNo - 1,
				Key:     fmt.Sprintf("line-%d", lineNo),
				Status:  "failed",
				Code:    "invalid_cookie",
				Message: "Netscape include-subdomains column must be TRUE or FALSE.",
			})
			continue
		}
		out = append(out, domain.Cookie{
			Domain:   dom,
			Path:     parts[2],
			Secure:   strings.EqualFold(strings.TrimSpace(parts[3]), "TRUE"),
			HTTPOnly: httpOnly,
			Expires:  expPtr,
			Name:     parts[5],
			Value:    strings.Join(parts[6:], "\t"),
		})
	}
	if err := scanner.Err(); err != nil {
		return nil, nil, fail("invalid_file", "Cookie file could not be read.", 400)
	}
	return out, bad, nil
}

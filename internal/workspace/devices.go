package workspace

import (
	"context"
	"sort"
	"strings"

	"aperture/internal/domain"
	"aperture/internal/store"
)

func (w *Workspace) listDevices() ([]domain.Device, error) {
	var devices []domain.Device
	if err := w.store.List("device", &devices); err != nil {
		return nil, err
	}
	sort.Slice(devices, func(i, j int) bool { return devices[i].ID < devices[j].ID })
	return devices, nil
}

func (w *Workspace) discoverDevices(ctx context.Context) ([]domain.Device, error) {
	found, err := w.runtime.DiscoverAndroidDevices(ctx)
	if err != nil {
		return nil, fail("adb_unavailable", "adb unavailable: "+err.Error(), 503)
	}
	ts := now()
	if err := w.store.Transaction(func(tx *store.Tx) error {
		var existing []domain.Device
		if err := tx.List("device", &existing); err != nil {
			return err
		}
		byID := map[string]domain.Device{}
		for _, d := range existing {
			d.Status = "disconnected"
			byID[d.ID] = d
		}
		for _, d := range found {
			if prev, ok := byID[d.ID]; ok {
				d.BoundProfileID = prev.BoundProfileID
				d.ProxyMode = prev.ProxyMode
				d.VerifiedExitIP = prev.VerifiedExitIP
				d.CreatedAt = prev.CreatedAt
			} else {
				d.CreatedAt = ts
			}
			d.LastSeenAt = ts
			d.UpdatedAt = ts
			byID[d.ID] = d
		}
		for _, d := range byID {
			if err := tx.Set("device", d.ID, d, nil); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		return nil, err
	}
	return w.listDevices()
}

func (w *Workspace) bindDevice(c domain.Command, p domain.Principal) (*domain.Device, error) {
	var in struct {
		DeviceID  string `json:"deviceId"`
		ProfileID string `json:"profileId"`
	}
	if err := strict(c.Input, &in); err != nil || strings.TrimSpace(in.DeviceID) == "" || strings.TrimSpace(in.ProfileID) == "" {
		return nil, fail("validation_error", "Provide deviceId and profileId.", 400)
	}
	w.lifecycleMu.Lock()
	defer w.lifecycleMu.Unlock()
	if retry, e := w.taskRetry(c, p); e != nil {
		return nil, e
	} else if retry != nil {
		data, err := w.taskRequestResult(*retry)
		return data.Device, err
	}
	if err := w.inactive(in.ProfileID); err != nil {
		return nil, err
	}
	prof, err := w.profile(in.ProfileID)
	if err != nil {
		return nil, err
	}
	if prof.Purging {
		return nil, fail("profile_purging", "Profile is being permanently deleted.", 409)
	}
	var updated domain.Device
	err = w.store.Transaction(func(tx *store.Tx) error {
		ok, err := tx.Get("device", in.DeviceID, &updated)
		if err != nil {
			return err
		}
		if !ok {
			return fail("not_found", "Device not found.", 404)
		}
		// Enforce strict 1 device = 1 profile invariant bidirectionally.
		if updated.BoundProfileID != "" && updated.BoundProfileID != prof.ID {
			var other domain.Profile
			if otherOK, _ := tx.Get("profile", updated.BoundProfileID, &other); otherOK && !other.Purging {
				return fail("device_already_bound", "This device is already bound to another profile. Unbind it first.", 409)
			}
		}
		ts := now()
		if prof.DeviceID != "" && prof.DeviceID != updated.ID {
			var prevDev domain.Device
			if prevOK, err := tx.Get("device", prof.DeviceID, &prevDev); err != nil {
				return err
			} else if prevOK && prevDev.BoundProfileID == prof.ID {
				prevDev.BoundProfileID = ""
				prevDev.UpdatedAt = ts
				if err := tx.Set("device", prevDev.ID, prevDev, nil); err != nil {
					return err
				}
			}
		}
		updated.BoundProfileID = prof.ID
		updated.UpdatedAt = ts
		prof.DeviceID = updated.ID
		prof.UpdatedAt = ts
		if err := tx.Set("device", updated.ID, updated, nil); err != nil {
			return err
		}
		if err := tx.Set("profile", prof.ID, prof, nil); err != nil {
			return err
		}
		if c.RequestID != "" {
			return w.saveTaskRequestLocked(tx, c, p, taskRequest{DeviceID: updated.ID})
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &updated, nil
}

func (w *Workspace) unbindDevice(c domain.Command, p domain.Principal) (*domain.Device, error) {
	var in struct {
		DeviceID string `json:"deviceId"`
	}
	if err := strict(c.Input, &in); err != nil || strings.TrimSpace(in.DeviceID) == "" {
		return nil, fail("validation_error", "Provide deviceId.", 400)
	}
	w.lifecycleMu.Lock()
	defer w.lifecycleMu.Unlock()
	if retry, e := w.taskRetry(c, p); e != nil {
		return nil, e
	} else if retry != nil {
		data, err := w.taskRequestResult(*retry)
		return data.Device, err
	}
	var current domain.Device
	ok, err := w.store.Get("device", in.DeviceID, &current)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, fail("not_found", "Device not found.", 404)
	}
	if current.BoundProfileID != "" {
		if err := w.inactive(current.BoundProfileID); err != nil {
			return nil, fail("device_busy", "Stop the active session on this device before unbinding it.", 409)
		}
	}
	var updated domain.Device
	err = w.store.Transaction(func(tx *store.Tx) error {
		ok, err := tx.Get("device", in.DeviceID, &updated)
		if err != nil {
			return err
		}
		if !ok {
			return fail("not_found", "Device not found.", 404)
		}
		prevProfileID := updated.BoundProfileID
		ts := now()
		updated.BoundProfileID = ""
		updated.UpdatedAt = ts
		if err := tx.Set("device", updated.ID, updated, nil); err != nil {
			return err
		}
		if prevProfileID != "" {
			var prof domain.Profile
			if pOK, _ := tx.Get("profile", prevProfileID, &prof); pOK && prof.DeviceID == updated.ID {
				prof.DeviceID = ""
				prof.UpdatedAt = ts
				if err := tx.Set("profile", prof.ID, prof, nil); err != nil {
					return err
				}
			}
		}
		if c.RequestID != "" {
			return w.saveTaskRequestLocked(tx, c, p, taskRequest{DeviceID: updated.ID})
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &updated, nil
}

func (w *Workspace) resolveBoundDeviceSerial(deviceID, profileID string) (string, error) {
	var dev domain.Device
	ok, err := w.store.Get("device", deviceID, &dev)
	if err != nil {
		return "", err
	}
	if !ok {
		return "", fail("not_found", "Bound Android device not found.", 404)
	}
	if dev.BoundProfileID != profileID {
		return "", fail("device_not_bound", "Bind this device to the profile before launching android-device.", 409)
	}
	return dev.Serial, nil
}

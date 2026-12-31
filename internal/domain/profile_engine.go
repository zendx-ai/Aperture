package domain

import (
	"encoding/json"
	"os"
	"path/filepath"
)

func ReadStoredProfileEngine(dir string) (StoredProfileEngine, bool, error) {
	var policy StoredProfileEngine
	data, err := os.ReadFile(filepath.Join(dir, ".aperture-engine.json"))
	if err != nil {
		return policy, false, err
	}
	valid := json.Unmarshal(data, &policy) == nil
	return policy, valid, nil
}

func ProfileHasBrowserState(dir string) bool {
	return ProfileHasBrowserStateForLayout(dir, "chromium-userdata")
}

func ProfileHasBrowserStateForLayout(dir, layout string) bool {
	switch layout {
	case "chromium-userdata", "":
		for _, name := range []string{"Local State", "Last Version", "Default", "SingletonLock"} {
			if _, err := os.Lstat(filepath.Join(dir, name)); err == nil {
				return true
			}
		}
		return false
	case "device":
		_, err := os.Lstat(filepath.Join(dir, ".aperture-device.json"))
		return err == nil
	default:
		return false
	}
}

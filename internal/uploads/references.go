package uploads

import (
	"os"
	"path/filepath"
	"strings"
	"time"
)

type referenceSource struct {
	read func() (map[string]bool, error)
}

var referenceSources = map[string]*referenceSource{}

func TrackReferences(root string, read func() (map[string]bool, error)) (func(), error) {
	staging.Lock()
	defer staging.Unlock()
	source := &referenceSource{read: read}
	referenceSources[root] = source
	if _, err := refreshReferences(root, time.Now()); err != nil {
		delete(referenceSources, root)
		return nil, err
	}
	return func() {
		staging.Lock()
		defer staging.Unlock()
		if referenceSources[root] == source {
			delete(referenceSources, root)
		}
	}, nil
}

// Serialize reference commits with consumption so a newly saved binding cannot
// lose its bytes between the store commit and the retention update.
func UpdateReferences(root string, at time.Time, change func() error) error {
	staging.Lock()
	defer staging.Unlock()
	if err := change(); err != nil {
		return err
	}
	_, err := refreshReferences(root, at)
	return err
}

func refreshReferences(root string, at time.Time) (map[string]bool, error) {
	source := referenceSources[root]
	if source == nil {
		return nil, nil
	}
	entries, err := os.ReadDir(root)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if len(entries) == 0 {
		return nil, nil
	}
	refs, err := source.read()
	if err != nil {
		return nil, err
	}
	for _, entry := range entries {
		id := strings.TrimSuffix(entry.Name(), ".referenced")
		if id == entry.Name() || !fileID.MatchString(id) || refs[id] {
			continue
		}
		path := filepath.Join(root, id)
		if err = os.Rename(path+".referenced", path+".released"); err != nil {
			return nil, err
		}
		if err = os.Chtimes(path+".released", at, at); err != nil {
			return nil, err
		}
	}
	for id := range refs {
		if !fileID.MatchString(id) {
			continue
		}
		path := filepath.Join(root, id)
		if _, err = os.Lstat(path); os.IsNotExist(err) {
			continue
		} else if err != nil {
			return nil, err
		}
		if err = os.WriteFile(path+".referenced", nil, 0600); err != nil {
			return nil, err
		}
		if err = os.Remove(path + ".consumed"); err != nil && !os.IsNotExist(err) {
			return nil, err
		}
	}
	return refs, nil
}

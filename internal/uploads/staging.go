package uploads

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sync"
	"time"
)

const MaxBytes int64 = 20 << 20

var fileID = regexp.MustCompile(`(?i)^[a-f0-9]{8}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{12}$`)
var staging struct {
	sync.Mutex
	readers map[string]int
}

func Open(root, id string) (*os.File, func(), error) {
	if !fileID.MatchString(id) {
		return nil, nil, fmt.Errorf("provide a staged fileId")
	}
	path := filepath.Join(root, id)
	staging.Lock()
	defer staging.Unlock()
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() {
		return nil, nil, fmt.Errorf("the staged upload is unavailable")
	}
	f, err := openRegular(path)
	if err != nil {
		return nil, nil, err
	}
	opened, err := f.Stat()
	if err != nil || !os.SameFile(info, opened) || !opened.Mode().IsRegular() || opened.Size() > MaxBytes {
		f.Close()
		return nil, nil, fmt.Errorf("uploads require regular files of at most 20 MiB")
	}
	if staging.readers == nil {
		staging.readers = map[string]int{}
	}
	staging.readers[path]++
	var once sync.Once
	return f, func() {
		once.Do(func() {
			_ = f.Close()
			staging.Lock()
			defer staging.Unlock()
			staging.readers[path]--
			if staging.readers[path] == 0 {
				delete(staging.readers, path)
				if _, e := os.Stat(path + ".consumed"); e == nil {
					remove(path)
				}
			}
		})
	}, nil
}

func Consume(root, id string) error {
	if !fileID.MatchString(id) {
		return fmt.Errorf("provide a staged fileId")
	}
	path := filepath.Join(root, id)
	staging.Lock()
	defer staging.Unlock()
	refs, err := refreshReferences(root, time.Now())
	if err != nil {
		return err
	}
	if refs[id] {
		return nil
	}
	if err := os.WriteFile(path+".consumed", nil, 0600); err != nil {
		return err
	}
	if staging.readers[path] == 0 {
		remove(path)
	}
	return nil
}

func remove(path string) {
	for _, suffix := range []string{"", ".json", ".consumed", ".referenced", ".released"} {
		_ = os.Remove(path + suffix)
	}
}

func Sweep(root string, at time.Time) error {
	staging.Lock()
	defer staging.Unlock()
	refs, err := refreshReferences(root, at)
	if err != nil {
		return err
	}
	entries, err := os.ReadDir(root)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if !fileID.MatchString(entry.Name()) {
			continue
		}
		path := filepath.Join(root, entry.Name())
		if staging.readers[path] > 0 || refs[entry.Name()] {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		_, consumed := os.Stat(path + ".consumed")
		last := info.ModTime()
		if released, err := os.Stat(path + ".released"); err == nil && released.ModTime().After(last) {
			last = released.ModTime()
		}
		if consumed == nil || at.Sub(last) >= 24*time.Hour {
			remove(path)
		}
	}
	return nil
}

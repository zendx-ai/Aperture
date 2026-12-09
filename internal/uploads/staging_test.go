package uploads

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestConsumedUploadRemainsAvailableToActiveReaders(t *testing.T) {
	root := t.TempDir()
	id := "00000000-0000-4000-8000-000000000001"
	path := filepath.Join(root, id)
	if err := os.WriteFile(path, []byte("in-flight file"), 0600); err != nil {
		t.Fatal(err)
	}
	f, release, err := Open(root, id)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	if err = Consume(root, id); err != nil {
		t.Fatal(err)
	}
	if err = Sweep(root, time.Now().Add(25*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(path); err != nil {
		t.Fatalf("active reader lost source: %v", err)
	}
	data := make([]byte, 14)
	if n, err := f.Read(data); err != nil || n != 14 || string(data) != "in-flight file" {
		t.Fatalf("opened descriptor changed: %q %v", data, err)
	}
	release()
	if _, err = os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("consumed staging remains after last reader: %v", err)
	}
}

package agent

import (
	"fmt"
	"os"
)

func openUploadFile(path string) (*os.File, error) {
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return nil, fmt.Errorf("uploads require a readable regular file")
	}
	return os.Open(path)
}

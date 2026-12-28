//go:build !windows

package browser

import "os"

func prepareDownloadDirectory(path string) error {
	if err := os.MkdirAll(path, 0700); err != nil {
		return err
	}
	return os.Chmod(path, 0700)
}

func openDownloadForPublication(path string) (*os.File, error) { return os.Open(path) }

func checkDownloadPermissions(f *os.File) error { return f.Chmod(0600) }

func moveVerifiedDownload(f *os.File, to string) error { return os.Rename(f.Name(), to) }

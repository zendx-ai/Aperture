//go:build darwin && !ios

package desktop

/*
#cgo CFLAGS: -x objective-c
#cgo LDFLAGS: -framework Cocoa -framework WebKit
#include <stdlib.h>
int apertureInstallNavigationBoundary(const char *origin);
int apertureProbeNavigationBoundary(const char *origin,const char *external,const char *downloadPath);
int apertureNativeDownloadAllows(const char *value,const char *origin);
int apertureNavigationAllows(const char *value, const char *origin);
*/
import "C"
import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"unsafe"
)

func installNavigationBoundary(origin string) error {
	value := C.CString(origin)
	defer C.free(unsafe.Pointer(value))
	if C.apertureInstallNavigationBoundary(value) != 1 {
		return errors.New("the native navigation boundary could not be installed; this Wails version is not qualified")
	}
	return nil
}
func nativeNavigationAllows(value, origin string) bool {
	v, o := C.CString(value), C.CString(origin)
	defer C.free(unsafe.Pointer(v))
	defer C.free(unsafe.Pointer(o))
	return C.apertureNavigationAllows(v, o) == 1
}

// NavigationBoundarySmoke exercises script, form, popup, same-origin lab,
// redirect and direct-load attempts through WebKit's native delegate policy.
func NavigationBoundarySmoke() error {
	var externalRequests, labRequests atomic.Int64
	external := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { externalRequests.Add(1); w.Write([]byte("untrusted")) }))
	defer external.Close()
	local := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/artifacts/missing/file" {
			http.NotFound(w, r)
			return
		}
		if r.URL.Path == "/api/artifacts/fixture/file" {
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Content-Disposition", `attachment; filename="fixture.json"`)
			w.Write([]byte(`{"verified":"native download"}`))
			return
		}
		if r.URL.Path == "/lab" {
			labRequests.Add(1)
		}
		if r.URL.Query().Get("redirect") == "1" {
			http.Redirect(w, r, external.URL, http.StatusFound)
			return
		}
		w.Header().Set("Content-Type", "text/html")
		w.Write([]byte("<!doctype html><title>Aperture navigation fixture</title><body>Trusted fixture</body>"))
	}))
	defer local.Close()
	if err := installNavigationBoundary(local.URL); err != nil {
		return err
	}
	origin, target := C.CString(local.URL), C.CString(external.URL)
	defer C.free(unsafe.Pointer(origin))
	defer C.free(unsafe.Pointer(target))
	dir, err := os.MkdirTemp("", "aperture-navigation-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "fixture.json")
	if err = os.WriteFile(path+".blob", []byte("previous export"), 0600); err != nil {
		return err
	}
	nativePath := C.CString(path)
	defer C.free(unsafe.Pointer(nativePath))
	result := int(C.apertureProbeNavigationBoundary(origin, target, nativePath))
	downloaded, readErr := os.ReadFile(path)
	if readErr != nil || string(downloaded) != `{"verified":"native download"}` {
		return fmt.Errorf("native download smoke did not preserve the fixture: %v", readErr)
	}
	blobData, blobErr := os.ReadFile(path + ".blob")
	if blobErr != nil || string(blobData) != "exact blob payload" {
		return fmt.Errorf("native blob download did not preserve bytes: %v", blobErr)
	}
	if result < 7 || externalRequests.Load() != 0 || labRequests.Load() != 0 {
		return fmt.Errorf("native navigation smoke failed: probe=%d externalRequests=%d labRequests=%d", result, externalRequests.Load(), labRequests.Load())
	}
	fmt.Println("Native WebKit navigation boundary passed: script, form, popup, lab, redirect and direct load blocked before untrusted requests; native artifact/blob exports preserved and cancellation completed.")
	return nil
}

func nativeDownloadAllows(value, origin string) bool {
	v, o := C.CString(value), C.CString(origin)
	defer C.free(unsafe.Pointer(v))
	defer C.free(unsafe.Pointer(o))
	return C.apertureNativeDownloadAllows(v, o) == 1
}

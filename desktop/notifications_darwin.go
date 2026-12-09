//go:build darwin && !ios

package desktop

/*
#cgo CFLAGS: -x objective-c
#cgo LDFLAGS: -framework Foundation
#import <Foundation/Foundation.h>
#include <stdlib.h>
#include <string.h>
static char *apertureBundleIdentifier(void) {
    @autoreleasepool {
        NSString *value = [[NSBundle mainBundle] bundleIdentifier];
        return strdup(value ? [value UTF8String] : "");
    }
}
*/
import "C"
import "unsafe"

func notificationBundleIdentifier() string {
	value := C.apertureBundleIdentifier()
	defer C.free(unsafe.Pointer(value))
	return C.GoString(value)
}

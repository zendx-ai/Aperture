//go:build darwin && cgo

package browser

/*
#include <libproc.h>
#include <sys/resource.h>
#include <errno.h>

static int browser_footprint(int pid, uint64_t *bytes) {
    struct rusage_info_v0 usage = {0};
    if (proc_pid_rusage(pid, RUSAGE_INFO_V0, (rusage_info_t *)&usage) != 0)
        return errno;
    *bytes = usage.ri_phys_footprint;
    return 0;
}
*/
import "C"

import (
	"context"
	"math"
)

// Sample the same Chromium-reported process set as RSS. A terminated renderer
// can disappear between the target snapshot and the kernel read.
func processFootprintMB(ctx context.Context, pids []int) *float64 {
	var total uint64
	var size C.uint64_t
	for _, pid := range pids {
		if ctx.Err() != nil || pid < 2 || pid > math.MaxInt32 {
			return nil
		}
		switch C.browser_footprint(C.int(pid), &size) {
		case 0:
			total += uint64(size)
		case C.ESRCH:
			continue
		default:
			return nil
		}
	}
	if total == 0 {
		return nil
	}
	return new(math.Round(float64(total)*100/(1<<20)) / 100)
}

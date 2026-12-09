//go:build !darwin

package browser

import (
	"context"
	"os/exec"
	"strconv"
	"strings"
)

func processResidentKB(ctx context.Context, pids []int) (float64, bool) {
	strPIDs := make([]string, 0, len(pids))
	for _, pid := range pids {
		strPIDs = append(strPIDs, strconv.Itoa(pid))
	}
	out, e := exec.CommandContext(ctx, "ps", "-o", "rss=", "-p", strings.Join(strPIDs, ",")).Output()
	if e != nil {
		return 0, false
	}
	n := 0.0
	for _, value := range strings.Fields(string(out)) {
		parsed, err := strconv.ParseFloat(value, 64)
		if err == nil {
			n += parsed
		}
	}
	return n, n > 0
}

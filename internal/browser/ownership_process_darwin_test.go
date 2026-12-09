//go:build darwin

package browser

import (
	"context"
	"os/exec"
	"sync"
	"testing"
	"time"
)

func TestDarwinProcessEnumerationSurvivesExitingProcesses(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	stop := make(chan struct{})
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-stop:
					return
				default:
					_ = exec.Command("/bin/sh", "-c", "exit 0").Run()
				}
			}
		}()
	}
	defer func() {
		close(stop)
		wg.Wait()
	}()
	for i := 0; i < 20; i++ {
		if _, err := enumerateProcessCommands(ctx); err != nil {
			t.Fatalf("iteration %d failed on transient exiting child: %v", i, err)
		}
	}
}

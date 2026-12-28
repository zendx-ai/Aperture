//go:build darwin

package browser

import (
	"context"
	"encoding/binary"
	"errors"
	"os/exec"
	"slices"
	"strconv"
	"sync"
	"testing"
	"time"
)

func TestDarwinCommandLineConsumesOnlyCompleteArguments(t *testing.T) {
	command := func(count uint32, data string) []byte {
		return append(binary.LittleEndian.AppendUint32(nil, count), data...)
	}
	buf := command(4, "/bin/chrome\x00\x00\x00Chrome\x00--profile=My Profile\x00\x00東京\x00PRIVATE=hidden\x00")
	if got, ok, err := parseDarwinProcessArgs(42, buf); err != nil || !ok || got != "Chrome --profile=My Profile  東京" {
		t.Fatal("command line lost arguments or included environment data")
	}
	for _, invalid := range [][]byte{
		nil, command(0, "/bin/chrome\x00"), command(1, "/bin/chrome"),
		command(2, "Chrome\x00Chrome\x00--profile"), command(0xffffffff, "/bin/sh\x00sh\x00"),
	} {
		if got, ok, err := parseDarwinProcessArgs(42, invalid); got != "" || ok || err == nil {
			t.Fatal("accepted a partial command line")
		}
	}
}

func TestDarwinProcessEnumerationSurvivesExitingProcesses(t *testing.T) {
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
		// Cleanup bounds each complete scan. Earlier scans on a busy Mac
		// must not consume the deadline for the next one.
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		_, err := enumerateProcessCommands(ctx)
		cancel()
		if err != nil {
			t.Fatalf("iteration %d failed on transient exiting child: %v", i, err)
		}
	}
}

func TestDarwinCommandScanPreservesOrderAndRejectsPartialReads(t *testing.T) {
	entries := []processCommand{{pid: 11}, {pid: 22}, {pid: 33}, {pid: 44}, {pid: 55}, {pid: 66}}
	names, err := readDarwinCommands(t.Context(), slices.Clone(entries), func(ctx context.Context, pid int) (string, bool, error) {
		return strconv.Itoa(pid), pid != 22 && pid != 55, nil
	})
	want := []processCommand{{pid: 11, command: "11"}, {pid: 33, command: "33"}, {pid: 44, command: "44"}, {pid: 66, command: "66"}}
	if err != nil || !slices.Equal(names, want) {
		t.Fatalf("scan lost or reordered live commands: %v", err)
	}
	unreadable := errors.New("unreadable process")
	partial, err := readDarwinCommands(t.Context(), slices.Clone(entries), func(ctx context.Context, pid int) (string, bool, error) {
		if pid == 44 {
			return "", false, unreadable
		}
		return "readable", true, nil
	})
	if !errors.Is(err, unreadable) || partial != nil {
		t.Fatalf("incomplete scan exposed as successful: %v", err)
	}
	stopped, cancel := context.WithCancel(t.Context())
	cancel()
	partial, err = readDarwinCommands(stopped, entries, func(ctx context.Context, pid int) (string, bool, error) {
		t.Error("started work after cancellation")
		return "", false, nil
	})
	if !errors.Is(err, context.Canceled) || partial != nil {
		t.Fatalf("cancelled scan gave results: %v", err)
	}
}

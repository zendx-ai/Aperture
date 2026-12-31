package browser

import (
	"aperture/internal/domain"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/google/uuid"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
)

func (r *Runtime) Stop(ctx context.Context, id string) ([]domain.RuntimeArtifact, error) {
	r.mu.Lock()
	s := r.sessions[id]
	if s == nil {
		s = r.pendingStops[id]
	}
	stopped := r.stopped[id]
	noResources, launchKnown := r.launchNoResources[id]
	r.mu.Unlock()
	if s == nil {
		if stopped {
			return []domain.RuntimeArtifact{}, nil
		}
		nativeOwned, e := r.cleanupOwner(id)
		if e != nil {
			return nil, e
		}
		if !nativeOwned && (!launchKnown || !noResources) {
			known, e := r.reconcileIntent(ctx, id)
			if e != nil {
				return nil, e
			}
			if !known {
				e = r.unknownCleanup(ctx, id)
			}
			if e != nil {
				return nil, e
			}
		}
		if e = r.finishLaunch(id); e != nil {
			return nil, e
		}
		r.mu.Lock()
		r.stopped[id] = true
		r.mu.Unlock()
		return []domain.RuntimeArtifact{}, nil
	}
	s.mu.Lock()
	if s.stopping {
		s.mu.Unlock()
		return nil, failure("CLEANUP_UNCONFIRMED", "Browser cleanup is in progress; retry stop.")
	}
	s.stopping = true
	s.stopChallengeWatcher()
	rec := s.recorder
	relay := s.proxyRelay
	androidFwd := s.androidForward
	s.mu.Unlock()
	r.stopDownloads(ctx, s)
	if rec != nil {
		if artifact, err := rec.stop(); err == nil && artifact != nil {
			s.mu.Lock()
			s.recorded = append(s.recorded, *artifact)
			s.recorder = nil
			s.mu.Unlock()
		}
	}
	var e error
	cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cleanupCancel()
	if s.worker() {
		if closeErr := s.browser.Context(cleanupCtx).Close(); closeErr == nil {
			waitWorkerExit(ctx, id, 2500*time.Millisecond)
		}
		e = cleanupWorker(ctx, id)
	} else if androidFwd != nil {
		if s.browser != nil {
			_ = s.browser.Context(cleanupCtx).Close()
		}
		androidFwd.close(cleanupCtx)
		if relay != nil {
			_ = relay.Close()
		}
		e = nil
	} else {
		// A failed connection may have only a launcher. Exit and profile
		// ownership still need verification even without a CDP connection.
		if s.browser != nil {
			e = s.browser.Context(cleanupCtx).Close()
		}
		if !s.ownerSaved {
			e = r.nativeStopResult(ctx, s, e)
		} else {
			nativeOwned, ownerErr := r.cleanupOwner(id)
			if ownerErr != nil {
				e = ownerErr
			} else if nativeOwned {
				e = nil
			} else {
				known, err := r.reconcileIntent(ctx, id)
				e = err
				if !known && err == nil {
					// Missing metadata is not evidence of a stopped browser. A
					// live launch handle may prove absence, but never authorize
					// terminating a replacement process whose identity is unknown.
					e = failure("CLEANUP_UNCONFIRMED", "Browser ownership metadata is missing. Preserve the profile until process termination can be confirmed.")
					if s.launcher != nil {
						if exists, inspectErr := processExists(s.launcher.PID()); inspectErr == nil && !exists {
							e = nil
						}
					}
				}
			}
		}
	}
	if e != nil {
		s.mu.Lock()
		s.stopping = false
		s.mu.Unlock()
		var coded *Error
		if errors.As(e, &coded) {
			return nil, coded
		}
		return nil, failure("CLEANUP_UNCONFIRMED", "Browser termination could not be confirmed. Ownership is retained; retry stop.")
	}
	s.mu.Lock()
	sc := s.screencast
	s.screencast = nil
	s.mu.Unlock()
	if sc != nil {
		sc.close()
	}
	if s.coordinatorCancel != nil {
		s.coordinatorCancel()
	}
	s.virtual.close()
	if relay != nil {
		_ = relay.Close()
		s.mu.Lock()
		s.proxyRelay = nil
		s.mu.Unlock()
	}
	_ = os.RemoveAll(downloadDirectory(s.input))
	r.downloadsMu.Lock()
	for guid, d := range r.downloads {
		if d.session == s {
			delete(r.downloads, guid)
		}
	}
	r.downloadsMu.Unlock()
	if e = r.finishLaunch(id); e != nil {
		s.mu.Lock()
		s.stopping = false
		s.mu.Unlock()
		return nil, e
	}
	r.mu.Lock()
	delete(r.sessions, id)
	delete(r.pendingStops, id)
	r.stopped[id] = true
	r.mu.Unlock()
	s.mu.Lock()
	artifacts := append([]domain.RuntimeArtifact{}, s.recorded...)
	s.mu.Unlock()
	return artifacts, nil
}

func (r *Runtime) markNoResources(id string, noResources bool) {
	r.mu.Lock()
	r.launchNoResources[id] = noResources
	r.mu.Unlock()
}

// ownerClock names the ps environment of an ownership record's start time.
// lstart follows the locale and time zone, so records written without it used
// whatever environment that controller inherited.
const ownerClock = "C-UTC"

func (r *Runtime) saveOwner(id, dir string, pid int) error {
	if pid <= 1 || runtime.GOOS == "windows" {
		return nil
	}
	if e := os.MkdirAll(r.ownerDir, 0700); e != nil {
		return e
	}
	started, command, e := processIdentity(pid, ownerClock)
	if e != nil || !hasProfileArgument(command, dir) {
		return failure("CLEANUP_UNCONFIRMED", "Native browser process identity could not be confirmed.")
	}
	data := map[string]any{"sessionId": id, "profileDirectory": dir, "pid": pid, "started": started, "clock": ownerClock}
	return privateJSON(filepath.Join(r.ownerDir, sha256Hex([]byte(id))+".json"), data)
}

func (r *Runtime) cleanupOwner(id string) (bool, error) {
	path := filepath.Join(r.ownerDir, sha256Hex([]byte(id))+".json")
	b, e := os.ReadFile(path)
	if os.IsNotExist(e) {
		return false, nil
	}
	if e != nil {
		return true, failure("CLEANUP_UNCONFIRMED", "Native ownership record could not be read.")
	}
	var owner struct {
		SessionID        string `json:"sessionId"`
		ProfileDirectory string `json:"profileDirectory"`
		PID              int    `json:"pid"`
		Started          string `json:"started"`
		Clock            string `json:"clock"`
	}
	if json.Unmarshal(b, &owner) != nil || owner.SessionID != id || owner.PID <= 1 || owner.Started == "" || (owner.Clock != "" && owner.Clock != ownerClock) {
		return true, failure("CLEANUP_UNCONFIRMED", "Native ownership record is invalid.")
	}
	// ours reports whether the PID is still this record's browser. A live
	// process with this profile but another start time is ambiguous, not gone.
	ours := func() (bool, bool, error) {
		started, command, err := processIdentity(owner.PID, owner.Clock)
		if err != nil {
			exists, inspectErr := processExists(owner.PID)
			if inspectErr != nil || exists {
				return false, false, failure("CLEANUP_UNCONFIRMED", "Native browser process inspection failed. Ownership is retained; retry stop.")
			}
			return false, true, nil
		}
		if !hasProfileArgument(command, owner.ProfileDirectory) {
			return false, true, nil
		}
		if started != owner.Started {
			return false, false, failure("CLEANUP_UNCONFIRMED", "A browser using this profile is running, but its process identity no longer matches. Quit it, then retry Stop.")
		}
		return true, false, nil
	}
	live, gone, e := ours()
	if e != nil {
		return true, e
	}
	if live {
		_ = exec.Command("kill", "-TERM", strconv.Itoa(owner.PID)).Run()
		deadline := time.Now().Add(5 * time.Second)
		for i := 0; i < 30 && time.Now().Before(deadline); i++ {
			if live, gone, _ = ours(); gone {
				break
			}
			time.Sleep(100 * time.Millisecond)
		}
		if live {
			_ = exec.Command("kill", "-KILL", strconv.Itoa(owner.PID)).Run()
			for i := 0; i < 20; i++ {
				if live, gone, _ = ours(); gone {
					break
				}
				time.Sleep(100 * time.Millisecond)
			}
		}
		if live, _, e = ours(); e != nil {
			return true, failure("CLEANUP_UNCONFIRMED", "Native browser termination could not be confirmed. Ownership is retained.")
		}
		if live {
			return true, failure("CLEANUP_UNCONFIRMED", "Native browser still exists after termination.")
		}
	}
	return true, os.Remove(path)
}

func processExists(pid int) (bool, error) {
	process, e := os.FindProcess(pid)
	if e != nil {
		return false, e
	}
	e = process.Signal(syscall.Signal(0))
	if e == nil {
		return true, nil
	}
	if errors.Is(e, syscall.ESRCH) || errors.Is(e, os.ErrProcessDone) {
		return false, nil
	}
	return false, e
}

var processIdentityFields = regexp.MustCompile(`(?s)^(\S+\s+\S+\s+\d{1,2}\s+\d{2}:\d{2}:\d{2}\s+\d{4})\s+(.+)$`)

// An empty clock preserves the inherited locale and time zone of legacy
// owner records.
func processIdentity(pid int, clock string) (string, string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	// One ps invocation avoids paying the subprocess startup cost twice.
	ps := exec.CommandContext(ctx, "ps", "-ww", "-p", strconv.Itoa(pid), "-o", "lstart=", "-o", "command=")
	if clock == ownerClock {
		ps.Env = append(os.Environ(), "LC_ALL=C", "TZ=UTC")
	}
	output, e := ps.Output()
	if e != nil {
		return "", "", e
	}
	fields := processIdentityFields.FindStringSubmatch(strings.TrimSpace(string(output)))
	if len(fields) != 3 {
		return "", "", errors.New("process identity response is incomplete")
	}
	// Preserve lstart's internal spacing for compatibility with saved owner records.
	return fields[1], fields[2], nil
}

type launchIntent struct {
	SessionID        string `json:"sessionId"`
	Engine           string `json:"engine"`
	ProfileDirectory string `json:"profileDirectory"`
	Executable       string `json:"executable,omitempty"`
	UploadDirectory  string `json:"uploadDirectory,omitempty"`
	Nonce            string `json:"nonce"`
	Completed        bool   `json:"completed"`
}

func privateJSON(path string, value any) error {
	b, err := json.Marshal(value)
	if err != nil {
		return err
	}
	defer clear(b)
	return domain.WritePrivateFile(path, b)
}

func (r *Runtime) intentPath(id string) string {
	return filepath.Join(r.ownerDir, sha256Hex([]byte(id))+".intent.json")
}

// ReserveLaunch records that a new session has no processes yet. This must
// precede the workspace reservation. beginLaunch replaces the marker with a
// live intent before the runtime can spawn a browser.
func (r *Runtime) ReserveLaunch(id string) error {
	if _, err := os.Lstat(r.intentPath(id)); !os.IsNotExist(err) {
		return failure("CLEANUP_UNCONFIRMED", "A launch record already exists or could not be checked.")
	}
	return privateJSON(r.intentPath(id), launchIntent{SessionID: id, Engine: "none", ProfileDirectory: r.dataDir, Nonce: uuid.NewString(), Completed: true})
}

func (r *Runtime) beginLaunch(id, engine, profile, executable, uploads string) (launchIntent, error) {
	abs, err := filepath.Abs(uploads)
	if err != nil {
		return launchIntent{}, err
	}
	i := launchIntent{SessionID: id, Engine: engine, ProfileDirectory: profile, Executable: executable, UploadDirectory: abs, Nonce: uuid.NewString()}
	return i, privateJSON(r.intentPath(id), i)
}

func (r *Runtime) finishLaunch(id string) error {
	b, err := os.ReadFile(r.intentPath(id))
	if os.IsNotExist(err) {
		return r.ReserveLaunch(id)
	}
	if err != nil {
		return err
	}
	var i launchIntent
	if json.Unmarshal(b, &i) != nil || i.SessionID != id {
		return failure("CLEANUP_UNCONFIRMED", "Launch ownership metadata is invalid.")
	}
	if i.UploadDirectory != "" {
		if err = os.RemoveAll(sessionUploadDirectory(i.UploadDirectory, id)); err != nil {
			return err
		}
		if err = os.RemoveAll(sessionProxyDirectory(i.UploadDirectory, id)); err != nil {
			return err
		}
	}
	i.Completed = true
	return privateJSON(r.intentPath(id), i)
}

func sessionUploadDirectory(root, id string) string {
	return filepath.Join(root, ".session-"+sha256Hex([]byte(id)))
}

func sessionProxyDirectory(root, id string) string {
	return filepath.Join(root, ".proxy-"+sha256Hex([]byte(id)))
}

// The journal disambiguates native startup from worker startup even if the
// controller died before CDP connected or PID ownership was published.
func (r *Runtime) reconcileIntent(ctx context.Context, id string) (bool, error) {
	b, err := os.ReadFile(r.intentPath(id))
	if os.IsNotExist(err) {
		return false, nil
	}
	if err != nil {
		return true, err
	}
	var i launchIntent
	if json.Unmarshal(b, &i) != nil || i.SessionID != id || i.Nonce == "" || i.ProfileDirectory == "" {
		return true, failure("CLEANUP_UNCONFIRMED", "Launch ownership metadata is invalid; preserve the profile.")
	}
	if i.Completed {
		return true, nil
	}
	if i.Engine == "fingerprint" {
		if err = cleanupWorker(ctx, id); err != nil {
			return true, err
		}
		return true, r.finishLaunch(id)
	}
	if i.Engine == string(domain.EngineAndroidDevice) {
		// Physical Android Chrome is never killed or wiped with `pm clear`;
		// clearing the launch intent releases cleanup tracking cleanly.
		return true, r.finishLaunch(id)
	}
	if !domain.EngineKind(i.Engine).UsesNativeProcessOwnership() || runtime.GOOS == "windows" {
		return true, failure("CLEANUP_UNCONFIRMED", "This platform cannot yet prove native launch cleanup. Preserve the profile.")
	}
	probe, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	needle := "--aperture-launch-id=" + i.Nonce
	for settled := false; !settled; {
		settled = true
		procs, err := r.listProcesses(probe)
		if err != nil {
			return true, failure("CLEANUP_UNCONFIRMED", "Native process enumeration failed. Retry cleanup; the profile is retained.")
		}
		for _, proc := range procs {
			fields := strings.Fields(proc.command)
			if !slices.Contains(fields, needle) {
				continue
			}
			pid := proc.pid
			if pid <= 1 {
				return true, failure("CLEANUP_UNCONFIRMED", "Native process identity could not be read.")
			}
			if e := r.saveOwner(id, i.ProfileDirectory, pid); e != nil {
				if exists, inspectErr := processExists(pid); inspectErr != nil || exists {
					return true, e
				}
				// Chrome on Linux can exit by itself after its controller dies.
				// Only a fresh listing proves that nothing else remains.
				settled = false
				continue
			}
			if _, e := r.cleanupOwner(id); e != nil {
				return true, e
			}
		}
	}
	return true, r.finishLaunch(id)
}

func (r *Runtime) unknownCleanup(ctx context.Context, id string) error {
	_, owner, _, exists, err := workerInspect(ctx, containerName(id))
	if err != nil {
		return err
	}
	if exists && owner == id {
		return cleanupWorker(ctx, id)
	}
	return failure("CLEANUP_UNCONFIRMED", fmt.Sprintf("No durable launch ownership exists for session %s. A missing worker does not prove native cleanup; preserve the profile.", id))
}

func (r *Runtime) validateOwnership() error {
	profiles := map[string]bool{}
	var errs []error
	entries, err := os.ReadDir(r.ownerDir)
	if err != nil && !os.IsNotExist(err) {
		errs = append(errs, failure("CLEANUP_UNCONFIRMED", "Launch ownership metadata could not be inspected; preserve the workspace."))
	}
	for _, entry := range entries {
		if !strings.HasSuffix(entry.Name(), ".intent.json") {
			errs = append(errs, failure("CLEANUP_UNCONFIRMED", "Native ownership records remain; preserve the workspace and retry cleanup."))
			continue
		}
		file := filepath.Join(r.ownerDir, entry.Name())
		info, statErr := os.Lstat(file)
		if statErr != nil || !info.Mode().IsRegular() || info.Size() > 1<<20 {
			errs = append(errs, failure("CLEANUP_UNCONFIRMED", "Launch ownership metadata is invalid; preserve the workspace."))
			continue
		}
		data, readErr := os.ReadFile(file)
		var intent launchIntent
		if readErr != nil || json.Unmarshal(data, &intent) != nil || intent.SessionID == "" || intent.ProfileDirectory == "" || intent.Nonce == "" || entry.Name() != sha256Hex([]byte(intent.SessionID))+".intent.json" {
			errs = append(errs, failure("CLEANUP_UNCONFIRMED", "Launch ownership metadata is invalid; preserve the workspace."))
			continue
		}
		if domain.EngineKind(intent.Engine).UsesNativeProcessOwnership() {
			profiles[intent.ProfileDirectory] = true
		}
		if !intent.Completed {
			errs = append(errs, failure("CLEANUP_UNCONFIRMED", "An incomplete launch intent remains; preserve the workspace and retry cleanup."))
		}
	}
	if err := r.confirmProfileProcessesAbsent(profiles); err != nil {
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}

type processCommand struct {
	pid     int
	command string
}

func (r *Runtime) listProcesses(ctx context.Context) ([]processCommand, error) {
	if r != nil && r.processInspector != nil {
		return r.processInspector(ctx)
	}
	return enumerateProcessCommands(ctx)
}

func enumeratePSProcesses(ctx context.Context) ([]processCommand, error) {
	out, err := exec.CommandContext(ctx, "ps", "-axww", "-o", "pid=", "-o", "command=").Output()
	if err != nil {
		return nil, err
	}
	lines := strings.Split(string(out), "\n")
	procs := make([]processCommand, 0, len(lines))
	for _, line := range lines {
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		pid, e := strconv.Atoi(fields[0])
		if e != nil {
			continue
		}
		procs = append(procs, processCommand{pid: pid, command: strings.Join(fields[1:], " ")})
	}
	return procs, nil
}

func (r *Runtime) ConfirmProfileProcessesAbsent(ctx context.Context, dataDir string) error {
	if dataDir == "" {
		return failure("CLEANUP_UNCONFIRMED", "Profile directory path is required before confirming process exit.")
	}
	absDir, err := filepath.Abs(dataDir)
	if err != nil {
		return failure("CLEANUP_UNCONFIRMED", "The private profile path could not be resolved; preserve it.")
	}
	return r.waitForProfileExit(ctx, func(command string) bool {
		return hasProfileArgument(command, absDir)
	}, "A browser using this profile remains; preserve the profile and retry.")
}

func (r *Runtime) confirmProfileProcessesAbsent(profiles map[string]bool) error {
	root, err := filepath.Abs(r.dataDir)
	if err != nil {
		return failure("CLEANUP_UNCONFIRMED", "The private workspace path could not be checked; preserve it.")
	}
	return r.waitForProfileExit(context.Background(), func(command string) bool {
		return hasWorkspaceProfileArgument(command, root, profiles)
	}, "A browser using an owned profile remains; preserve the workspace and retry cleanup.")
}

// Start the grace period on the first positive result. A snapshot started
// during that period can arrive late, so confirm a remaining process with
// a fresh inspection. Only a successful empty result releases the profile.
func (r *Runtime) waitForProfileExit(ctx context.Context, matches func(string) bool, remaining string) error {
	var deadline time.Time
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		started := time.Now()
		checkCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		procs, err := r.listProcesses(checkCtx)
		cancel()
		if err := ctx.Err(); err != nil {
			return err
		}
		if err != nil {
			return failure("CLEANUP_UNCONFIRMED", "Native process enumeration failed. Retry cleanup; the profile is retained.")
		}
		found := false
		for _, proc := range procs {
			if matches(proc.command) {
				found = true
				break
			}
		}
		if !found {
			return nil
		}
		if deadline.IsZero() {
			deadline = time.Now().Add(2 * time.Second)
		} else if !started.Before(deadline) {
			return failure("CLEANUP_UNCONFIRMED", remaining)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(50 * time.Millisecond):
		}
	}
}

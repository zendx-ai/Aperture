//go:build linux

package launch

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"
)

var hostPackages = []string{"ca-certificates", "procps", "xvfb", "fonts-liberation", "fonts-dejavu-core", "fonts-noto-core", "fonts-noto-cjk", "fonts-noto-color-emoji"}

// HostService installs and manages Aperture as a systemd service.
func HostService(args []string) error {
	if len(args) == 0 || args[0] == "help" || args[0] == "--help" {
		fmt.Println(hostServiceUsage)
		return nil
	}
	if os.Geteuid() != 0 {
		return errors.New("run this command with sudo")
	}
	if args[0] == "install" {
		return installHostService(args[1:])
	}
	if len(args) != 1 {
		return fmt.Errorf("aperture service %s takes no options", args[0])
	}
	switch args[0] {
	case "link":
		return printHostLink()
	case "check":
		return checkHostService()
	case "uninstall":
		return uninstallHostService()
	}
	return fmt.Errorf("unknown service command %q; use install, link, check or uninstall", args[0])
}

func installHostService(args []string) error {
	h := hostService{}
	flags := flag.NewFlagSet("service install", flag.ContinueOnError)
	flags.StringVar(&h.User, "user", "aperture", "account that runs Aperture and its browsers")
	flags.StringVar(&h.DataDir, "data-dir", "/var/lib/aperture", "private workspace data directory")
	flags.IntVar(&h.Port, "port", 4318, "localhost service port")
	flags.BoolVar(&h.SkipPackages, "skip-packages", false, "do not install Chrome, Xvfb and fonts")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if flags.NArg() != 0 {
		return errors.New("unexpected positional argument to service install")
	}
	if err := h.validate(); err != nil {
		return err
	}
	if st, err := os.Stat("/run/systemd/system"); err != nil || !st.IsDir() {
		return errors.New("this server does not run systemd; start aperture serve under your own process manager as an ordinary user")
	}
	source, assets, err := hostSource()
	if err != nil {
		return err
	}
	for _, path := range []string{hostUnit, hostWrapper} {
		if err := requireHostFile(path); err != nil {
			return err
		}
	}
	if !h.SkipPackages {
		if err := installHostPackages(); err != nil {
			return err
		}
	}
	account, err := ensureHostUser(h)
	if err != nil {
		return err
	}
	if err := ensureHostData(h.DataDir, account); err != nil {
		return err
	}
	fmt.Println("Installing Aperture in", hostProgramDir)
	if err := installHostProgram(source, assets); err != nil {
		return err
	}
	if err := writeHostFile(hostUnit, h.unit(), 0644); err != nil {
		return err
	}
	if err := writeHostFile(hostWrapper, h.wrapper(), 0755); err != nil {
		return err
	}
	for _, step := range [][]string{{"daemon-reload"}, {"enable", "aperture.service"}, {"restart", "aperture.service"}} {
		if err := hostRun("systemctl", step...); err != nil {
			return err
		}
	}
	if err := waitHostHealth(h.Port); err != nil {
		return err
	}
	fmt.Println("Aperture is running and starts again after a reboot.")
	if err := checkHostService(); err != nil {
		return err
	}
	return printHostLink()
}

// hostSource finds the program and the UI that ship beside it.
func hostSource() (string, map[string]string, error) {
	executable, err := os.Executable()
	if err == nil {
		executable, err = filepath.EvalSymlinks(executable)
	}
	if err != nil {
		return "", nil, err
	}
	assets := map[string]string{}
	for _, root := range []string{filepath.Dir(executable), filepath.Dir(filepath.Dir(executable))} {
		for name, needed := range map[string]string{"dist": "index.html", "docker": "aperture-worker-relay"} {
			path := filepath.Join(root, name)
			if _, err := os.Stat(filepath.Join(path, needed)); err == nil && assets[name] == "" {
				assets[name] = path
			}
		}
	}
	if assets["dist"] == "" {
		return "", nil, errors.New("the dist folder is missing beside aperture; extract the whole Linux archive and run it from there")
	}
	return executable, assets, nil
}

func requireHostFile(path string) error {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !strings.Contains(string(data), hostMarker) {
		return fmt.Errorf("%s was not created by Aperture; move it before installing", path)
	}
	return nil
}

func writeHostFile(path, content string, mode os.FileMode) error {
	temp := path + ".aperture-new"
	if err := os.WriteFile(temp, []byte(content), mode); err != nil {
		return err
	}
	if err := errors.Join(os.Chmod(temp, mode), os.Rename(temp, path)); err != nil {
		_ = os.Remove(temp)
		return err
	}
	return nil
}

func hostRun(name string, args ...string) error {
	cmd := exec.Command(name, args...)
	cmd.Env = append(os.Environ(), "DEBIAN_FRONTEND=noninteractive")
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("%s %s: %w", name, strings.Join(args, " "), err)
	}
	return nil
}

func hostChrome() string {
	for _, path := range []string{"/usr/bin/google-chrome", "/usr/bin/google-chrome-stable"} {
		if _, err := os.Stat(path); err == nil {
			return path
		}
	}
	return ""
}

func installHostPackages() error {
	if _, err := exec.LookPath("apt-get"); err != nil {
		return errors.New("automatic packages need Debian or Ubuntu; install Google Chrome, Xvfb and fonts yourself, then add --skip-packages")
	}
	fmt.Println("Installing Chrome, Xvfb and fonts. This can take a few minutes.")
	if err := hostRun("apt-get", "update", "-qq"); err != nil {
		return err
	}
	packages := append([]string{"install", "-y", "-qq", "--no-install-recommends"}, hostPackages...)
	if hostChrome() == "" {
		dir, err := os.MkdirTemp("", "aperture-chrome-")
		if err != nil {
			return err
		}
		defer os.RemoveAll(dir)
		// apt drops privileges to its own account to read a local package.
		if err := os.Chmod(dir, 0755); err != nil {
			return err
		}
		file := filepath.Join(dir, "google-chrome.deb")
		if err := downloadHostChrome(file); err != nil {
			return err
		}
		packages = append(packages, file)
	}
	return hostRun("apt-get", packages...)
}

func downloadHostChrome(path string) error {
	address := "https://dl.google.com/linux/direct/google-chrome-stable_current_" + runtime.GOARCH + ".deb"
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return err
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		return fmt.Errorf("download Google Chrome: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("Google Chrome download returned %d", response.StatusCode)
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
	if err != nil {
		return err
	}
	_, err = io.Copy(file, response.Body)
	if err = errors.Join(err, file.Close()); err != nil {
		return fmt.Errorf("download Google Chrome: %w", err)
	}
	return nil
}

func ensureHostUser(h hostService) (*user.User, error) {
	account, err := user.Lookup(h.User)
	var unknown user.UnknownUserError
	if errors.As(err, &unknown) {
		if err = hostRun("useradd", "--system", "--user-group", "--no-create-home", "--home-dir", h.DataDir, "--shell", "/usr/sbin/nologin", h.User); err != nil {
			return nil, err
		}
		account, err = user.Lookup(h.User)
	}
	if err != nil {
		return nil, err
	}
	if account.Uid == "0" {
		return nil, errors.New("the service account cannot be root")
	}
	// A GPU server exposes its render device to this group.
	if _, err := user.LookupGroup("render"); err == nil {
		if err := hostRun("usermod", "-aG", "render", h.User); err != nil {
			return nil, err
		}
	}
	return account, nil
}

func ensureHostData(dir string, account *user.User) error {
	uid, _ := strconv.Atoi(account.Uid)
	gid, _ := strconv.Atoi(account.Gid)
	info, err := os.Lstat(dir)
	if errors.Is(err, os.ErrNotExist) {
		if err := os.MkdirAll(filepath.Dir(dir), 0755); err != nil {
			return err
		}
		if err := os.Mkdir(dir, 0700); err != nil {
			return err
		}
		return os.Chown(dir, uid, gid)
	}
	if err != nil {
		return err
	}
	owner, ok := info.Sys().(*syscall.Stat_t)
	if !info.IsDir() || !ok || int(owner.Uid) != uid || info.Mode().Perm()&0077 != 0 {
		return fmt.Errorf("%s already exists; it must be a private folder (mode 0700) owned by %s", dir, account.Username)
	}
	return nil
}

func installHostProgram(executable string, assets map[string]string) error {
	if filepath.Dir(executable) == hostProgramDir {
		return nil // Re-running the installed program only refreshes its settings.
	}
	stage := hostProgramDir + ".new"
	previous := hostProgramDir + ".old"
	if err := errors.Join(os.RemoveAll(stage), os.RemoveAll(previous)); err != nil {
		return err
	}
	if err := os.MkdirAll(stage, 0755); err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	if err := copyHostFile(executable, filepath.Join(stage, "aperture"), 0755); err != nil {
		return err
	}
	for name, source := range assets {
		if err := copyHostTree(source, filepath.Join(stage, name)); err != nil {
			return err
		}
	}
	if err := os.Rename(hostProgramDir, previous); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := os.Rename(stage, hostProgramDir); err != nil {
		return errors.Join(err, os.Rename(previous, hostProgramDir))
	}
	return os.RemoveAll(previous)
}

func copyHostTree(source, target string) error {
	return filepath.WalkDir(source, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(source, path)
		if err != nil {
			return err
		}
		if entry.IsDir() {
			return os.MkdirAll(filepath.Join(target, rel), 0755)
		}
		if !entry.Type().IsRegular() {
			return fmt.Errorf("unexpected non-regular file: %s", path)
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		return copyHostFile(path, filepath.Join(target, rel), 0644|info.Mode().Perm()&0111)
	})
}

func copyHostFile(source, target string, mode os.FileMode) error {
	input, err := os.Open(source)
	if err != nil {
		return err
	}
	defer input.Close()
	output, err := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
	if err != nil {
		return err
	}
	_, err = io.Copy(output, input)
	return errors.Join(err, output.Close(), os.Chmod(target, mode))
}

func waitHostHealth(port int) error {
	client := &http.Client{Timeout: 2 * time.Second}
	for deadline := time.Now().Add(30 * time.Second); time.Now().Before(deadline); time.Sleep(250 * time.Millisecond) {
		response, err := client.Get(fmt.Sprintf("http://127.0.0.1:%d/api/health", port))
		if err != nil {
			continue
		}
		_ = response.Body.Close()
		if response.StatusCode == http.StatusOK && exec.Command("systemctl", "is-active", "--quiet", "aperture.service").Run() == nil {
			return nil
		}
	}
	return errors.New("Aperture did not start; inspect journalctl -u aperture")
}

func readHostLink() (*url.URL, error) {
	data, err := os.ReadFile(hostLinkFile)
	if err != nil {
		return nil, errors.New("Aperture is not running; inspect systemctl status aperture")
	}
	return url.Parse(strings.TrimSpace(string(data)))
}

func printHostLink() error {
	link, err := readHostLink()
	if err != nil {
		return err
	}
	fmt.Printf(`
Open the web interface from your own computer:

  1. ssh -N -L %[1]s:127.0.0.1:%[1]s YOUR_LOGIN@THIS_SERVER
  2. %[2]s

The address signs you in as the workspace owner. Keep it private. It changes when
Aperture restarts; run "sudo aperture service link" for the current one.
`, link.Port(), link)
	return nil
}

// checkHostService proves the installation by opening Aperture's own practice
// page in both display modes. It reports host limits that it cannot change.
func checkHostService() error {
	link, err := readHostLink()
	if err != nil {
		return err
	}
	address := "http://" + link.Host + "/lab"
	failed := false
	for _, display := range []string{"headless", "window"} {
		if detail, err := tryHostBrowser(address, display); err != nil {
			failed = true
			fmt.Printf("FAIL %s browser: %v\n", display, err)
		} else {
			fmt.Printf("PASS %s browser: %s\n", display, detail)
		}
	}
	if devices, _ := filepath.Glob("/dev/dri/renderD*"); len(devices) == 0 {
		fmt.Println("NOTE graphics: no GPU. WebGL uses software rendering, which websites can detect.")
	}
	if failed {
		return errors.New("a browser check failed; see docs/server.md, then run sudo aperture service check")
	}
	return nil
}

func tryHostBrowser(address, display string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	cli := func(args ...string) ([]byte, error) {
		cmd := exec.CommandContext(ctx, hostWrapper, append([]string{"cli", "--client", "service-check"}, args...)...)
		output, err := cmd.Output()
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			return nil, errors.New(strings.TrimSpace(string(exit.Stderr)))
		}
		return output, err
	}
	output, err := cli("quick", address, "--display", display)
	if err != nil {
		return "", err
	}
	var result struct {
		Session struct {
			ID            string `json:"id"`
			EngineVersion string `json:"engineVersion"`
			Status        string `json:"status"`
		} `json:"session"`
	}
	if err := json.Unmarshal(output, &result); err != nil || result.Session.ID == "" {
		return "", errors.New("the session response was not readable")
	}
	if _, err := cli("stop", result.Session.ID); err != nil {
		return "", fmt.Errorf("started, but did not stop: %w", err)
	}
	if result.Session.Status != "running" {
		return "", fmt.Errorf("session status was %s", result.Session.Status)
	}
	return result.Session.EngineVersion, nil
}

func uninstallHostService() error {
	unit, err := os.ReadFile(hostUnit)
	if errors.Is(err, os.ErrNotExist) {
		return errors.New("Aperture is not installed as a service")
	}
	if err != nil {
		return err
	}
	for _, path := range []string{hostUnit, hostWrapper} {
		if err := requireHostFile(path); err != nil {
			return err
		}
	}
	if err := hostRun("systemctl", "disable", "--now", "aperture.service"); err != nil {
		return err
	}
	for _, path := range []string{hostUnit, hostWrapper} {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	if err := errors.Join(os.RemoveAll(hostProgramDir), hostRun("systemctl", "daemon-reload")); err != nil {
		return err
	}
	_, data, _ := strings.Cut(string(unit), "WorkingDirectory=")
	data, _, _ = strings.Cut(data, "\n")
	fmt.Println("Removed the Aperture service. Your profiles and data remain in", data)
	return nil
}

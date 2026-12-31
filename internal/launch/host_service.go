package launch

import (
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
)

// The installer owns these fixed paths. Only the data directory is a choice.
const (
	hostProgramDir = "/opt/aperture"
	hostWrapper    = "/usr/local/bin/aperture"
	hostUnit       = "/etc/systemd/system/aperture.service"
	hostLinkFile   = "/run/aperture/launch-link"
	hostMarker     = "# Managed by aperture service install."
)

const hostServiceUsage = `Run Aperture on a Linux server without a desktop

  sudo ./aperture service install [--user aperture] [--data-dir /var/lib/aperture]
                                  [--port 4318] [--skip-packages]
  sudo aperture service link        print the private web address and SSH tunnel
  sudo aperture service check       start and stop one headless and one windowed browser
  sudo aperture service uninstall   remove the program and service; keep the data

Install also upgrades an existing installation. It restarts the service, which
stops open browser sessions.`

type hostService struct {
	User, DataDir string
	Port          int
	SkipPackages  bool
}

var (
	hostUserName = regexp.MustCompile(`^[a-z_][a-z0-9_-]{0,30}$`)
	// The path is written into a systemd unit and a shell script.
	hostDataPath = regexp.MustCompile(`^(/[A-Za-z0-9._-]+){2,}$`)
)

func (h hostService) validate() error {
	if !hostUserName.MatchString(h.User) || h.User == "root" {
		return errors.New("--user must be an ordinary Linux account name, not root")
	}
	if !hostDataPath.MatchString(h.DataDir) || filepath.Clean(h.DataDir) != h.DataDir {
		return errors.New("--data-dir must be a plain absolute path at least two folders deep, such as /var/lib/aperture")
	}
	for _, owned := range []string{hostProgramDir, "/run", "/tmp", "/etc", "/usr", "/dev", "/proc", "/sys"} {
		if h.DataDir == owned || strings.HasPrefix(h.DataDir, owned+"/") {
			return fmt.Errorf("--data-dir cannot be inside %s", owned)
		}
	}
	if h.Port < 1 || h.Port > 65535 {
		return fmt.Errorf("invalid port: %d", h.Port)
	}
	return nil
}

func (h hostService) environment() []string {
	return []string{
		"APERTURE_DATA_DIR=" + h.DataDir,
		"APERTURE_ASSET_DIR=" + hostProgramDir + "/dist",
		"APERTURE_DOCKER_DIR=" + hostProgramDir + "/docker",
	}
}

// unit avoids every systemd option that implies NoNewPrivileges. That setting
// would disable the setuid helper Chrome's sandbox uses on many servers.
func (h hostService) unit() string {
	var env strings.Builder
	for _, value := range append(h.environment(), "HOME="+h.DataDir) {
		fmt.Fprintf(&env, "Environment=%s\n", value)
	}
	return fmt.Sprintf(`%s
[Unit]
Description=Aperture browser workspace
Wants=network-online.target
After=network-online.target

[Service]
User=%s
WorkingDirectory=%s
%sExecStart=%s/aperture serve --port %d --link-file %s
Restart=on-failure
RestartSec=3
TimeoutStopSec=60
KillMode=mixed
OOMPolicy=continue
TasksMax=infinity
LimitNOFILE=65536
UMask=0077
RuntimeDirectory=aperture
RuntimeDirectoryMode=0700
PrivateTmp=true
ProtectSystem=full

[Install]
WantedBy=multi-user.target
`, hostMarker, h.User, h.DataDir, env.String(), hostProgramDir, h.Port, hostLinkFile)
}

// wrapper runs CLI and MCP commands as the service account, so files under the
// private data directory never become root-owned.
func (h hostService) wrapper() string {
	return fmt.Sprintf(`#!/bin/sh
%s
set -eu
if [ "${1:-}" = service ]; then
  exec %s/aperture "$@"
fi
if [ "$(id -un)" != %s ]; then
  if [ "$(id -u)" != 0 ]; then
    exec sudo %s "$@"
  fi
  cd %s
  exec runuser -u %s -- %s "$@"
fi
export HOME=%s %s APERTURE_URL="${APERTURE_URL:-http://127.0.0.1:%d}"
exec %s/aperture "$@"
`, hostMarker, hostProgramDir, h.User, hostWrapper, h.DataDir, h.User, hostWrapper, h.DataDir, strings.Join(h.environment(), " "), h.Port, hostProgramDir)
}

# ADR 0021 · Linux servers without a desktop

Accepted 31 December 2026. Extends [ADR 0008](0008-window-control.md).

## Context

The Go service and regular Chrome already ran on Linux, but a real server test found gaps. Windowed sessions failed without a display. Headless pages had no WebGL, because Chrome stopped falling back to software rendering, and reported no pointing device. Starting as root failed without a useful reason. There was no service installer, and `serve` printed its sign-in secret, which a service manager would log.

## Decision

- **Virtual display.** When a native session needs a window and the host has neither `DISPLAY` nor `WAYLAND_DISPLAY`, start one Xvfb per session. It has a random cookie, no TCP listener and the session's lifetime. A shared display would let sessions read each other's windows and clipboard.
- **Host switches.** On Linux, allow Chrome's software WebGL fallback, describe a mouse in headless mode to match the virtual desktop already declared, and avoid `/dev/shm` when it is small. The renderer string stays truthful.
- **Sandbox.** Refuse to launch native browsers as root. Offer no switch that disables the sandbox.
- **Service.** `aperture service` installs a systemd unit, an unprivileged account and a command wrapper. The unit avoids every option that implies `NoNewPrivileges`, since that disables Chrome's setuid sandbox helper.
- **Access.** Keep the loopback-only listener. SSH provides remote access. `serve --link-file` writes the sign-in address to a private file instead of the log.

## Consequences

Windowed sessions on a server have no native window to show; people use the workspace preview. Software rendering, Linux and data-center addresses remain visible to websites. Automatic package installation covers Debian and Ubuntu only. Linux builds of the source-built engines remain separate work.

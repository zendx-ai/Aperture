# Run Aperture on a Linux server

Aperture runs on a VPS that has no desktop, monitor or graphics card. You control it from your own computer through SSH, the command line or an AI agent.

## Install

You need Debian or Ubuntu with systemd, on x86-64 or ARM64, and an account that can use `sudo`. Plan for at least 2 GB of memory. One open page can use about 300 MB to 1 GB.

1. Download the Linux archive for your processor from [GitHub Releases](https://github.com/zendx-ai/Aperture/releases) and check it against `SHA256SUMS.txt`.
2. Extract it on the server and run the installer from the extracted folder:

   ```sh
   tar -xzf aperture-*-linux-amd64.tar.gz
   cd aperture-*-linux-amd64
   sudo ./aperture service install
   ```

The installer adds Google Chrome, a virtual display (Xvfb) and fonts. It creates an `aperture` account, starts a service that returns after a reboot, then opens and closes one headless and one windowed browser to prove both work.

| Option | Default | Use it to |
| --- | --- | --- |
| `--data-dir` | `/var/lib/aperture` | Keep profiles on another disk. |
| `--port` | `4318` | Avoid a port that is already in use. |
| `--user` | `aperture` | Run under an existing account. |
| `--skip-packages` | off | Manage Chrome, Xvfb and fonts yourself. Required outside Debian and Ubuntu. |

To upgrade, extract a newer archive and run the same command with the same options. The service restarts, which closes open browsers. Saved profiles stay.

## Open the web interface

Aperture only listens on the server itself. Reach it through an SSH tunnel:

```sh
ssh -N -L 4318:127.0.0.1:4318 you@your-server
```

On the server, `sudo aperture service link` prints the private address to open in your own browser. It signs you in as the owner and changes when the service restarts. Never publish port 4318 or put a public web proxy in front of it.

## Use the command line or an agent

Run any [Aperture command](reference/commands.md) on the server with `sudo aperture`:

```sh
sudo aperture cli quick https://example.com --display headless
sudo aperture cli state
```

An agent on your own computer can use MCP through SSH. Your login must run `sudo aperture` without a password prompt, or be root:

```json
{
  "mcpServers": {
    "aperture": {
      "command": "ssh",
      "args": ["-T", "you@your-server", "sudo", "aperture", "mcp"]
    }
  }
}
```

This connection uses the workspace's admin token. For narrower access, create a client under **Connections** and follow [client setup](agents-setup.md).

Commands run as the `aperture` account. Files to upload must be readable by that account.

## Choose a display mode

| Mode | On a server | Choose it when |
| --- | --- | --- |
| `headless` | Default for agents. Uses the least memory. | Most work. |
| `window` or `background` | A normal Chrome window on a private virtual display, one per session. Adds about 30 MB each. | A site or extension behaves differently in headless mode. |

You cannot bring a server window to your own screen. Use the live preview in the web interface to watch it or take control.

## What websites can still see

- **Software graphics.** Without a graphics card, WebGL reports SwiftShader. Strict sites can detect that. A server with a GPU and working Linux drivers avoids it, though Aperture has not been tested on one.
- **Linux.** Chrome truthfully reports Linux. Aperture does not disguise it as Windows or macOS.
- **The server's address.** Data-center IP addresses are easy to recognize. Assign a [proxy](proxy-pools.md) when that matters.

The `persona-chromium` engine has no Linux build yet. The optional [Linux worker](../docker/ENGINE-NOTICE.md) needs Docker. To use it, run `sudo usermod -aG docker aperture`, `sudo systemctl restart aperture` and `sudo aperture setup-fingerprint`. Access to Docker is equivalent to root access, so the `aperture` account then has it too.

## Security

- Chrome's sandbox stays on. Aperture refuses to start native browsers as root, because Chrome would need its sandbox disabled.
- Each virtual display accepts only its own browser. It has no network port and closes with the session.
- `--enable-unsafe-swiftshader` allows software WebGL when no GPU works. Chrome removed this automatic fallback to reduce attack surface. Aperture restores it because many sites fail without WebGL.

## Fix a problem

Run `sudo aperture service check` first. It opens and closes a browser in both modes and prints the reason for any failure.

| Message | Fix |
| --- | --- |
| `display_unavailable` | Install the `xvfb` package, or start with `--display headless`. |
| `sandbox_unavailable` | Use regular Google Chrome from its Linux package and do not run Aperture as root. Some container-based VPS plans block the sandbox entirely; choose a KVM plan. |
| `browser_libraries_missing` | Install regular Google Chrome from its Linux package. |
| Service does not start | Read `sudo journalctl -u aperture`. |
| Pages crash or close | The server is probably out of memory. Run fewer sessions or add memory. |

`sudo aperture service uninstall` removes the program and service. It keeps `/var/lib/aperture`, which holds your profiles.

## Without systemd

Run `aperture serve` as an ordinary user under your own process manager. Set `APERTURE_DATA_DIR` to a private folder. Add `--link-file PATH` to keep the sign-in address out of logs.

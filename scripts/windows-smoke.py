"""Run both packaged Windows downloads on the native runner using synthetic data."""
import argparse
import ctypes
from ctypes import wintypes
import json
import os
from pathlib import Path
import re
import socket
import subprocess
import tempfile
import time
import zipfile

from release import require


def windows_for(pid):
    user = ctypes.windll.user32
    windows = {}
    callback = ctypes.WINFUNCTYPE(wintypes.BOOL, wintypes.HWND, wintypes.LPARAM)

    @callback
    def inspect(hwnd, _):
        owner = wintypes.DWORD()
        user.GetWindowThreadProcessId(wintypes.HWND(hwnd), ctypes.byref(owner))
        if owner.value == pid and user.IsWindowVisible(wintypes.HWND(hwnd)):
            title = ctypes.create_unicode_buffer(256)
            user.GetWindowTextW(wintypes.HWND(hwnd), title, len(title))
            windows[title.value] = hwnd
        return True

    user.EnumWindows(inspect, 0)
    return windows


def wait_window(proc):
    until = time.monotonic() + 100
    while time.monotonic() < until:
        require(proc.poll() is None, f"Desktop exited during startup ({proc.returncode})")
        windows = windows_for(proc.pid)
        if "Aperture" in windows:
            return windows["Aperture"]
        require("Aperture could not start" not in windows, "Desktop reported a startup failure")
        time.sleep(.25)
    raise RuntimeError("The WebView2 window did not render the trusted workspace")


def new_port():
    with socket.socket() as probe:
        probe.bind(("127.0.0.1", 0))
        return probe.getsockname()[1]


def verify(root, version, desktop_zip, cli_zip):
    for src in (desktop_zip, cli_zip):
        with zipfile.ZipFile(src) as archive:
            archive.extractall(root)
    gui = root / "Aperture" / "Aperture.exe"
    cli = root / f"aperture-{version}-windows-amd64" / "aperture.exe"
    runtime = gui.parent / "runtime" / "aperture.exe"
    require(runtime.read_bytes() == cli.read_bytes(), "Windows desktop controller disagrees with the CLI")
    work = root / "Other working directory"
    work.mkdir()
    data = root / "Workspace example" / "data"
    port = new_port()
    origin = f"http://127.0.0.1:{port}"
    env = {k: v for k, v in os.environ.items() if not k.startswith("APERTURE_")}
    env.update(APERTURE_DATA_DIR=str(data), APERTURE_PORT=str(port), APERTURE_URL=origin,
               APERTURE_CLIENT="windows-smoke")
    guard = subprocess.run([gui, "--verify-navigation-boundary"], cwd=work, env=env, timeout=75)
    if guard.returncode:
        print("::error::WebView2 navigation check failed at stage", guard.returncode, flush=True)
    else:
        print("WebView2 blocked lab, external, popup and frame navigation. Local blob export passed.", flush=True)

    def agent(*args, body=None):
        result = subprocess.run([cli, "cli", *args], cwd=work, env=env, capture_output=True,
                                input=json.dumps(body).encode() if body else b"", timeout=100)
        if result.returncode:
            # Never print a command result, launch URL or a persisted grant.
            code = re.search(rb"\b[A-Z][A-Z0-9_]{3,50}\b", result.stderr)
            raise RuntimeError("CLI " + args[0] + " failed" + (" (" + code[0].decode() + ")" if code else ""))
        return json.loads(result.stdout)

    def practice(profile_id):
        sid = agent("start", profile_id, "--display", "headless", "--allowed-origin", origin)["session"]["id"]
        require("observation" in agent("observe", sid), "Missing page observation")
        rows = agent("rows", sid, "article", "--limit", "10")["rows"]["items"]
        require(len(rows) == 2 and "Desk lamp" in json.dumps(rows), "Unexpected local practice results")
        print("Headless Chrome returned two local sample rows.", flush=True)
        return sid

    for i in range(2):
        app = subprocess.Popen([gui], cwd=work, env=env)
        try:
            hwnd = wait_window(app)
            print("Authenticated desktop ready. Launch", i+1, flush=True)
            user = ctypes.windll.user32
            user.ShowWindow(wintypes.HWND(hwnd), 6)  # SW_MINIMIZE
            require(user.IsIconic(wintypes.HWND(hwnd)), "Cannot minimize the workspace")
            peer = subprocess.run([gui], cwd=work, env=env, timeout=15)
            require(peer.returncode == 0 and app.poll() is None, "Second launch failed to return to this workspace")
            for _ in range(40):
                if not user.IsIconic(wintypes.HWND(hwnd)):
                    break
                time.sleep(.2)
            require(not user.IsIconic(wintypes.HWND(hwnd)), "Second launch left the existing window minimized")
            if i == 0:
                require(not agent("state")["profiles"], "Test workspace is not empty")
                body = {"type": "profile.create", "input": {"name": "Windows practice", "startUrl": origin + "/lab/tasks"}}
                profile_id = agent("command", "-", body=body)["profile"]["id"]
                label = {"platform": "Practice", "username": "local_reader"}
                agent("account", "save", profile_id, "-", body=label)
                agent("stop", practice(profile_id))
                print("Stopped the initial session. Reopening the same profile.", flush=True)
                practice(profile_id)  # Closing the GUI must clean up this live session.
            else:
                matches = agent("account", "find", "-", body=label)["accountMatches"]
                require(matches["total"] == 1 and matches["items"][0]["profileId"] == profile_id,
                        "Saved profile or account label missing after restart")
                agent("stop", practice(profile_id))
        finally:
            if app.poll() is None:
                for handle in windows_for(app.pid).values():
                    ctypes.windll.user32.PostMessageW(wintypes.HWND(handle), 0x0010, 0, 0)  # WM_CLOSE
                app.wait(timeout=70)
        require(app.returncode == 0, "Desktop did not confirm a clean shutdown")
        with socket.socket() as probe:
            probe.settimeout(3)
            require(probe.connect_ex(("127.0.0.1", port)) != 0, "Controller remained reachable after close")
        print("Desktop shutdown and listener release verified.", flush=True)
    require(not (work / ".data").exists() and not (gui.parent / "runtime/.data").exists(),
            "The desktop used the working directory for private data")
    require(guard.returncode == 0, "The independent navigation check must pass before release")


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("version")
    parser.add_argument("desktop_zip", type=Path)
    parser.add_argument("cli_zip", type=Path)
    args = parser.parse_args()
    with tempfile.TemporaryDirectory(prefix="Aperture smoke ", ignore_cleanup_errors=True) as folder:
        verify(Path(folder), args.version, args.desktop_zip.resolve(), args.cli_zip.resolve())

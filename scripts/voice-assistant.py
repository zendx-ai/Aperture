"""Opt-in, local language planning for the Aperture controller."""

import argparse
import hashlib
import http.client
import json
import os
from pathlib import Path
import secrets
import shutil
import signal
import socket
import subprocess
import sys
import tempfile
import time
from urllib.request import urlopen


ROOT = Path(__file__).resolve().parents[1]
INSTALL = ROOT / "build" / "voice-planner"
LLAMA = "a7309679fed956cbe27856a5e013835b8c658db5"
MODEL = ("https://huggingface.co/unsloth/Qwen3-4B-Instruct-2507-GGUF/resolve/"
         "a06e946bb6b655725eafa393f4a9745d460374c9/Qwen3-4B-Instruct-2507-Q4_K_M.gguf")
MODEL_SIZE = 2_497_281_120
MODEL_DIGEST = "3605803b982cb64aead44f6c1b2ae36e3acdb41d8e46c8a94c6533bc4c67e597"
ALIAS = "aperture-planner"


def digest(path):
    sha = hashlib.sha256()
    with path.open("rb") as source:
        for part in iter(lambda: source.read(2 ** 20), b""):
            sha.update(part)
    return sha.hexdigest()


def verify(folder):
    receipt = json.loads((folder / "receipt.json").read_text())
    binary = folder / "llama-server"
    weights = folder / "qwen.gguf"
    if (receipt.get("llama") != LLAMA or receipt.get("model") != MODEL
            or receipt.get("modelSha256") != MODEL_DIGEST
            or not binary.is_file() or not os.access(binary, os.X_OK)
            or digest(binary) != receipt.get("executableSha256")
            or weights.stat().st_size != MODEL_SIZE or digest(weights) != MODEL_DIGEST):
        raise ValueError("Unexpected planner files. Move build/voice-planner aside and run setup again.")


def assemble(folder, executable, license_file, model):
    folder.mkdir(mode=0o700)
    binary = folder / "llama-server"
    shutil.copyfile(executable, binary)
    binary.chmod(0o700)
    shutil.copyfile(license_file, folder / "llama.cpp-LICENSE")
    model.rename(folder / "qwen.gguf")
    receipt = dict(llama=LLAMA, model=MODEL, modelSha256=MODEL_DIGEST, executableSha256=digest(binary))
    (folder / "receipt.json").write_text(json.dumps(receipt, indent=2) + "\n")
    verify(folder)
    if INSTALL.exists():
        raise FileExistsError("Another planner was installed during setup.")
    folder.rename(INSTALL)


def install():
    if INSTALL.exists():
        verify(INSTALL)
        return
    if not all(shutil.which(tool) for tool in ("git", "cmake")):
        raise RuntimeError("Install Git, CMake and a C++ compiler before setup.")
    INSTALL.parent.mkdir(exist_ok=True)
    with tempfile.TemporaryDirectory(dir=INSTALL.parent, prefix="build-planner-") as temp:
        work = Path(temp)
        model = work / "qwen.gguf"
        print("Downloading the pinned Qwen3 4B Instruct model (2.5 GB)…", flush=True)
        with urlopen(MODEL, timeout=120) as response, model.open("xb") as destination:
            if not response.geturl().startswith("https://"):
                raise ValueError("Model download requires HTTPS.")
            while block := response.read(2 ** 20):
                if destination.tell() + len(block) > MODEL_SIZE:
                    raise ValueError("Unexpected planner model size.")
                destination.write(block)
        if model.stat().st_size != MODEL_SIZE or digest(model) != MODEL_DIGEST:
            raise ValueError("The downloaded planner model failed verification.")

        def run(*args):
            subprocess.run(args, cwd=work, check=True)

        print("Building a CPU-only llama.cpp server from the pinned source…", flush=True)
        run("git", "init", "-q", "source")
        run("git", "-C", "source", "fetch", "--depth=1", "--no-tags",
            "https://github.com/ggml-org/llama.cpp.git", LLAMA)
        run("git", "-C", "source", "checkout", "--detach", "--quiet", LLAMA)
        run("cmake", "-S", "source", "-B", "compiled", "-DCMAKE_BUILD_TYPE=Release",
            "-DGGML_METAL=OFF", "-DGGML_NATIVE=ON", "-DGGML_OPENMP=OFF",
            "-DLLAMA_BUILD_SERVER=ON", "-DLLAMA_BUILD_TESTS=OFF", "-DLLAMA_BUILD_EXAMPLES=OFF",
            "-DLLAMA_OPENSSL=OFF", "-DBUILD_SHARED_LIBS=OFF", "-DLLAMA_BUILD_UI=OFF",
            "-DLLAMA_BUILD_WEBUI=OFF")
        run("cmake", "--build", "compiled", "--target", "llama-server", "--parallel", "4")
        assemble(work / "install", work / "compiled/bin/llama-server", work / "source/LICENSE", model)


def stop(proc):
    if proc.poll() is None:
        proc.terminate()
        try:
            proc.wait(timeout=30)
        except subprocess.TimeoutExpired:
            proc.kill()
            proc.wait()


def ready(port, key):
    conn = http.client.HTTPConnection("127.0.0.1", port, timeout=2)
    try:
        conn.request("GET", "/health")
        response = conn.getresponse()
        if response.status != 200 or json.loads(response.read(4096)).get("status") != "ok":
            return False
        conn.request("GET", "/v1/models", headers={"Authorization": "Bearer " + key})
        response = conn.getresponse()
        return response.status == 200 and any(
            row.get("id") == ALIAS for row in json.loads(response.read(65536)).get("data", []))
    except (OSError, http.client.HTTPException, ValueError):
        return False
    finally:
        conn.close()


def launch(command):
    if not command:
        raise ValueError("Supply an Aperture command after --.")
    verify(INSTALL)
    speech = ROOT / "build" / "voice-local"
    with socket.socket() as probe:
        probe.bind(("127.0.0.1", 0))
        port = probe.getsockname()[1]
    with tempfile.TemporaryDirectory(prefix="session-", dir=INSTALL) as temp:
        keyfile = Path(temp) / "key"
        key = secrets.token_hex(32)
        keyfile.write_text(key + "\n")
        keyfile.chmod(0o600)
        limited = {k: os.environ[k] for k in ("PATH", "LANG", "HOME", "TMPDIR") if k in os.environ}
        threads = max(1, min(10, (os.cpu_count() or 4) // 2))
        args = [INSTALL / "llama-server", "-m", INSTALL / "qwen.gguf", "--host", "127.0.0.1",
                "--port", str(port), "--api-key-file", keyfile, "--alias", ALIAS, "--no-webui",
                "--no-slots", "--no-cache-prompt", "--cache-ram", "0", "-np", "1", "-c", "8192",
                "-t", str(threads), "-tb", str(min(16, os.cpu_count() or 4)), "--log-disable"]
        print("Starting the local planner…", flush=True)
        server = subprocess.Popen(args, cwd=temp, env=limited, start_new_session=True,
                                  stdin=subprocess.DEVNULL, stdout=subprocess.DEVNULL,
                                  stderr=subprocess.DEVNULL)
        controller = None
        try:
            deadline = time.monotonic() + 120
            while not ready(port, key):
                if server.poll() is not None or time.monotonic() > deadline:
                    raise RuntimeError("Local model did not start. Check available memory and retry.")
                time.sleep(0.3)
            if server.poll() is not None:
                raise RuntimeError("Local planner exited during startup.")
            env = os.environ.copy()
            env.setdefault("APERTURE_WHISPER_CLI", str(speech / "whisper-cli"))
            if not env.get("APERTURE_VOICE_MODEL"):
                env["APERTURE_VOICE_MODEL"] = str(speech / "ggml-base.bin")
                larger = speech / "ggml-large-v3-turbo-q5_0.bin"
                if larger.is_file():
                    env.setdefault("APERTURE_VOICE_LARGE_MODEL", str(larger))
            env.update(APERTURE_VOICE_PLANNER_MODEL=ALIAS, APERTURE_VOICE_PLANNER_KEY_FILE=str(keyfile),
                       APERTURE_VOICE_PLANNER_URL=f"http://127.0.0.1:{port}/v1/chat/completions")
            print("Local planning ready. Open Windows and select Assistant.", flush=True)
            controller = subprocess.Popen(command, env=env, start_new_session=True)
            while controller.poll() is None:
                if server.poll() is not None:
                    print("Planner stopped. Use quick commands or restart to restore planning.",
                          file=sys.stderr, flush=True)
                    return controller.wait()
                time.sleep(0.5)
            return controller.returncode
        finally:
            if controller is not None:
                stop(controller)
            stop(server)


def interrupted(_signal, _frame):
    raise KeyboardInterrupt()


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("action", choices=["setup", "check", "start"])
    parser.add_argument("command", nargs=argparse.REMAINDER)
    args = parser.parse_args()
    if sys.platform not in ("linux", "darwin"):
        sys.exit("This optional installer supports macOS and Linux.")
    os.umask(0o077)
    signal.signal(signal.SIGTERM, interrupted)
    signal.signal(signal.SIGHUP, interrupted)
    try:
        if args.action == "setup":
            install()
            print("Local planning installed. Run npm run start:assistant.")
        elif args.action == "check":
            verify(INSTALL)
        else:
            command = args.command
            if command[:1] == ["--"]:
                command = command[1:]
            sys.exit(launch(command))
    except KeyboardInterrupt:
        sys.exit(130)
    except (OSError, subprocess.CalledProcessError, RuntimeError, ValueError) as error:
        sys.exit(f"Could not prepare local planning. {error}")

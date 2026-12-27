"""Opt-in local transcription for a source checkout. No workspace is opened."""

import argparse
from hashlib import sha256
import json
import os
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
from urllib.request import urlopen


ROOT = Path(__file__).resolve().parents[1] / "build"
VOICE = ROOT / "voice-local"
ENGINE = "c331e9ca30b539cb5104150cabd654b6d6cd011c"
MODEL = "https://huggingface.co/ggerganov/whisper.cpp/resolve/5359861c739e955e79d9a303bcbc70fb988958b1/ggml-base.bin"
LARGE_NAME = "ggml-large-v3-turbo-q5_0.bin"
LARGE_MODEL = MODEL.rsplit("/", 1)[0] + "/" + LARGE_NAME
LARGE_SIZE = 574041195
LARGE_DIGEST = "394221709cd5ad1f40c46e6031ca61bce88931e6e088c188294c6d5a55ffa7e2"
MODEL_SIZE = 147951465
MODEL_SHA256 = "60ed5bc3dd14eea856493d334349b405782ddcaf0028d4b5df4088345fba2efe"


def digest(path):
    value = sha256()
    with path.open("rb") as source:
        for chunk in iter(lambda: source.read(1024 * 1024), b""):
            value.update(chunk)
    return value.hexdigest()


def verify(directory):
    binary = directory / "whisper-cli"
    model = directory / "ggml-base.bin"
    receipt = json.loads((directory / "receipt.json").read_text())
    if (receipt.get("engine") != ENGINE or not os.access(binary, os.X_OK)
            or digest(binary) != receipt.get("executableSha256")
            or digest(model) != MODEL_SHA256):
        raise ValueError("Unexpected local speech files. Move build/voice-local aside before setup.")


def download(model, source, size, checksum):
    with urlopen(source, timeout=120) as response, model.open("xb") as destination:
        if not response.geturl().startswith("https://"):
            raise ValueError("Model download requires HTTPS.")
        while chunk := response.read(1024 * 1024):
            if destination.tell() + len(chunk) > size:
                raise ValueError("Unexpected speech model size.")
            destination.write(chunk)
    if model.stat().st_size != size or digest(model) != checksum:
        raise ValueError("Speech model checksum mismatch.")


def additional_model(check_only):
    target = VOICE / LARGE_NAME
    if target.exists() or check_only:
        if (target.is_symlink() or not target.is_file() or target.stat().st_size != LARGE_SIZE
                or digest(target) != LARGE_DIGEST):
            raise ValueError("The optional speech model is missing or changed. Check build/voice-local.")
        return
    print("Downloading the additional language model (574 MB)…", flush=True)
    with tempfile.TemporaryDirectory(prefix="speech-model-", dir=VOICE) as tmp:
        model = Path(tmp) / LARGE_NAME
        download(model, LARGE_MODEL, LARGE_SIZE, LARGE_DIGEST)
        os.link(model, target)


def install():
    if VOICE.exists():
        verify(VOICE)
        return
    for tool in ("git", "cmake"):
        if not shutil.which(tool):
            raise RuntimeError(f"Install {tool} and a C++ compiler, then run setup again.")
    ROOT.mkdir(exist_ok=True)
    with tempfile.TemporaryDirectory(prefix="voice-build-", dir=ROOT) as tmp:
        work = Path(tmp)
        out = work / "voice"
        out.mkdir(mode=0o700)
        model = out / "ggml-base.bin"
        print("Downloading the multilingual base model (148 MB)…", flush=True)
        download(model, MODEL, MODEL_SIZE, MODEL_SHA256)

        def run(*args):
            subprocess.run(args, cwd=work, check=True)

        print("Building whisper.cpp from the pinned source revision…", flush=True)
        run("git", "init", "-q", "source")
        run("git", "-C", "source", "fetch", "--depth=1", "--no-tags",
            "https://github.com/ggml-org/whisper.cpp.git", ENGINE)
        run("git", "-C", "source", "checkout", "--detach", "--quiet", ENGINE)
        run("cmake", "-S", "source", "-B", "compiled", "-DCMAKE_BUILD_TYPE=Release",
            "-DGGML_METAL=OFF", "-DWHISPER_BUILD_TESTS=OFF", "-DWHISPER_SDL2=OFF",
            "-DWHISPER_BUILD_SERVER=OFF", "-DBUILD_SHARED_LIBS=OFF")
        run("cmake", "--build", "compiled", "--target", "whisper-cli", "--parallel", "4")
        cli = out / "whisper-cli"
        shutil.copyfile(work / "compiled/bin/whisper-cli", cli)
        cli.chmod(0o700)
        shutil.copyfile(work / "source/LICENSE", out / "whisper.cpp-LICENSE")
        receipt = dict(engine=ENGINE, executableSha256=digest(cli), model=MODEL, modelSha256=MODEL_SHA256)
        (out / "receipt.json").write_text(json.dumps(receipt, indent=2) + "\n")
        verify(out)
        out.rename(VOICE)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--check", action="store_true", help="verify an existing setup without downloading")
    parser.add_argument("--add-turbo", action="store_true", help="include the additional language model")
    args = parser.parse_args()
    if sys.platform not in ("darwin", "linux"):
        sys.exit("This optional source installer supports macOS and Linux. See docs/windows.md.")
    os.umask(0o077)
    try:
        if args.check:
            if not VOICE.exists():
                sys.exit("Local speech is missing. Run npm run setup:voice first.")
            verify(VOICE)
        else:
            install()
        if args.add_turbo:
            additional_model(args.check)
    except (OSError, subprocess.CalledProcessError, RuntimeError, ValueError) as error:
        sys.exit(f"Could not prepare local speech. {error}")
    if not args.check:
        print("Local speech ready. Run npm run start:voice and open Windows.")

"""Assemble the Windows GUI around the exact Windows CLI release artifact."""
import argparse
import json
from pathlib import Path
import shutil
import subprocess
import tempfile
import zipfile

from release import members, require, VERSION


def package(version, revision, cli_zip, out):
    require(VERSION.fullmatch(version), "Invalid version")
    source = f"aperture-{version}-windows-amd64"
    name = f"Aperture-{version}-Windows-x64-unsigned.zip"
    out.mkdir(parents=True, exist_ok=True)
    with tempfile.TemporaryDirectory() as tmp:
        root = Path(tmp)
        shell = root / "Aperture"
        shell.mkdir()
        runtime = shell / "runtime"
        for rel, data in members(cli_zip, source).items():
            target = runtime / Path(rel)
            require(target.resolve().is_relative_to(runtime.resolve()), "Invalid package path")
            target.parent.mkdir(exist_ok=True, parents=True)
            target.write_bytes(data)
        identity = json.loads(subprocess.check_output([runtime / "aperture.exe", "version"]))
        require(identity["revision"] == revision and identity["version"] == version
                and not identity["dirty"] and identity["platform"] == "windows/amd64", "Wrong CLI build")
        require((runtime / "dist/index.html").is_file(), "Missing UI")
        build = root / "build"
        subprocess.run(["dotnet", "build", "desktop/windows/Aperture.csproj", "-c", "Release",
                        "--nologo", "-p:Version=" + version, "-p:InformationalVersion=" + version + "+" + revision,
                        "-o", build], check=True)
        for file in ("Aperture.exe", "Aperture.exe.config", "WebView2Loader.dll", "WebView2-LICENSE.txt",
                     "WebView2-NOTICE.txt", "Microsoft.Web.WebView2.Core.dll", "Microsoft.Web.WebView2.WinForms.dll"):
            shutil.copyfile(build / file, shell / file)
        shutil.copyfile("desktop/windows/READ-ME.txt", shell / "READ-ME.txt")
        shutil.copyfile("desktop/windows/Lucide-LICENSE.txt", shell / "Lucide-LICENSE.txt")
        with zipfile.ZipFile(out / name, "x", zipfile.ZIP_DEFLATED) as archive:
            for path in sorted(shell.rglob("*")):
                if path.is_file():
                    archive.write(path, path.relative_to(root).as_posix())
        print("Built", name, "at", revision)


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("version")
    parser.add_argument("revision")
    parser.add_argument("cli_zip", type=Path)
    parser.add_argument("out", type=Path)
    args = parser.parse_args()
    package(args.version, args.revision, args.cli_zip, args.out)

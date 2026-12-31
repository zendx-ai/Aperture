"""Version, archive and publication checks for .github/workflows/release.yml."""
import hashlib
import json
import os
from pathlib import Path, PurePosixPath
import re
import shutil
import subprocess
import sys
import tarfile
import zipfile


TARGETS = ("darwin-amd64", "darwin-arm64", "linux-amd64", "linux-arm64", "windows-amd64")
WORKER_FILES = ("docker/Dockerfile", "docker/entrypoint.sh", "docker/ENGINE-NOTICE.md", "docker/FINGERPRINT-LICENSE.txt")
VERSION = re.compile(r"(?:0|[1-9][0-9]*)(?:\.(?:0|[1-9][0-9]*)){2}(?:-[0-9A-Za-z-]+(?:\.[0-9A-Za-z-]+)*)?")


def require(condition, message):
    if not condition:
        raise ValueError(message)


def plan(version, package, lock, root, ref, event, requested, *, claimed=False):
    require(VERSION.fullmatch(version) and version == package == lock == root,
            "VERSION, package.json and both lockfile versions must agree")
    tag = "v" + version
    if requested:
        require(requested in (version, tag), "The rehearsal must use the checked-out product version")
    if event == "workflow_dispatch":
        return tag, False
    if ref.startswith("refs/tags/"):
        major, minor, _ = version.split(".", 2)
        require(ref in ("refs/tags/" + tag, "refs/tags/v" + major, f"refs/tags/v{major}.{minor}"),
                "The pushed tag must match the product version or its major/minor series")
        return tag, event == "push"
    return tag, ref == "refs/heads/main" and event == "push" and not claimed


def build_targets(event, windows_only):
    targets = []
    for target in TARGETS:
        system, arch = target.split("-")
        if event == "workflow_dispatch" and windows_only and system != "windows":
            continue
        targets.append({"goos": system, "goarch": arch, "ext": ".exe" if system == "windows" else "",
                        "archive": "zip" if system == "windows" else "tar.gz"})
    return targets


def claimed_elsewhere(tag, revision, tags):
    # A rerun of the original commit can finish a release after tag creation.
    return tag in tags and command("git", "rev-parse", "refs/tags/" + tag + "^{commit}") != revision


def metadata():
    package = json.loads(Path("package.json").read_text(encoding="utf-8"))
    lock = json.loads(Path("package-lock.json").read_text(encoding="utf-8"))
    version = Path("internal/buildinfo/VERSION").read_text().strip()
    # A failed build leaves the version unclaimed. A later fix on main can
    # finish it without a second bump. Existing tags are never moved.
    revision = command("git", "rev-parse", "HEAD")
    tags = command("git", "tag", "--list").splitlines()
    tag, publish = plan(version, package["version"], lock["version"], lock["packages"][""]["version"],
                        os.environ["GITHUB_REF"], os.environ["GITHUB_EVENT_NAME"], os.getenv("INPUT_TAG", ""),
                        claimed=claimed_elsewhere("v" + version, revision, tags))
    require(revision == os.environ["GITHUB_SHA"], "Release checkout does not match the event")
    if publish:
        subprocess.run(["git", "merge-base", "--is-ancestor", revision, "refs/remotes/origin/main"], check=True)
    values = f"version={version}\ntag={tag}\npublish={str(publish).lower()}\n"
    targets = build_targets(os.environ["GITHUB_EVENT_NAME"], os.getenv("WINDOWS_ONLY") == "true")
    values += f"targets={json.dumps(targets)}\n"
    print(values, end="")
    with open(os.environ["GITHUB_OUTPUT"], "a", encoding="utf-8") as out:
        out.write(values)


def expected_assets(version):
    base = "Aperture-" + version
    names = {base + "-macOS-Intel-unsigned.zip", base + "-macOS-Intel.manifest.json",
             base + "-Windows-x64-unsigned.zip"}
    for target in TARGETS:
        names.add(f"aperture-{version}-{target}." + ("zip" if target.startswith("windows") else "tar.gz"))
    return names


def digest(data):
    return hashlib.sha256(data).hexdigest()


def command(*args):
    return subprocess.check_output(args, text=True).strip()


def verify_manifest(manifest, files, version, sha):
    build = manifest["build"]
    require(build["version"] == version and build["revision"] == sha and
            build["platform"] == "darwin/amd64" and build["dirty"] is False,
            "Mac build metadata must match the tagged source")
    require(len(files) == len(manifest["files"]) and set(files) == {item["path"] for item in manifest["files"]},
            "Mac file inventory changed")
    for record in manifest["files"]:
        data = files[record["path"]]
        require(record["bytes"] == len(data) and digest(data) == record["sha256"],
                "Mac manifest mismatch for " + record["path"])


def members(path, prefix):
    """Read only regular files under one archive root. No extraction or execution."""
    result = {}

    def add(name, data):
        require(name.startswith(prefix + "/") and "\\" not in name and ".." not in PurePosixPath(name).parts,
                "Unexpected archive member")
        rel = name[len(prefix) + 1:]
        require(rel and rel not in result, "Empty or duplicate archive member")
        result[rel] = data

    if path.suffix == ".zip":
        with zipfile.ZipFile(path) as archive:
            for item in archive.infolist():
                if not item.is_dir():
                    require(item.external_attr >> 16 & 0o170000 in (0, 0o100000), "Non-regular ZIP member")
                    add(item.filename, archive.read(item))
    else:
        with tarfile.open(path) as archive:
            for item in archive:
                if not item.isdir():
                    require(item.isfile(), "Non-regular tar member")
                    if item.name == prefix + "/aperture":
                        require(item.mode & 0o111, "CLI has lost its executable bit")
                    add(item.name, archive.extractfile(item).read())
    return result


def inspect_payloads(root, version, revision):
    """Verify every platform against the packaged UI and maintained skills."""
    base = "Aperture-" + version
    mac = members(root / (base + "-macOS-Intel-unsigned.zip"), "Aperture.app")
    manifest = json.loads((root / (base + "-macOS-Intel.manifest.json")).read_bytes())
    verify_manifest(manifest, mac, version, revision)
    require(json.loads(mac["Contents/Resources/build.json"]) == manifest["build"], "Mac build metadata changed")
    shared = {p.removeprefix("Contents/Resources/"): digest(b) for p, b in mac.items()
              if p.startswith("Contents/Resources/dist/")}
    require("dist/index.html" in shared, "Missing desktop UI")
    del mac
    skills = command("git", "ls-files", "--", ".agents/skills/aperture-browser", ".agents/skills/aperture-tasks").splitlines()
    require(sum(s.endswith("/SKILL.md") for s in skills) == 2, "Missing agent skills")
    for target in TARGETS:
        prefix = f"aperture-{version}-{target}"
        windows = target.startswith("windows")
        exe = "aperture.exe" if windows else "aperture"
        files = members(root / (prefix + (".zip" if windows else ".tar.gz")), prefix)
        required = [*skills, "README.md", "LICENSE", "THIRD_PARTY_NOTICES.md"]
        built = {exe}
        if target.startswith("linux"):
            required += WORKER_FILES
            built.add("docker/aperture-worker-relay")
        require(set(files) == set(required) | set(shared) | built, "Unexpected CLI package contents")
        require(all(files[p] == Path(p).read_bytes() for p in required), "CLI guide or skill mismatch")
        require(all(digest(files[p]) == sha for p, sha in shared.items()), "CLI web assets differ from desktop")
        require(revision.encode() in files[exe], "CLI source revision mismatch")
        if windows:
            desktop = members(root / (base + "-Windows-x64-unsigned.zip"), "Aperture")
            require(desktop["Aperture.exe"].startswith(b"MZ"), "Windows launcher missing")
            require(desktop["runtime/aperture.exe"] == files[exe], "Windows controller differs from tested CLI")
            require(all(digest(desktop["runtime/" + p]) == sha for p, sha in shared.items()), "Windows UI mismatch")
            require("WebView2Loader.dll" in desktop and "WebView2-LICENSE.txt" in desktop, "Missing WebView2 files")
        print("Verified", target)


def assemble(version, revision):
    expected = expected_assets(version)
    out = Path("release-assets")
    out.mkdir()
    for archive in sorted(Path("artifacts").glob("aperture-*/*")):
        require(archive.is_file() and not archive.is_symlink() and archive.name in expected, "Unexpected artifact")
        require(not (out / archive.name).exists(), "Duplicate artifact")
        shutil.copyfile(archive, out / archive.name)
    require({f.name for f in out.iterdir()} == expected, "Missing release assets")
    inspect_payloads(out, version, revision)
    with (out / "SHA256SUMS.txt").open("w", encoding="ascii", newline="\n") as sums:
        for name in sorted(expected):
            print(digest((out / name).read_bytes()), " " + name, file=sums)


def verify_existing(release, names):
    assets = release["assets"]
    require(not release["draft"] and len(assets) == len(names) and {a["name"] for a in assets} == names
            and all(a["state"] == "uploaded" and a["size"] > 0 for a in assets),
            "Draft or incomplete release exists. Inspect it before retrying. No assets were replaced.")


def superseded(repo, version, revision, *, tagged):
    if tagged or os.environ["GITHUB_REF"] != "refs/heads/main":
        return False
    # actions/checkout can pin origin/main to the event commit. Read the live
    # branch immediately before claiming the tag, then inspect that exact tree.
    latest = command("gh", "api", f"repos/{repo}/git/ref/heads/main", "--jq", ".object.sha")
    if latest == revision:
        return False
    newer_version = command("gh", "api", f"repos/{repo}/contents/internal/buildinfo/VERSION?ref={latest}",
                            "-H", "Accept: application/vnd.github.raw+json")
    return newer_version == version


def publish(version, revision):
    repo = os.environ["GITHUB_REPOSITORY"]
    tag = "v" + version
    require(os.environ["GITHUB_EVENT_NAME"] == "push" and revision == command("git", "rev-parse", "HEAD"),
            "Only the verified push may publish")
    subprocess.run(["git", "merge-base", "--is-ancestor", revision, "origin/main"], check=True)
    ref = "refs/tags/" + tag
    tagged = ref in command("gh", "api", f"repos/{repo}/git/matching-refs/tags/{tag}", "--jq", ".[].ref").splitlines()
    if tagged:
        require(command("gh", "api", f"repos/{repo}/commits/{tag}", "--jq", ".sha") == revision,
                "The release tag points to a different commit. Choose a new version.")
    releases = json.loads(command("gh", "api", "--paginate", "--slurp", f"repos/{repo}/releases?per_page=100"))
    for release in (r for page in releases for r in page):
        if release["tag_name"] == tag:
            require(tagged, "A draft already reserves this tag")
            verify_existing(release, expected_assets(version) | {"SHA256SUMS.txt"})
            print("Already published at this commit. No changes:", release["html_url"])
            return
    if superseded(repo, version, revision, tagged=tagged):
        print("A newer commit on main is building the same version. Leaving publication to that run.")
        return
    # Create the canonical ref first. GitHub rejects competing attempts to claim a version.
    if not tagged:
        subprocess.run(["gh", "api", "-X", "POST", f"repos/{repo}/git/refs", "-f", "ref=" + ref,
                        "-f", "sha=" + revision, "--silent"], check=True)
    require(command("gh", "api", f"repos/{repo}/commits/{tag}", "--jq", ".sha") == revision, "Tag changed")
    notes = (Path("scripts/release-notes.md").read_text(encoding="utf-8")
             .replace("@TAG@", tag).replace("@REPO@", repo).replace("@VERSION@", version))
    Path("release-notes.md").write_text(notes, encoding="utf-8")
    subprocess.run(["gh", "release", "create", tag, "--repo", repo, "--verify-tag", "--target", revision,
                    "--title", f"Aperture {tag} · Developer Preview", "--prerelease", "--latest=false",
                    "--notes-file", "release-notes.md", *sorted(map(str, Path("release-assets").iterdir()))], check=True)
    live = json.loads(command("gh", "api", f"repos/{repo}/releases/tags/{tag}"))
    verify_existing(live, expected_assets(version) | {"SHA256SUMS.txt"})
    for asset in live["assets"]:
        require("sha256:" + digest((Path("release-assets") / asset["name"]).read_bytes()) == asset["digest"],
                "Published digest mismatch for " + asset["name"])
    print("Verified all assets:", live["html_url"])


if __name__ == "__main__":
    if sys.argv[1:] == ["plan"]:
        metadata()
    elif sys.argv[1:] in (["assemble"], ["publish"]):
        version = os.environ["VERSION"]
        require(VERSION.fullmatch(version), "Invalid version")
        (assemble if sys.argv[1] == "assemble" else publish)(version, os.environ["GITHUB_SHA"])
    else:
        raise SystemExit("Usage: release.py plan|assemble|publish")

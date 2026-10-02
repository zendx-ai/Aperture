import { createHash } from "node:crypto";
import { createReadStream } from "node:fs";
import {
  chmod,
  copyFile,
  lstat,
  mkdir,
  readdir,
  readFile,
  writeFile,
} from "node:fs/promises";
import { dirname, join } from "node:path";
import type { Profile } from "../shared/types.ts";

interface SavedFile {
  path: string;
  bytes: number;
  sha256: string;
}
export interface CheckpointManifest {
  format: "aperture-checkpoint";
  version: 1;
  profile: Profile;
  encryptedProxy: string | null;
  createdAt: string;
  platform: string;
  architecture: string;
  engineVersion: string | null;
  coverage: string[];
  exclusions: string[];
  files: SavedFile[];
}
const transient = new Set([
  "SingletonLock",
  "SingletonSocket",
  "SingletonCookie",
  "DevToolsActivePort",
]);
const digest = (value: Buffer) =>
  createHash("sha256").update(value).digest("hex");
async function fileHash(path: string) {
  const hash = createHash("sha256");
  for await (const chunk of createReadStream(path)) hash.update(chunk);
  return hash.digest("hex");
}
function validPath(path: string) {
  return (
    path.length > 0 &&
    !path.includes("\\") &&
    !path.startsWith("/") &&
    path
      .split("/")
      .every((part) => part !== "." && part !== ".." && part !== "")
  );
}
async function files(root: string, prefix = ""): Promise<SavedFile[]> {
  const rootInfo = await lstat(join(root, prefix));
  if (!rootInfo.isDirectory() || rootInfo.isSymbolicLink())
    throw new Error("Checkpoint contains an unsupported directory.");
  const result: SavedFile[] = [];
  for (const name of (await readdir(join(root, prefix))).sort()) {
    if (!prefix && transient.has(name)) continue;
    const path = prefix ? `${prefix}/${name}` : name;
    if (!validPath(path))
      throw new Error("Checkpoint contains an unsafe path.");
    const info = await lstat(join(root, path));
    if (info.isSymbolicLink())
      throw new Error("Checkpoint contains a symbolic link.");
    if (info.isDirectory()) result.push(...(await files(root, path)));
    else if (info.isFile())
      result.push({
        path,
        bytes: info.size,
        sha256: await fileHash(join(root, path)),
      });
    else throw new Error("Checkpoint contains unsupported special files.");
  }
  return result;
}
async function copyFiles(source: string, target: string, entries: SavedFile[]) {
  await mkdir(target, { recursive: true, mode: 0o700 });
  for (const file of entries) {
    if (!validPath(file.path))
      throw new Error("Checkpoint contains an unsafe path.");
    const path = join(target, file.path);
    await mkdir(dirname(path), { recursive: true, mode: 0o700 });
    await copyFile(join(source, file.path), path);
    await chmod(path, 0o600);
  }
}
function sameFiles(expected: SavedFile[], actual: SavedFile[]) {
  return (
    JSON.stringify(
      [...expected].sort((a, b) => a.path.localeCompare(b.path)),
    ) ===
    JSON.stringify([...actual].sort((a, b) => a.path.localeCompare(b.path)))
  );
}

export async function writeCheckpoint(
  source: string,
  target: string,
  metadata: Omit<CheckpointManifest, "format" | "version" | "files">,
) {
  const entries = await files(source);
  await copyFiles(source, join(target, "profile"), entries);
  if (!sameFiles(entries, await files(join(target, "profile"))))
    throw new Error("Browser files changed while checkpointing.");
  const manifest: CheckpointManifest = {
    format: "aperture-checkpoint",
    version: 1,
    ...metadata,
    files: entries,
  };
  const contents = Buffer.from(JSON.stringify(manifest, null, 2));
  await writeFile(join(target, "manifest.json"), contents, {
    mode: 0o600,
    flag: "wx",
  });
  return {
    manifest,
    integrity: digest(contents),
    bytes: contents.length + entries.reduce((sum, file) => sum + file.bytes, 0),
  };
}

export async function readCheckpoint(
  path: string,
  integrity: string,
): Promise<CheckpointManifest> {
  const info = await lstat(path);
  if (!info.isDirectory() || info.isSymbolicLink())
    throw new Error("Invalid checkpoint directory.");
  const manifestInfo = await lstat(join(path, "manifest.json"));
  if (
    !manifestInfo.isFile() ||
    manifestInfo.isSymbolicLink() ||
    manifestInfo.size > 20_000_000
  )
    throw new Error("Invalid checkpoint manifest.");
  const contents = await readFile(join(path, "manifest.json"));
  if (digest(contents) !== integrity)
    throw new Error("Checkpoint manifest integrity failed.");
  const manifest = JSON.parse(contents.toString("utf8")) as CheckpointManifest;
  if (
    manifest.format !== "aperture-checkpoint" ||
    manifest.version !== 1 ||
    !Array.isArray(manifest.files) ||
    manifest.files.some(
      (file) =>
        typeof file.path !== "string" ||
        !validPath(file.path) ||
        !Number.isSafeInteger(file.bytes) ||
        file.bytes < 0 ||
        !/^[a-f0-9]{64}$/.test(file.sha256),
    )
  )
    throw new Error("Invalid checkpoint manifest.");
  if (!sameFiles(manifest.files, await files(join(path, "profile"))))
    throw new Error("Checkpoint data integrity failed.");
  return manifest;
}

export async function restoreCheckpoint(
  path: string,
  target: string,
  manifest: CheckpointManifest,
) {
  await copyFiles(join(path, "profile"), target, manifest.files);
  if (!sameFiles(manifest.files, await files(target)))
    throw new Error("Restored data integrity failed.");
}

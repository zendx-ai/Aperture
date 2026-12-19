import { mkdir, rmdir, unlink } from "node:fs/promises";
import { tmpdir } from "node:os";
import { basename, dirname, resolve } from "node:path";
import { launchState } from "../../playwright.config";

export default async function setupLaunchState() {
  const directory = dirname(launchState);
  // Only a new, direct child of the system temporary directory is ours.
  // Never recursively delete a supplied path or adopt an existing directory.
  if (
    resolve(dirname(directory)) !== resolve(tmpdir()) ||
    !/^aperture-playwright-[a-f0-9]{48}$/.test(basename(directory)) ||
    basename(launchState) !== "launch.json"
  ) {
    throw new Error("Invalid private Playwright launch-state location");
  }
  await mkdir(directory, { mode: 0o700 });
  return async () => {
    await unlink(launchState).catch((error: NodeJS.ErrnoException) => {
      if (error.code !== "ENOENT") throw error;
    });
    await rmdir(directory);
  };
}

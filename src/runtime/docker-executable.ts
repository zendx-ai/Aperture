import { accessSync, constants, statSync } from 'node:fs';
import { delimiter, isAbsolute, join } from 'node:path';

/** Finder apps may omit Homebrew and Docker Desktop from their inherited PATH. */
export function dockerExecutable(): string {
  const command = process.platform === 'win32' ? 'docker.exe' : 'docker';
  const pathCandidates = (process.env.PATH || '').split(delimiter).filter(directory => directory && isAbsolute(directory)).map(directory => join(directory, command));
  const installedCandidates = process.platform === 'darwin' ? [
    '/usr/local/bin/docker',
    '/opt/homebrew/bin/docker',
    '/Applications/Docker.app/Contents/Resources/bin/docker',
  ] : [];
  for (const candidate of new Set([...pathCandidates, ...installedCandidates])) {
    try {
      if (statSync(candidate).isFile()) { accessSync(candidate, constants.X_OK); return candidate; }
    } catch { /* Try the next installed location without changing process PATH. */ }
  }
  throw Object.assign(new Error('Docker CLI was not found. Install Docker Desktop or make the Docker CLI available to this application.'), { code: 'DOCKER_UNAVAILABLE' });
}

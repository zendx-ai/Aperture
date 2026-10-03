import { spawnSync } from 'node:child_process';
import { fileURLToPath } from 'node:url';
import { dockerExecutable } from '../src/runtime/docker-executable';

const image = 'aperture/fingerprint:150.0.7871.186';
const dockerDirectory = fileURLToPath(new URL('../docker', import.meta.url));
const docker = dockerExecutable();
const ready = spawnSync(docker, ['info', '--format', '{{.OSType}}'], { encoding: 'utf8', timeout: 15_000 });
if (ready.error || ready.status !== 0 || ready.stdout.trim() !== 'linux') {
  console.error('Start Docker Desktop with Linux containers, then run npm run setup:fingerprint again.');
  process.exit(1);
}
console.log('Building the checksum-pinned Linux fingerprint worker. The first build downloads Ubuntu libraries and Chromium.');
const result = spawnSync(docker, ['build', '--platform', 'linux/amd64', '--tag', image, dockerDirectory], { stdio: 'inherit' });
if (result.error || result.status !== 0) {
  console.error('Fingerprint image build failed. Review the build error above; the native Chromium runtime remains available.');
  process.exit(result.status || 1);
}
const verified = spawnSync(docker, ['image', 'inspect', image, '--format', '{{index .Config.Labels "io.aperture.engine.sha256"}}:{{index .Config.Labels "io.aperture.input.origin"}}'], { encoding: 'utf8' });
if (verified.status !== 0 || verified.stdout.trim() !== '48eff860053efd9ad498d51370f0a1f59f983df39c02a72ad2a8682cdead4055:x11-corner-v1') {
  console.error('Built image metadata did not match the expected engine and pointer initialization.');
  process.exit(1);
}
console.log(`Ready: ${image}. Experimental preset: canvas spoofing disabled; fixed software WebGL.`);

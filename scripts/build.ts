import { build } from 'esbuild';
import { mkdir } from 'node:fs/promises';

await mkdir('dist-server', { recursive: true });
await build({ entryPoints: { index: 'src/server/index.ts', app: 'src/server/app.ts', mcp: 'src/adapters/mcp.ts', cli: 'src/adapters/cli.ts' },
  outdir: 'dist-server', bundle: true, platform: 'node', format: 'esm', target: 'node24', packages: 'external', sourcemap: true });

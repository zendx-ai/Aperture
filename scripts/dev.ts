import { spawn } from 'node:child_process';
import { createServer } from 'vite';
import { fileURLToPath } from 'node:url';

const server = spawn(process.execPath, ['--import',fileURLToPath(import.meta.resolve('tsx')),'src/server/index.ts'], {
  stdio:'inherit',env:{...process.env,APERTURE_DEV_ORIGIN:'http://127.0.0.1:4317'},
});
let vite: Awaited<ReturnType<typeof createServer>> | undefined;
let stopped=false;
const stop=async()=>{if(stopped)return;stopped=true;server.kill('SIGTERM');await vite?.close();};
process.once('SIGINT',()=>void stop());process.once('SIGTERM',()=>void stop());
server.once('exit',()=>{if(!stopped)void stop().then(()=>{process.exitCode=1;});});
try {
  vite=await createServer(); await vite.listen();
  console.log('Aperture development workspace: http://127.0.0.1:4317');
} catch(error){await stop();throw error;}

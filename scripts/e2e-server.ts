import { mkdtemp, rm } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { createServer } from '../src/server/app.js';

const dataDir=await mkdtemp(join(tmpdir(),'aperture-ui-test-'));
const {app}=await createServer({dataDir});
await app.listen({host:'127.0.0.1',port:4320});
let stopping=false;
const stop=async()=>{if(stopping)return;stopping=true;try{await app.close();}finally{await rm(dataDir,{recursive:true,force:true});}};
process.once('SIGINT',()=>void stop().finally(()=>process.exit()));
process.once('SIGTERM',()=>void stop().finally(()=>process.exit()));

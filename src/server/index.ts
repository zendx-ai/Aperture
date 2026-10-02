import { createServer } from './app.js';
import { resolve } from 'node:path';

const dataDir = resolve(process.env.APERTURE_DATA_DIR ?? '.data');
let stopping = false;
const { app } = await createServer({ dataDir, devOrigin: process.env.APERTURE_DEV_ORIGIN });
const stop = async () => {
  if (stopping) return;
  stopping = true;
  await app.close();
};
process.once('SIGINT', () => void stop().finally(() => process.exit()));
process.once('SIGTERM', () => void stop().finally(() => process.exit()));
try {
  const address = await app.listen({ host: '127.0.0.1', port: Number(process.env.APERTURE_PORT ?? 4318) });
  console.log('Aperture is ready at ' + address);
} catch (error) { await stop(); throw error; }

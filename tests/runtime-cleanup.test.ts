import { expect, test } from 'vitest';
import { cleanupWorker } from '../src/runtime/worker';

const missing = (id: string) => Object.assign(new Error('Docker object missing'), { code: 1, stderr: `Error: No such object: ${id}` });

test('Docker inspection transport failure is not treated as proof of absence', async () => {
  await expect(cleanupWorker('inspect-failure', false, async () => {
    throw Object.assign(new Error('Docker unavailable'), { stderr: 'Cannot connect to the Docker daemon' });
  })).rejects.toMatchObject({ code: 'CLEANUP_UNCONFIRMED' });
});

test('failed worker cleanup remains retryable until the owned container is confirmed absent', async () => {
  let exists = true;
  let failing = true;
  const run = async (args: string[]) => {
    if (args[0] === 'inspect') {
      if (!exists) throw missing(args[1]);
      return JSON.stringify({ id: 'immutable-worker-id', session: 'cleanup-retry', running: true });
    }
    if (failing) throw new Error('Injected Docker mutation failure');
    expect(args.at(-1)).toBe('immutable-worker-id');
    if (args[0] === 'rm') exists = false;
    return '';
  };
  await expect(cleanupWorker('cleanup-retry', false, run)).rejects.toMatchObject({ code: 'CLEANUP_UNCONFIRMED' });
  expect(exists).toBe(true);
  failing = false;
  await cleanupWorker('cleanup-retry', false, run);
  expect(exists).toBe(false);
});

test('worker cleanup accepts a lost stop response only when absence is confirmed', async () => {
  let exists = true;
  await cleanupWorker('lost-response', false, async args => {
    if (args[0] === 'inspect') {
      if (!exists) throw missing(args[1]);
      return JSON.stringify({ id: 'owned-id', session: 'lost-response', running: true });
    }
    exists = false;
    throw new Error('Stop succeeded but its response was lost');
  });
  expect(exists).toBe(false);
});

test('a different session label prevents any worker mutation', async () => {
  let mutated = false;
  await expect(cleanupWorker('expected-owner', false, async args => {
    if (args[0] === 'inspect') return JSON.stringify({ id: 'other-id', session: 'other-owner', running: true });
    mutated = true; return '';
  })).rejects.toMatchObject({ code: 'WORKER_OWNERSHIP_ERROR' });
  expect(mutated).toBe(false);
});

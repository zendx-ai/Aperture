import { afterAll, beforeAll, expect, test } from 'vitest';
import { createServer, type Server } from 'node:http';
import { mkdtemp, mkdir, rm } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { createBrowserRuntime } from '../src/runtime/index';
import type { BrowserRuntime, Profile } from '../src/shared/types';

interface InputEventRecord {
  type: string;
  time: number;
  trusted: boolean;
  x?: number;
  y?: number;
  buttons?: number;
  key?: string;
  code?: string;
  shift?: boolean;
  control?: boolean;
  meta?: boolean;
  data?: string | null;
  inputType?: string;
  target?: string;
  deltaX?: number;
  deltaY?: number;
}

let root: string;
let base: string;
let server: Server;
let runtime: BrowserRuntime;
let sequence = 0;
const eventHooks = new Map<string, (event: InputEventRecord) => void>();

// The controlled website records the browser events it actually receives. All
// browser input and inspection use the public runtime interface.
const fixture = `<!doctype html><meta charset="utf-8"><title>Natural input fixture</title>
<style>body{margin:0;min-height:2000px}#target{position:absolute;left:760px;top:480px;width:100px;height:50px}#message{position:absolute;left:80px;top:80px;width:300px}#other{position:absolute;left:80px;top:150px}#multiline{position:absolute;left:80px;top:220px}#events{position:absolute;top:900px}</style>
<button id="target">Target</button><a id="navigate" href="/next" style="position:absolute;left:760px;top:560px">Next document</a>
<form id="form"><label>Message<input id="message"></label><label>Other<input id="other"></label><label>Multiline<textarea id="multiline"></textarea></label><button id="submit" type="submit" tabindex="-1" style="position:absolute;left:80px;top:440px">Submit</button></form>
<output id="submissions">0</output><output id="click-result">Not clicked</output>
<ol id="events"></ol>
<script>
const params=new URLSearchParams(location.search);
document.querySelector('#target').addEventListener('click',()=>{document.querySelector('#click-result').textContent='Remembered';});
if(params.has('below-fold')){
  Object.assign(document.querySelector('#target').style,{top:'1500px',width:'auto',height:'auto',padding:'10px 15px',border:'1px solid #bad0c6',borderRadius:'7px',font:'550 15px/1.6 sans-serif'});
  document.querySelector('#target').textContent='Remember this session';
  // Instrumentation must not intercept the target as the event list grows.
  document.querySelector('#events').style.pointerEvents='none';
}
if(params.has('initial'))for(const id of ['message','multiline'])document.getElementById(id).value=params.get('initial');
if(params.has('shadow')){
  const host=document.createElement('div');host.id='shadow-host';host.style='position:absolute;left:80px;top:350px';document.body.append(host);
  const root=host.attachShadow({mode:'open'});root.innerHTML='<label>Shadow message<input id="shadow-message"></label>';
  const output=document.createElement('output');output.id='shadow-value';document.body.append(output);
  root.querySelector('input').addEventListener('input',event=>{output.textContent=event.target.value});
}
document.querySelector('#form').addEventListener('submit',event=>{event.preventDefault();document.querySelector('#submissions').textContent=String(Number(document.querySelector('#submissions').textContent)+1)});
for(const type of ['pointermove','pointerdown','pointerup','click','keydown','keyup','beforeinput','input','compositionstart','compositionupdate','compositionend','wheel']) {
  document.addEventListener(type,event=>{
    const record={type:event.type,time:event.timeStamp,trusted:event.isTrusted,target:event.target.id};
    if(type.startsWith('pointer')||type==='click')Object.assign(record,{x:event.clientX,y:event.clientY,buttons:event.buttons});
    if(type.startsWith('key'))Object.assign(record,{key:event.key,code:event.code,shift:event.shiftKey,control:event.ctrlKey,meta:event.metaKey});
    if(type==='beforeinput'||type==='input')Object.assign(record,{data:event.data,inputType:event.inputType});
    if(type==='wheel')Object.assign(record,{deltaX:event.deltaX,deltaY:event.deltaY});
    const row=document.createElement('li');row.textContent=JSON.stringify(record);document.querySelector('#events').append(row);
    if(params.get('report')===type)fetch('/event?session='+params.get('session'),{method:'POST',body:JSON.stringify(record)});
    if(params.has('steal-focus')&&type==='input'&&event.target.id==='message')document.querySelector('#other').focus();
    if(params.has('replace-target')&&type==='pointermove'){params.delete('replace-target');document.querySelector('#target').outerHTML='<button id="target">Replacement</button>'}
    if(params.has('pointerdown-nav')&&type==='pointerdown')location.assign('/next');
  },true);
}
</script>`;

beforeAll(async () => {
  root = await mkdtemp(join(tmpdir(), 'aperture-natural-input-'));
  server = createServer((request, response) => {
    const url = new URL(request.url!, 'http://localhost');
    if (url.pathname === '/event') {
      let body = '';
      request.on('data', chunk => { body += chunk; });
      request.on('end', () => {
        eventHooks.get(url.searchParams.get('session') || '')?.(JSON.parse(body) as InputEventRecord);
        response.writeHead(204).end();
      });
      return;
    }
    response.setHeader('Content-Type', 'text/html; charset=utf-8');
    if (url.pathname === '/next') {
      response.end('<!doctype html><title>Click destination</title><p id="destination">Arrived</p>');
      return;
    }
    response.end(fixture);
  });
  await new Promise<void>(resolve => server.listen(0, '127.0.0.1', resolve));
  base = `http://127.0.0.1:${(server.address() as { port: number }).port}`;
  runtime = createBrowserRuntime({ dataDir: root });
});

afterAll(async () => {
  await runtime?.close();
  await new Promise<void>(resolve => server?.close(() => resolve()));
  await rm(root, { recursive: true, force: true });
});

async function launch(interaction: 'natural' | 'instant' = 'natural', query: Record<string, string> = {}, engine: 'chromium' | 'fingerprint' = 'chromium'): Promise<string> {
  const id = `natural-input-${++sequence}`;
  const params = new URLSearchParams({ ...query, session: id });
  const profile: Profile = {
    id, name: 'Input fixture', notes: '', tags: [], color: '#667766', engine, mode: 'persistent',
    locale: 'en-US', timezone: 'UTC', viewport: { width: 1024, height: 768 }, seed: 1000,
    interaction, proxy: null, startUrl: `${base}/?${params}`, allowUnattendedWrites: false,
    createdAt: new Date().toISOString(), updatedAt: new Date().toISOString(), lastUsedAt: null,
  };
  const artifactDir = join(root, 'artifacts');
  const uploadDir = join(root, 'uploads');
  await Promise.all([mkdir(artifactDir, { recursive: true }), mkdir(uploadDir, { recursive: true })]);
  await runtime.launch({ sessionId: id, profile, proxy: null, dataDir: join(root, 'profiles', id), headless: true, artifactDir, uploadDir });
  return id;
}

async function events(id: string): Promise<InputEventRecord[]> {
  const records = await runtime.extract(id, { selector: '#events li', limit: 500 });
  return records.map(record => JSON.parse(record.text) as InputEventRecord);
}

function expectPacedMovement(received: InputEventRecord[]): void {
  const moves = received.filter(event => event.type === 'pointermove');
  const end = moves.at(-1)!;
  const lengths = moves.map((point, index) => {
    const previous = index ? moves[index - 1] : { x: 0, y: 0 };
    return Math.hypot(point.x! - previous.x!, point.y! - previous.y!);
  }).filter(length => length > 0);
  const velocities = moves.slice(1).flatMap((point, index) => {
    const previous = moves[index];
    const elapsed = point.time - previous.time;
    const distance = Math.hypot(point.x! - previous.x!, point.y! - previous.y!);
    return elapsed > 0 && distance > 0 ? [distance / elapsed] : [];
  }).sort((a, b) => a - b);
  const deviations = moves.map(point => Math.abs(end.x! * point.y! - end.y! * point.x!) / Math.hypot(end.x!, end.y!));
  const diagnostic = JSON.stringify({ moveCount: moves.length, lengths, velocities, maxDeviation: Math.max(...deviations), duration: end.time - moves[0].time });
  expect(moves.length, diagnostic).toBeGreaterThan(8);
  // Readiness checks must not teleport to the target before the paced path.
  // Ignore zero-distance samples, so one cannot hide an immediate endpoint jump.
  expect(lengths[0], diagnostic).toBeLessThan(Math.hypot(end.x!, end.y!) * 0.2);
  expect(Math.max(...deviations), diagnostic).toBeGreaterThan(2);
  expect(Math.max(...lengths) / Math.min(...lengths), diagnostic).toBeGreaterThan(2);
  // Compare central samples so a single delayed event or endpoint duplicate
  // cannot establish acceleration; irregular sampling at constant speed fails.
  expect(velocities.length, diagnostic).toBeGreaterThan(6);
  expect(velocities[Math.floor((velocities.length - 1) * 0.9)] / velocities[Math.floor((velocities.length - 1) * 0.1)], diagnostic).toBeGreaterThan(1.5);
  expect(end.time - moves[0].time, diagnostic).toBeGreaterThan(100);
  expect(received.every(event => event.trusted)).toBe(true);
  expect(received.filter(event => event.type === 'click')).toMatchObject([{ target: 'target', buttons: 0 }]);
}

test.each(['click', 'pointer'] as const)('natural %s follows a paced curved path over a long distance', async type => {
  const id = await launch();
  try {
    await runtime.act(id, type === 'click' ? { type, selector: '#target' } : { type, x: 810, y: 505 });
    const received = await events(id);
    expectPacedMovement(received);
  } finally { await runtime.stop(id); }
});

test('natural typing sends physical US keyboard events with Shift, spaces and punctuation', async () => {
  const id = await launch();
  const text = 'aA! z?';
  try {
    await runtime.act(id, { type: 'type', selector: '#message', text });
    const received = await events(id);
    const down = received.filter(event => event.type === 'keydown');
    const up = received.filter(event => event.type === 'keyup');
    expect(down, JSON.stringify(received)).not.toHaveLength(0);
    expect(down.filter(event => event.key !== 'Shift').map(event => ({ key: event.key, code: event.code, shift: event.shift }))).toEqual([
      { key: 'a', code: 'KeyA', shift: false },
      { key: 'A', code: 'KeyA', shift: true },
      { key: '!', code: 'Digit1', shift: true },
      { key: ' ', code: 'Space', shift: false },
      { key: 'z', code: 'KeyZ', shift: false },
      { key: '?', code: 'Slash', shift: true },
    ]);
    expect(down.some(event => event.key === 'Shift' && ['ShiftLeft', 'ShiftRight'].includes(event.code!))).toBe(true);
    expect(up.map(event => event.code).sort()).toEqual(down.map(event => event.code).sort());
    const characterDowns = down.filter(event => event.key !== 'Shift');
    const intervals = characterDowns.slice(1).map((event, index) => event.time - characterDowns[index].time);
    const holds = characterDowns.map(event => up.find(release => release.code === event.code && release.time >= event.time)!.time - event.time);
    const timingSpread = Math.max(Math.max(...intervals) - Math.min(...intervals), Math.max(...holds) - Math.min(...holds));
    // Only reject uniform cadence on this punctuation/word-boundary fixture;
    // these browser timestamps are not a physiological typing benchmark.
    expect(timingSpread, JSON.stringify({ intervals, holds })).toBeGreaterThan(15);
    expect(received.filter(event => event.type === 'input').map(event => event.data).join('')).toBe(text);
    expect(received.every(event => event.trusted)).toBe(true);
    expect((await runtime.observe(id)).elements.find(element => element.name === 'Message')?.value).toBe(text);
    expect((await runtime.verify(id, { selector: '#submissions', text: '0', timeoutMs: 0 })).confirmed).toBe(true);
  } finally { await runtime.stop(id); }
});

test('natural typing holds Shift across uppercase runs and releases every pressed key', async () => {
  const id = await launch();
  const text = 'HELLO WORLD';
  try {
    await runtime.act(id, { type: 'type', selector: '#message', text });
    const received = await events(id);
    const down = received.filter(event => event.type === 'keydown');
    const letters = down.filter(event => /^[A-Z]$/.test(event.key || ''));
    const shiftDown = down.filter(event => event.key === 'Shift');
    expect(letters.map(event => event.key).join('')).toBe('HELLOWORLD');
    expect(letters.every(event => event.shift && event.trusted)).toBe(true);
    expect(shiftDown.length).toBeGreaterThan(0);
    expect(shiftDown.length, JSON.stringify(down)).toBeLessThan(letters.length);
    expect(down.find(event => event.code === 'Space')).toMatchObject({ key: ' ', shift: false });
    expect(down.some(event => event.key === 'CapsLock')).toBe(false);
    expect(received.filter(event => event.type === 'keyup').map(event => event.code).sort()).toEqual(down.map(event => event.code).sort());
    expect(received.filter(event => event.type === 'input').map(event => event.data).join('')).toBe(text);
    expect((await runtime.observe(id)).elements.find(element => element.name === 'Message')?.value).toBe(text);
  } finally { await runtime.stop(id); }
});

test('a natural locator click can navigate to its intended next document', async () => {
  const id = await launch();
  try {
    await runtime.act(id, { type: 'click', selector: '#navigate' });
    expect((await runtime.verify(id, { selector: '#destination', text: 'Arrived' })).confirmed).toBe(true);
    expect((await runtime.observe(id)).title).toBe('Click destination');
  } finally { await runtime.stop(id); }
});

test('replacing a target during natural movement cannot redirect the click', async () => {
  const id = await launch('natural', { 'replace-target': '1' });
  try {
    await expect(runtime.act(id, { type: 'click', selector: '#target' })).rejects.toMatchObject({ code: 'STALE_OBSERVATION' });
    expect((await runtime.verify(id, { selector: '#target', text: 'Replacement', timeoutMs: 0 })).confirmed).toBe(true);
    expect((await events(id)).filter(event => event.type === 'click' || event.type === 'pointerdown')).toHaveLength(0);
  } finally { await runtime.stop(id); }
});

test.each(['click', 'pointer'] as const)('cancelling natural %s drains the pressed mouse button before returning control', async type => {
  const id = await launch('natural', { report: 'pointerdown' });
  const controller = new AbortController();
  let buttonWasPressed = false;
  eventHooks.set(id, () => { buttonWasPressed = true; controller.abort(); });
  try {
    await expect(runtime.act(id, type === 'click' ? { type, selector: '#target' } : { type, x: 810, y: 505 }, controller.signal)).rejects.toMatchObject({ code: 'ACTION_CANCELLED' });
    expect(buttonWasPressed).toBe(true);
    const received = await events(id);
    expect(received.filter(event => event.type === 'pointerdown')).toMatchObject([{ buttons: 1 }]);
    expect(received.filter(event => event.type === 'pointerup')).toMatchObject([{ buttons: 0 }]);
    await new Promise(resolve => setTimeout(resolve, 150));
    expect(await events(id)).toEqual(received);
    eventHooks.delete(id);
    await runtime.act(id, { type: 'pointer', x: 400, y: 200 });
    const following = (await events(id)).slice(received.length);
    expect(following.filter(event => event.type === 'pointermove').every(event => event.buttons === 0)).toBe(true);
    expect(following.filter(event => event.type === 'pointerup')).toMatchObject([{ buttons: 0 }]);
  } finally { eventHooks.delete(id); await runtime.stop(id); }
});

test('natural fill preserves whole Unicode graphemes and literal newlines without submitting the form', async () => {
  const id = await launch('natural', { initial: 'Existing draft 中文' });
  const text = 'é e\u0301 👩🏽‍💻 🇨🇳 中文\nend';
  try {
    await runtime.act(id, { type: 'fill', selector: '#multiline', text });
    const received = await events(id);
    const inserted = received.filter(event => event.type === 'input' && event.data);
    expect(inserted.map(event => event.data)).toEqual(['é', ' ', 'e\u0301', ' ', '👩🏽‍💻', ' ', '🇨🇳', ' ', '中', '文', 'e', 'n', 'd']);
    expect(received.filter(event => event.type === 'input' && event.inputType === 'insertLineBreak')).toHaveLength(1);
    expect(received.filter(event => event.type.startsWith('composition'))).toHaveLength(0);
    expect(received.filter(event => event.type === 'keydown').map(event => event.key)).not.toContain('Enter');
    expect((await runtime.observe(id)).elements.find(element => element.name === 'Multiline')?.value).toBe(text);
    expect((await runtime.verify(id, { selector: '#submissions', text: '0', timeoutMs: 0 })).confirmed).toBe(true);
  } finally { await runtime.stop(id); }
});

test('cancelling after actual Shift keydown releases keys and stops text before returning control', async () => {
  const id = await launch('natural', { report: 'keydown' });
  const controller = new AbortController();
  let shiftWasPressed = false;
  eventHooks.set(id, event => {
    if (event.key === 'Shift') { shiftWasPressed = true; controller.abort(); }
  });
  try {
    await expect(runtime.act(id, { type: 'type', selector: '#message', text: 'ABCD' }, controller.signal)).rejects.toMatchObject({ code: 'ACTION_CANCELLED' });
    expect(shiftWasPressed).toBe(true);
    const received = await events(id);
    const downs = received.filter(event => event.type === 'keydown');
    const ups = received.filter(event => event.type === 'keyup');
    expect(ups.map(event => event.code).sort()).toEqual(downs.map(event => event.code).sort());
    const partial = (await runtime.observe(id)).elements.find(element => element.name === 'Message')?.value || '';
    expect(partial.length).toBeLessThan(4);
    await new Promise(resolve => setTimeout(resolve, 150));
    expect(await events(id)).toEqual(received);
    expect((await runtime.observe(id)).elements.find(element => element.name === 'Message')?.value || '').toBe(partial);
    eventHooks.delete(id);
    await runtime.act(id, { type: 'type', selector: '#message', text: 'b' });
    expect((await runtime.observe(id)).elements.find(element => element.name === 'Message')?.value).toBe(`${partial}b`);
    expect((await events(id)).slice(received.length).filter(event => event.type === 'keydown')).toMatchObject([{ key: 'b', shift: false }]);
  } finally { eventHooks.delete(id); await runtime.stop(id); }
});

test('natural typing stops when the page transfers focus to another field', async () => {
  const id = await launch('natural', { 'steal-focus': '1' });
  try {
    await expect(runtime.act(id, { type: 'type', selector: '#message', text: 'Abcd' })).rejects.toMatchObject({ code: 'STALE_OBSERVATION' });
    const observation = await runtime.observe(id);
    expect(observation.elements.find(element => element.name === 'Message')?.value).toBe('A');
    expect(observation.elements.find(element => element.name === 'Other')?.value || '').toBe('');
    const received = await events(id);
    const downs = received.filter(event => event.type === 'keydown');
    const ups = received.filter(event => event.type === 'keyup');
    expect(ups.map(event => event.code).sort()).toEqual(downs.map(event => event.code).sort());
  } finally { await runtime.stop(id); }
});

test('instant fill remains direct while natural fill dispatches paced keyboard input', async () => {
  const instant = await launch('instant', { initial: 'Existing draft' });
  const natural = await launch('natural', { initial: 'Existing draft' });
  try {
    for (const id of [instant, natural]) await runtime.act(id, { type: 'fill', selector: '#message', text: 'ab' });
    const immediateEvents = await events(instant);
    const pacedEvents = await events(natural);
    expect(immediateEvents.filter(event => event.type === 'input').map(event => event.data)).toEqual(['ab']);
    expect(immediateEvents.filter(event => event.type === 'keydown')).toHaveLength(0);
    expect(pacedEvents.filter(event => event.type === 'input' && event.data !== null).map(event => event.data)).toEqual(['a', 'b']);
    expect(pacedEvents.filter(event => event.type === 'input' && event.inputType?.startsWith('delete'))).toHaveLength(1);
    expect(pacedEvents.filter(event => event.type === 'keydown' && !event.control && !event.meta && ['a', 'b'].includes(event.key!))).toHaveLength(2);
    for (const id of [instant, natural]) expect((await runtime.observe(id)).elements.find(element => element.name === 'Message')?.value).toBe('ab');
  } finally { await runtime.stop(instant); await runtime.stop(natural); }
});

test('natural scrolling varies its wheel increments while conserving the requested distance', async () => {
  const id = await launch();
  try {
    await runtime.act(id, { type: 'scroll', x: 120, y: 600 });
    const received = (await events(id)).filter(event => event.type === 'wheel');
    const increments = received.map(event => event.deltaY!);
    expect(received.length).toBeGreaterThan(2);
    expect(Math.max(...increments) / Math.min(...increments), JSON.stringify(increments)).toBeGreaterThan(1.5);
    expect(received.reduce((sum, event) => sum + event.deltaX!, 0)).toBeCloseTo(120, 1);
    expect(increments.reduce((sum, value) => sum + value, 0)).toBeCloseTo(600, 1);
    expect(received.every(event => event.trusted && event.deltaX! >= 0 && event.deltaY! > 0)).toBe(true);
  } finally { await runtime.stop(id); }
});

test('natural press holds its chord and permits intentional Tab focus and Enter submission', async () => {
  const id = await launch();
  try {
    await runtime.act(id, { type: 'type', selector: '#message', text: '' });
    await runtime.act(id, { type: 'press', key: 'Shift+KeyA' });
    const received = await events(id);
    const down = received.find(event => event.type === 'keydown' && event.code === 'KeyA')!;
    const up = received.find(event => event.type === 'keyup' && event.code === 'KeyA')!;
    expect(down).toMatchObject({ key: 'A', shift: true, trusted: true });
    expect(up.time - down.time, JSON.stringify(received)).toBeGreaterThan(20);
    expect(received.filter(event => event.type === 'keyup').map(event => event.code).sort()).toEqual(received.filter(event => event.type === 'keydown').map(event => event.code).sort());
    expect((await runtime.observe(id)).elements.find(element => element.name === 'Message')?.value).toBe('A');
    await runtime.act(id, { type: 'press', key: 'Tab' });
    expect((await events(id)).find(event => event.type === 'keyup' && event.key === 'Tab')).toMatchObject({ target: 'other' });
    await runtime.act(id, { type: 'press', key: 'Enter' });
    expect((await runtime.verify(id, { selector: '#submissions', text: '1', timeoutMs: 0 })).confirmed).toBe(true);
  } finally { await runtime.stop(id); }
});

test('navigation initiated by a dispatched natural pointer press is accepted', async () => {
  const id = await launch('natural', { 'pointerdown-nav': '1' });
  try {
    await runtime.act(id, { type: 'pointer', x: 810, y: 505 });
    expect((await runtime.verify(id, { selector: '#destination', text: 'Arrived' })).confirmed).toBe(true);
    expect((await runtime.observe(id)).title).toBe('Click destination');
  } finally { await runtime.stop(id); }
});

test('natural input follows focus inside an open shadow root', async () => {
  const id = await launch('natural', { shadow: '1' });
  try {
    await runtime.act(id, { type: 'fill', selector: '#shadow-message', text: 'Shadow A!' });
    expect((await runtime.extract(id, { selector: '#shadow-value' }))[0]?.text).toBe('Shadow A!');
  } finally { await runtime.stop(id); }
});

test.skipIf(process.env.APERTURE_TEST_FINGERPRINT !== '1')('fingerprint natural pointer and US keyboard dispatch real paced browser input', async () => {
  const id = await launch('natural', {}, 'fingerprint');
  try {
    await runtime.act(id, { type: 'pointer', x: 810, y: 505 });
    expectPacedMovement(await events(id));
    await runtime.act(id, { type: 'type', selector: '#message', text: 'aA! z?' });
    const received = await events(id);
    const downs = received.filter(event => event.type === 'keydown');
    expect(downs.filter(event => event.key !== 'Shift').map(event => ({ key: event.key, code: event.code, shift: event.shift }))).toEqual([
      { key: 'a', code: 'KeyA', shift: false }, { key: 'A', code: 'KeyA', shift: true },
      { key: '!', code: 'Digit1', shift: true }, { key: ' ', code: 'Space', shift: false },
      { key: 'z', code: 'KeyZ', shift: false }, { key: '?', code: 'Slash', shift: true },
    ]);
    expect(received.filter(event => event.type === 'keyup').map(event => event.code).sort()).toEqual(downs.map(event => event.code).sort());
    expect(received.every(event => event.trusted)).toBe(true);
    expect((await runtime.observe(id)).elements.find(element => element.name === 'Message')?.value).toBe('aA! z?');
  } finally { await runtime.stop(id); }
}, 90000);

test.skipIf(process.env.APERTURE_TEST_FINGERPRINT !== '1')('fingerprint natural fill uses Linux select-all and preserves complete Unicode graphemes', async () => {
  const id = await launch('natural', { initial: 'Existing draft' }, 'fingerprint');
  const text = 'A e\u0301 👩🏽‍💻 🇨🇳 中文\nend';
  try {
    await runtime.act(id, { type: 'fill', selector: '#multiline', text });
    const received = await events(id);
    expect(received.find(event => event.type === 'keydown' && event.code === 'KeyA' && event.control)).toMatchObject({ meta: false });
    expect(received.filter(event => event.type === 'input' && event.inputType?.startsWith('delete'))).toHaveLength(1);
    expect(received.filter(event => event.type === 'input' && event.data).map(event => event.data)).toEqual(['A', ' ', 'e\u0301', ' ', '👩🏽‍💻', ' ', '🇨🇳', ' ', '中', '文', 'e', 'n', 'd']);
    expect(received.filter(event => event.type.startsWith('composition'))).toHaveLength(0);
    expect((await runtime.observe(id)).elements.find(element => element.name === 'Multiline')?.value).toBe(text);
    expect((await runtime.verify(id, { selector: '#submissions', text: '0', timeoutMs: 0 })).confirmed).toBe(true);
  } finally { await runtime.stop(id); }
}, 90000);

test.skipIf(process.env.APERTURE_TEST_FINGERPRINT !== '1')('fingerprint natural locator click scrolls to a bordered button below the fold', async () => {
  const id = await launch('natural', { 'below-fold': '1' }, 'fingerprint');
  try {
    await runtime.act(id, { type: 'click', selector: '#target' });
    expectPacedMovement(await events(id));
    expect((await runtime.extract(id, { selector: '#click-result' }))[0]?.text).toBe('Remembered');
  } finally { await runtime.stop(id); }
}, 90000);

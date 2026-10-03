import type { ElementHandle, Page } from 'patchright';
import type { BrowserAction } from '../shared/types';

type InputAction = Extract<BrowserAction, { type: 'click' | 'pointer' | 'fill' | 'type' | 'press' | 'scroll' }>;
type Point = { x: number; y: number };
type Button = 'left' | 'right' | 'middle';

export class NaturalInputError extends Error {
  constructor(public code: string, message: string) { super(message); }
}

const between = (min: number, max: number) => min + Math.random() * (max - min);
const clamp = (value: number, min: number, max: number) => Math.max(min, Math.min(max, value));

type DesktopKey = { code: string; shifted: boolean; x: number; y: number; finger: number; hand: 'left' | 'right' | 'thumb' };
const desktopKeys = new Map<string, DesktopKey>();
for (const [y, row] of [
  { plain: '`1234567890-=', shifted: '~!@#$%^&*()_+', offset: 0, codes: ['Backquote', ...Array.from({ length: 9 }, (_, i) => `Digit${i + 1}`), 'Digit0', 'Minus', 'Equal'], fingers: [0, 0, 1, 2, 3, 3, 6, 6, 7, 8, 9, 9, 9] },
  { plain: 'qwertyuiop[]\\', shifted: 'QWERTYUIOP{}|', offset: 1.5, codes: [...'QWERTYUIOP'].map(letter => `Key${letter}`).concat(['BracketLeft', 'BracketRight', 'Backslash']), fingers: [0, 1, 2, 3, 3, 6, 6, 7, 8, 9, 9, 9, 9] },
  { plain: "asdfghjkl;'", shifted: 'ASDFGHJKL:"', offset: 1.75, codes: [...'ASDFGHJKL'].map(letter => `Key${letter}`).concat(['Semicolon', 'Quote']), fingers: [0, 1, 2, 3, 3, 6, 6, 7, 8, 9, 9] },
  { plain: 'zxcvbnm,./', shifted: 'ZXCVBNM<>?', offset: 2.25, codes: [...'ZXCVBNM'].map(letter => `Key${letter}`).concat(['Comma', 'Period', 'Slash']), fingers: [0, 1, 2, 3, 3, 6, 6, 7, 8, 9] },
].entries()) {
  for (let column = 0; column < row.plain.length; column++) {
    const key = { code: row.codes[column], x: row.offset + column, y, finger: row.fingers[column], hand: row.fingers[column] < 5 ? 'left' as const : 'right' as const };
    desktopKeys.set(row.plain[column], { ...key, shifted: false });
    desktopKeys.set(row.shifted[column], { ...key, shifted: true });
  }
}
desktopKeys.set(' ', { code: 'Space', shifted: false, x: 6, y: 4, finger: 4, hand: 'thumb' });
const graphemes = new Intl.Segmenter(undefined, { granularity: 'grapheme' });

/** Timing and cursor state belong to the page, independently of profile identity. */
export class NaturalInput {
  private cursor: Point = { x: 0, y: 0 };

  constructor(private page: Page, private documentRevision: () => number, private macKeyboard = false) {}

  async act(action: InputAction, element?: ElementHandle, signal?: AbortSignal): Promise<void> {
    const revision = this.documentRevision();
    let focus: ElementHandle | undefined;
    let disposeFocus: (() => Promise<void>) | undefined;
    let dispatched = false;
    const pressed = new Set<string>();
    const check = () => {
      if (signal?.aborted) throw new NaturalInputError('ACTION_CANCELLED', 'Browser input was cancelled. Inspect the page before continuing.');
      if (!dispatched && (this.page.isClosed() || revision !== this.documentRevision())) throw new NaturalInputError('STALE_OBSERVATION', 'The page changed during input. Observe the selected page again.');
    };
    const validateFocus = async () => {
      check();
      if (focus && !dispatched && !await focus.evaluate(node => {
        let active = document.activeElement;
        while (active?.shadowRoot?.activeElement) active = active.shadowRoot.activeElement;
        return node.isConnected && (active === node || node.contains(active));
      }).catch(() => false)) throw new NaturalInputError('STALE_OBSERVATION', 'Input focus changed while typing. Observe the page before continuing.');
      check();
    };
    const delay = async (ms: number) => {
      const deadline = performance.now() + ms;
      do {
        await validateFocus();
        await new Promise<void>((resolve, reject) => {
          const cancelled = () => {
            clearTimeout(timer);
            signal?.removeEventListener('abort', cancelled);
            reject(new NaturalInputError('ACTION_CANCELLED', 'Browser input was cancelled.'));
          };
          const timer = setTimeout(() => { signal?.removeEventListener('abort', cancelled); resolve(); }, Math.min(40, Math.max(0, deadline - performance.now())));
          signal?.addEventListener('abort', cancelled, { once: true });
          if (signal?.aborted) cancelled();
        });
        await validateFocus();
      } while (performance.now() < deadline);
    };
    const down = async (key: string) => {
      await validateFocus();
      pressed.add(key);
      await this.page.keyboard.down(key);
    };
    const up = async (key: string) => {
      await this.page.keyboard.up(key);
      pressed.delete(key);
    };
    const tap = async (key: string, hold: number) => {
      await down(key);
      await delay(hold);
      await up(key);
    };
    let heldButton: Button | undefined;
    try {
      check();
      if (action.type === 'click') {
        if (!element) throw new NaturalInputError('TARGET_NOT_FOUND', 'Choose an element before clicking.');
        // A trial click itself moves the protocol cursor. Prepare visibility and
        // scroll position without it; the final element click checks hit targets.
        await element.waitForElementState('visible', { timeout: 1500 });
        check();
        await element.waitForElementState('enabled', { timeout: 1500 });
        check();
        await element.scrollIntoViewIfNeeded({ timeout: 1500 });
        check();
        const fraction = { x: between(0.35, 0.65), y: between(0.35, 0.65) };
        let position: Point | undefined;
        for (let attempt = 0; attempt < 3; attempt++) {
          const box = await element.boundingBox();
          if (!box) throw new NaturalInputError('STALE_OBSERVATION', 'The click target is no longer visible. Observe the page again.');
          const border = await element.evaluate(node => ({ x: (node as HTMLElement).clientLeft || 0, y: (node as HTMLElement).clientTop || 0 }));
          const viewport = this.page.viewportSize();
          const point = { x: box.x + box.width * fraction.x, y: box.y + box.height * fraction.y };
          if (viewport) {
            point.x = clamp(point.x, Math.max(0, box.x + 1), Math.min(viewport.width - 1, box.x + box.width - 1));
            point.y = clamp(point.y, Math.max(0, box.y + 1), Math.min(viewport.height - 1, box.y + box.height - 1));
          }
          position = { x: point.x - box.x - border.x, y: point.y - box.y - border.y };
          await this.move({ x: box.x + border.x + position.x, y: box.y + border.y + position.y }, Math.min(box.width, box.height), check, delay);
          check();
          const current = await element.boundingBox();
          if (current && Math.abs(current.x - box.x) < 1 && Math.abs(current.y - box.y) < 1 && Math.abs(current.width - box.width) < 1 && Math.abs(current.height - box.height) < 1) break;
          if (attempt === 2) throw new NaturalInputError('STALE_OBSERVATION', 'The target kept moving during input. Observe the page again.');
        }
        check();
        heldButton = 'left';
        // Keep the actual element-targeted click: layout or overlays can change
        // after motion, so motion alone never authorizes a coordinate click.
        await element.click({ position, delay: between(42, 108), timeout: 1500, noWaitAfter: true });
        heldButton = undefined;
      } else if (action.type === 'pointer') {
        const destination = { x: action.x, y: action.y };
        await this.move(destination, 18, check, delay);
        check();
        heldButton = action.button || 'left';
        await this.page.mouse.down({ button: heldButton });
        dispatched = true;
        await delay(between(42, 108));
        await this.page.mouse.up({ button: heldButton });
        heldButton = undefined;
      } else if (action.type === 'press') {
        const handle = await this.page.evaluateHandle(() => {
          let active = document.activeElement;
          while (active?.shadowRoot?.activeElement) active = active.shadowRoot.activeElement;
          return active;
        });
        focus = handle.asElement() || undefined;
        disposeFocus = () => handle.dispose();
        const keys: string[] = [];
        let building = '';
        for (const character of action.key) {
          if (character === '+' && building) { keys.push(building); building = ''; }
          else building += character;
        }
        keys.push(building);
        const resolved = keys.map(key => key === 'ControlOrMeta' ? this.macKeyboard ? 'Meta' : 'Control' : key);
        for (const key of resolved.slice(0, -1)) { await down(key); await delay(between(10, 31)); }
        const key = resolved[resolved.length - 1];
        await down(key);
        // Enter and Tab may deliberately navigate or transfer focus. After the
        // final keydown only the matching releases remain; revocation still wins.
        dispatched = true;
        await delay(between(42, 106));
        await up(key);
        for (const modifier of resolved.slice(0, -1).reverse()) await up(modifier);
      } else if (action.type === 'scroll') {
        const x = action.x || 0;
        const distance = Math.hypot(x, action.y);
        if (!distance) return;
        const count = clamp(Math.ceil(distance / between(65, 115)), 3, 28);
        const weights = Array.from({ length: count }, (_, index) => (0.12 + Math.sin(Math.PI * (index + 0.5) / count) ** between(1.1, 1.8)) * between(0.85, 1.15));
        const total = weights.reduce((sum, value) => sum + value, 0);
        let sentX = 0;
        let sentY = 0;
        for (let index = 0; index < count; index++) {
          await delay(between(17, 43));
          const dx = index === count - 1 ? x - sentX : x * weights[index] / total;
          const dy = index === count - 1 ? action.y - sentY : action.y * weights[index] / total;
          check();
          await this.page.mouse.wheel(dx, dy);
          sentX += dx;
          sentY += dy;
        }
        // Wheel dispatch is acknowledged before the browser applies scrolling.
        await delay(between(32, 58));
      } else {
        if (!element) throw new NaturalInputError('TARGET_NOT_FOUND', 'Choose an editable element before typing.');
        await element.waitForElementState('visible', { timeout: 1500 });
        check();
        await element.waitForElementState('editable', { timeout: 1500 });
        check();
        // Browser-specific structured inputs retain their native fill semantics.
        const structured = await element.evaluate(node => (node as Element).tagName === 'INPUT' && ['date', 'datetime-local', 'month', 'range', 'time', 'week', 'color'].includes((node as HTMLInputElement).type));
        if (structured && action.type === 'fill') { check(); await element.fill(action.text, { timeout: 1500 }); return; }
        await element.focus();
        focus = element;
        await validateFocus();
        if (action.type === 'fill') {
          const modifier = this.macKeyboard ? 'Meta' : 'Control';
          await down(modifier);
          await delay(between(16, 38));
          await tap('KeyA', between(28, 63));
          await up(modifier);
          await delay(between(28, 70));
          await tap('Backspace', between(35, 77));
        }
        let previous: DesktopKey | undefined;
        let previousText = '';
        let tempo = between(72, 113);
        let heldShift: 'ShiftLeft' | 'ShiftRight' | undefined;
        for (const { segment } of graphemes.segment(action.text)) {
          const key = desktopKeys.get(segment);
          const pinkyConflict = (heldShift === 'ShiftLeft' && key?.finger === 0) || (heldShift === 'ShiftRight' && key?.finger === 9);
          if (heldShift && (!key?.shifted || pinkyConflict)) {
            await delay(between(9, 28));
            await up(heldShift);
            heldShift = undefined;
          }
          // Correlated local tempo, a modest reach/finger cost, and pauses at
          // word boundaries. This is a US-QWERTY heuristic, not an IME model.
          tempo = tempo * 0.82 + between(70, 115) * 0.18;
          let flight = tempo * between(0.25, 0.52);
          if (key && previous && key.hand !== 'thumb' && previous.hand !== 'thumb') {
            const reach = Math.hypot(key.x - previous.x, key.y - previous.y);
            flight += key.hand === previous.hand ? Math.min(28, reach * 5) + (key.finger === previous.finger ? 17 : 0) : -5;
          }
          if (/\s/u.test(previousText)) flight += between(55, 145);
          if (/[.!?,;:]$/u.test(previousText)) flight += between(90, 245);
          await delay(Math.max(12, flight));
          if (key) {
            if (key.shifted && !heldShift) {
              heldShift = key.hand === 'left' ? 'ShiftRight' : 'ShiftLeft';
              await down(heldShift);
              await delay(between(14, 42));
            }
            await tap(key.code, tempo * between(0.43, 0.82));
          } else {
            await validateFocus();
            // Insert one complete grapheme. Literal newline/tab must not become
            // Enter/Tab commands that submit a form or leave the target.
            await this.page.keyboard.insertText(segment);
            await delay(tempo * between(0.5, 1.05));
          }
          previous = key;
          previousText = segment;
        }
        if (heldShift) { await delay(between(9, 28)); await up(heldShift); }
      }
    } catch (error) {
      if (element && !signal?.aborted && !await element.evaluate(node => node.isConnected).catch(() => false)) throw new NaturalInputError('STALE_OBSERVATION', 'The input target was replaced or its document changed. Observe the page again.');
      throw error;
    } finally {
      // Cleanup precedes return to the coordinator, including a revoked lease.
      if (heldButton) await this.page.mouse.up({ button: heldButton }).catch(() => {});
      for (const key of [...pressed].reverse()) await this.page.keyboard.up(key).catch(() => {});
      await disposeFocus?.().catch(() => {});
    }
    // A completed click may deliberately navigate. Only cancellation can revoke
    // that completed dispatch; typing must still retain its document and focus.
    if (action.type === 'type' || action.type === 'fill') await validateFocus();
    else if (signal?.aborted) throw new NaturalInputError('ACTION_CANCELLED', 'Browser input was cancelled.');
  }

  private async move(destination: Point, width: number, check: () => void, delay: (ms: number) => Promise<void>): Promise<void> {
    const start = { ...this.cursor };
    const dx = destination.x - start.x;
    const dy = destination.y - start.y;
    const distance = Math.hypot(dx, dy);
    const viewport = this.page.viewportSize();
    if (viewport && (destination.x < 0 || destination.y < 0 || destination.x >= viewport.width || destination.y >= viewport.height)) throw new NaturalInputError('TARGET_NOT_FOUND', 'The pointer position is outside the visible page. Inspect the current viewport before clicking.');
    if (distance < 0.5) return;
    // Fitts-like distance/target-width scaling and minimum-jerk timing are
    // bounded heuristics, not a fitted model of a particular person's hand.
    const duration = clamp((90 + 95 * Math.log2(1 + distance / Math.max(8, width))) * between(0.83, 1.2), 110, 1000);
    const bend = Math.min(90, distance * between(0.045, 0.13)) * (Math.random() < 0.5 ? -1 : 1);
    const firstAlong = between(0.2, 0.4);
    const secondAlong = between(0.6, 0.8);
    const secondBend = bend * between(0.5, 1);
    const first = { x: start.x + dx * firstAlong - dy / distance * bend, y: start.y + dy * firstAlong + dx / distance * bend };
    const second = { x: start.x + dx * secondAlong - dy / distance * secondBend, y: start.y + dy * secondAlong + dx / distance * secondBend };
    const started = performance.now();
    for (let sample = 0; sample < 100; sample++) {
      await delay(Math.min(between(9, 20), Math.max(0, duration - (performance.now() - started))));
      const elapsed = clamp((performance.now() - started) / duration, 0, 1);
      const progress = elapsed ** 3 * (10 - 15 * elapsed + 6 * elapsed ** 2);
      const inverse = 1 - progress;
      const point = elapsed === 1 || sample === 99 ? { ...destination } : {
        x: inverse ** 3 * start.x + 3 * inverse ** 2 * progress * first.x + 3 * inverse * progress ** 2 * second.x + progress ** 3 * destination.x,
        y: inverse ** 3 * start.y + 3 * inverse ** 2 * progress * first.y + 3 * inverse * progress ** 2 * second.y + progress ** 3 * destination.y,
      };
      if (viewport) { point.x = clamp(point.x, 0, viewport.width - 1); point.y = clamp(point.y, 0, viewport.height - 1); }
      check();
      await this.page.mouse.move(point.x, point.y);
      this.cursor = point;
      if (elapsed === 1) return;
    }
  }
}

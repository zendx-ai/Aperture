import { expect, test } from 'vitest';
import { publicUrl, redactUrlCredentialsInText } from '../src/shared/url';

test.each([
  ['https://user:password@host.test/path?q=a%2Fb&repeat=1&repeat=2#section', 'https://host.test/path?q=a%2Fb&repeat=1&repeat=2#section'],
  ['https://username-only@host.test/', 'https://host.test/'],
  ['https://:password-only@host.test/', 'https://host.test/'],
  ['https://us%40er:pa%3Ass@[::1]:8000/path', 'https://[::1]:8000/path'],
  ['HTTP://user:password@Example.Test:80/a%2Fb?query=a+b#Section', 'HTTP://Example.Test:80/a%2Fb?query=a+b#Section'],
  ['//user:password@host.test/path', '//host.test/path'],
  ['http://user:password@host.test\\@path', 'http://host.test\\@path'],
  ['http://user:password@host.test:invalid/path', 'http://host.test:invalid/path'],
  ['https://user:password@host.test/path?next=https://nested:retain@source.test/reference', 'https://host.test/path?next=https://nested:retain@source.test/reference'],
])('public URLs omit userinfo and preserve the remaining address: %s', (value, expected) => {
  expect(publicUrl(value)).toBe(expected);
});

test.each([
  'about:blank',
  'https://Example.Test:443/a%2Fb?query=a+b&query=%20#Section',
  'https://host.test/path?next=https://nested:retain@source.test/reference',
  'mailto:person@example.test',
  'http://host.test\\@path',
  'A record with username:password text and person@example.test',
])('credential-free URL projections preserve the original value: %s', value => {
  expect(publicUrl(value)).toBe(value);
});

test('diagnostic redaction removes each URL authority without rewriting query values or ordinary text', () => {
  const message = 'Failed at "https://username-only@host.test/path?next=https://nested:retain@source.test/ref#section" and https://o\'neil:password@[::1]:8000/path. Ordinary username:password and person@example.test remain.';
  expect(redactUrlCredentialsInText(message)).toBe('Failed at "https://host.test/path?next=https://nested:retain@source.test/ref#section" and https://[::1]:8000/path. Ordinary username:password and person@example.test remain.');
});

test('diagnostic redaction handles malformed URLs and long credentials before caller truncation', () => {
  const message = `Failed at https://user:${'password'.repeat(100)}@host.test:invalid/path`;
  expect(redactUrlCredentialsInText(message)).toBe('Failed at https://host.test:invalid/path');
});

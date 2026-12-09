#!/usr/bin/env node
import { existsSync, readFileSync, readdirSync, statSync } from 'node:fs';
import { dirname, extname, isAbsolute, relative, resolve } from 'node:path';

if (process.argv.length > 2) {
  console.error('Usage: node scripts/check-docs.mjs');
  process.exit(2);
}
const root = process.cwd();
const errors = [];
const report = (file, message) => errors.push(`${relative(root, file)}: ${message}`);
const read = (path) => readFileSync(path, 'utf8');
const withoutFences = (text) => text.replace(/^\s*(`{3,}|~{3,})[^\n]*\n[\s\S]*?^\s*\1\s*$/gm, '');
const slug = (text) => text.toLowerCase().replace(/<[^>]+>/g, '').replace(/[^\p{L}\p{N}\s_-]/gu, '').replace(/\s/g, '-');

function walk(directory) {
  if (!existsSync(directory)) return [];
  return readdirSync(directory, { withFileTypes: true }).flatMap((entry) => {
    const path = resolve(directory, entry.name);
    if (entry.isDirectory()) return walk(path);
    return entry.isFile() && /\.(md|html)$/.test(entry.name) ? [path] : [];
  });
}

const files = [
  ...['README.md', 'AGENTS.md', 'CONTEXT.md', 'PRODUCT.md', 'DESIGN.md', 'THIRD_PARTY_NOTICES.md'].map((p) => resolve(root, p)),
  ...walk(resolve(root, 'docs')),
  ...walk(resolve(root, 'engine')),
  ...walk(resolve(root, 'docker')),
  ...walk(resolve(root, 'tests/external')),
  ...walk(resolve(root, '.scratch/aperture-documentation')),
];
let scripts = {};
try { scripts = JSON.parse(read(resolve(root, 'package.json'))).scripts ?? {}; }
catch (error) { report(resolve(root, 'package.json'), `cannot read scripts: ${error.message}`); }

function fragments(file) {
  const text = withoutFences(read(file));
  const ids = new Set([...text.matchAll(/\bid\s*=\s*["']([^"']+)["']/g)].map((m) => m[1]));
  const counts = new Map();
  if (extname(file) === '.md') {
    for (const match of text.matchAll(/^#{1,6}\s+(.+?)\s*#*$/gm)) {
      const base = slug(match[1]);
      const count = counts.get(base) ?? 0;
      ids.add(base + (count ? `-${count}` : ''));
      counts.set(base, count + 1);
    }
  }
  return ids;
}

const fragmentCache = new Map();
function checkTarget(file, raw) {
  const target = raw.replace(/^<|>$/g, '').replace(/\\([()])/g, '$1').replace(/&amp;/g, '&');
  if (!target || /^[a-z][a-z\d+.-]*:/i.test(target) || target.startsWith('//')) return;
  const [pathAndQuery, fragment] = target.split('#', 2);
  let path;
  let id;
  try {
    path = decodeURIComponent(pathAndQuery.split('?', 1)[0]);
    id = fragment && decodeURIComponent(fragment);
  } catch { report(file, `invalid URL encoding: ${raw}`); return; }
  if (isAbsolute(path)) { report(file, `non-portable absolute target: ${raw}`); return; }
  const destination = path ? resolve(dirname(file), path) : file;
  if (!existsSync(destination)) { report(file, `missing target: ${raw}`); return; }
  if (!id || !/\.(md|html)$/.test(destination) || !statSync(destination).isFile()) return;
  if (!fragmentCache.has(destination)) fragmentCache.set(destination, fragments(destination));
  if (!fragmentCache.get(destination).has(id)) report(file, `missing fragment: ${raw}`);
}

for (const file of files) {
  if (!existsSync(file)) { report(file, 'required document is missing'); continue; }
  const text = read(file);
  const body = extname(file) === '.md' ? withoutFences(text) : text;
  for (const match of body.matchAll(/!?\[[^\]]*\]\((<[^>]+>|[^\s)]+)(?:\s+["'][^\n]*?["'])?\)/g)) checkTarget(file, match[1]);
  for (const match of body.matchAll(/^\s*\[[^\]]+\]:\s*(<[^>]+>|\S+)/gm)) checkTarget(file, match[1]);
  for (const match of body.matchAll(/\b(?:href|src)\s*=\s*["']([^"']+)["']/g)) checkTarget(file, match[1]);
  for (const match of text.matchAll(/\bnpm run ([a-z][\w:-]*)/g)) {
    if (!(match[1] in scripts)) report(file, `unknown npm script: ${match[1]}`);
  }
}

if (errors.length) {
  for (const error of errors) console.error(error);
  console.error(`Documentation check failed: ${errors.length} issue(s).`);
  process.exitCode = 1;
} else {
  console.log(`Documentation OK: ${files.length} files; local targets/fragments; npm scripts.`);
}

#!/usr/bin/env node
import { existsSync, readFileSync, readdirSync, statSync } from 'node:fs';
import { dirname, extname, isAbsolute, relative, resolve } from 'node:path';

const args = process.argv.slice(2);
if (args.length && (args.length !== 2 || args[0] !== '--root')) {
  console.error('Usage: node scripts/check-docs.mjs [--root CHECKOUT]');
  process.exit(2);
}
const root = resolve(args[1] ?? process.cwd());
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

const contractFile = resolve(root, 'internal/domain/commands.go');
const referenceFile = resolve(root, 'docs/reference/commands.md');
let commands = [];
let actions = [];
let mcpTools = [];
let rows = new Set();
try {
  const contract = read(contractFile);
  const variants = (name) => {
    const block = contract.match(new RegExp(`var ${name} = map\\[string\\]string\\{([\\s\\S]*?)\\n\\}`));
    if (!block) throw new Error(`cannot locate ${name}; update the source reader for the changed contract format`);
    return [...block[1].matchAll(/"([^"]+)"\s*:/g)].map((m) => m[1]);
  };
  commands = variants('commandFields');
  actions = variants('actionFields');
  rows = new Set([...read(referenceFile).matchAll(/^\|\s*`([^`]+)`\s*\|/gm)].map((m) => m[1]));
  for (const name of [...commands, ...actions]) {
    if (!rows.has(name)) report(referenceFile, `missing command/action row: ${name}`);
  }
} catch (error) { report(referenceFile, `cannot verify contract coverage: ${error.message}`); }

try {
  const source = read(resolve(root, 'internal/agent/mcp.go'));
  mcpTools = [...source.matchAll(/\btool\(\s*"(aperture_[^"]+)"/g)].map((m) => m[1]);
  if (!mcpTools.length) throw new Error('cannot locate registered tools; update the source reader for the changed adapter format');
  for (const name of mcpTools) {
    if (!rows.has(name)) report(referenceFile, `missing MCP tool row: ${name}`);
  }
} catch (error) { report(referenceFile, `cannot verify MCP coverage: ${error.message}`); }

if (errors.length) {
  for (const error of errors) console.error(error);
  console.error(`Documentation check failed: ${errors.length} issue(s).`);
  process.exitCode = 1;
} else {
  console.log(`Documentation OK: ${files.length} files; local targets/fragments; npm scripts; ${commands.length} commands, ${actions.length} actions and ${mcpTools.length} MCP tools covered.`);
}

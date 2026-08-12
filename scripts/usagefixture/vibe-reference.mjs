import { createHash } from 'node:crypto';
import { existsSync, statSync } from 'node:fs';
import { join, resolve } from 'node:path';
import { pathToFileURL } from 'node:url';

const options = parseOptions(process.argv.slice(2));
validateDirectory(options.repo, 'vibe-usage repository');
validateDirectory(options.source, 'fixture source');
process.env.VIBE_USAGE_CLAUDE_DIRS ||= join(options.source, 'claude');
process.env.CODEX_HOME ||= join(options.source, 'codex');
process.env.VIBE_USAGE_CODEX_CACHE = '0';

const claudeModule = await importModule(options.repo, 'claude-code.js');
const codexModule = await importModule(options.repo, 'codex.js');
const codexExtraHome = process.env.VIBE_USAGE_CODEX_EXTRA_HOME || undefined;
const [claude, codex] = await Promise.all([
  claudeModule.parse(),
  codexModule.parse({ codexExtraHome }),
]);
const result = {
  schemaVersion: 1,
  idFormat: 'vibe-usage-session-hash-sha256-16',
  sessions: {
    'claude-code': sortedSessionHashes(claude.sessions),
    codex: sortedSessionHashes(codex.sessions),
  },
};
process.stdout.write(`${JSON.stringify(result)}\n`);

function parseOptions(args) {
  const values = {};
  for (let index = 0; index < args.length; index += 2) {
    const key = args[index];
    const value = args[index + 1];
    if (!key?.startsWith('--') || !value || values[key]) throw new Error('expected one --repo and one --source');
    values[key] = resolve(value);
  }
  if (!values['--repo'] || !values['--source'] || Object.keys(values).length !== 2) {
    throw new Error('usage: vibe-reference.mjs --repo VIBE_USAGE_REPO --source FIXTURE_SOURCE');
  }
  return { repo: values['--repo'], source: values['--source'] };
}

function validateDirectory(path, label) {
  if (!existsSync(path) || !statSync(path).isDirectory()) throw new Error(`${label} is missing`);
}

async function importModule(repo, name) {
  const path = join(repo, 'src', 'parsers', name);
  if (!existsSync(path)) throw new Error(`vibe-usage parser ${name} is missing`);
  return import(pathToFileURL(path).href);
}

function sortedSessionHashes(sessions = []) {
  const values = new Set();
  for (const session of sessions) {
    const value = session?.sessionHash;
    if (typeof value !== 'string' || !/^[a-f0-9]{16}$/.test(value)) continue;
    values.add(value);
  }
  return [...values].sort();
}

export function vibeHash(nativeID) {
  return createHash('sha256').update(nativeID).digest('hex').slice(0, 16);
}

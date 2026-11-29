#!/usr/bin/env node
// Regression (sw-bk47): under `set -o pipefail`, `writer | grep -q PATTERN` can fail although the
// pattern was found. grep -q exits at its first match; a writer still writing gets SIGPIPE, and the
// pipeline's status is the writer's 141. Under load this made findings-ledger refuse a roast report
// ("not a roast report") about once in 400 reads. A script that runs under pipefail feeds grep -q a
// here-string or a process substitution instead, so only grep's own status counts.
import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '../..');
const files = [];
const walk = dir => {
  for (const e of fs.readdirSync(dir, { withFileTypes: true })) {
    const p = path.join(dir, e.name);
    if (e.isDirectory()) walk(p);
    else if (e.isFile()) files.push(p);
  }
};
for (const skill of fs.readdirSync(path.join(root, 'skills'))) {
  const scripts = path.join(root, 'skills', skill, 'scripts');
  if (fs.existsSync(scripts)) walk(scripts);
}
const offenders = [];
for (const f of files) {
  const text = fs.readFileSync(f, 'utf8');
  if (!/^\s*set\s+-[A-Za-z]*o\s+pipefail|^\s*set\s+-o\s+pipefail/m.test(text)) continue;
  text.split('\n').forEach((line, i) => {
    if (/^\s*#/.test(line)) return;
    if (/\|\s*grep\s+(-[A-Za-z]*q[A-Za-z]*|--quiet)\b/.test(line)) offenders.push(`${path.relative(root, f)}:${i + 1}: ${line.trim()}`);
  });
}
if (offenders.length) {
  console.error(`FAIL a pipefail script pipes into grep -q (feed it a here-string or <(...) instead):\n  ${offenders.join('\n  ')}`);
  process.exit(1);
}
console.log(`PASS no pipefail script pipes into grep -q (${files.length} script files checked)`);

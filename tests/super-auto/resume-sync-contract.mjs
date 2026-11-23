// Mechanical check for idempotent amendment filing after the spec commit.
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';

const resume = readFileSync(new URL('../../skills/super-auto/resume.md', import.meta.url), 'utf8');
const bullet = state => resume.match(new RegExp('^- `' + state + '`:[^\\n]*', 'm'))?.[0] ?? '';

assert.match(bullet('amend-checked'), /continue at that bullet/);
assert.match(bullet('specs-committed'), /file only .*titles are missing.*sp:redesign-<loop>-<K>/);
assert.doesNotMatch(bullet('specs-committed'), /Key Abstractions sync/i);
console.log('PASS amendment resume files only missing items after the spec commit');

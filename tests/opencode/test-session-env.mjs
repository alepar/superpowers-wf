// The plugin's shell.env hook exports the calling session and its parent
// session to every bash command. OpenCode merges the hook's overlay over its
// own process environment ({...process.env, ...hook.env}), which may carry
// another OpenCode's values, so the merged environment is what is checked.
import { pathToFileURL } from 'url';

const [, , pluginPath] = process.argv;
if (!pluginPath) {
  console.error('Usage: node test-session-env.mjs PLUGIN_PATH');
  process.exit(2);
}

const parents = { ses_child: 'ses_coord', ses_coord: undefined };
let lookups = 0;
const client = {
  session: {
    get: async ({ path }) => {
      lookups += 1;
      if (path.id === 'ses_broken') throw new Error('server unavailable');
      if (path.id === 'ses_missing') return { error: { name: 'NotFound' } };
      return { data: { id: path.id, parentID: parents[path.id] } };
    },
  },
};

const mod = await import(pathToFileURL(pluginPath).href);
const plugin = await mod.SuperpowersPlugin({ client, directory: '.' });
const hook = plugin['shell.env'];
if (typeof hook !== 'function') throw new Error('plugin has no shell.env hook');

// An OpenCode started from another OpenCode's task shell inherits its
// session variables.
const inherited = { PATH: '/bin', OPENCODE: '1', OPENCODE_SESSION_ID: 'ses_outer_child', OPENCODE_PARENT_SESSION_ID: 'ses_outer_coord' };

async function mergedFor(sessionID) {
  const output = { env: {} };
  await hook({ cwd: '.', sessionID, callID: 'call_1' }, output);
  const merged = { ...inherited, ...output.env };
  return { session: merged.OPENCODE_SESSION_ID, parent: merged.OPENCODE_PARENT_SESSION_ID };
}

const expect = (name, got, want) => {
  if (JSON.stringify(got) !== JSON.stringify(want)) {
    throw new Error(`${name}: got ${JSON.stringify(got)}, want ${JSON.stringify(want)}`);
  }
};

expect('a root session clears an inherited parent', await mergedFor('ses_coord'), { session: 'ses_coord', parent: '' });
expect('a child names its parent', await mergedFor('ses_child'), { session: 'ses_child', parent: 'ses_coord' });
expect('a lookup error is unknown, never a root', await mergedFor('ses_broken'), { session: 'ses_broken', parent: 'unknown' });
expect('a lookup without data is unknown', await mergedFor('ses_missing'), { session: 'ses_missing', parent: 'unknown' });
expect('no session (a PTY) leaves the environment alone', await mergedFor(undefined), { session: 'ses_outer_child', parent: 'ses_outer_coord' });

const before = lookups;
await mergedFor('ses_child');
await mergedFor('ses_coord');
if (lookups !== before) throw new Error(`a verified session is looked up again (${lookups - before} more lookups)`);
await mergedFor('ses_broken');
if (lookups !== before + 1) throw new Error('a failed lookup must be retried, not cached');
console.log('  [PASS] shell.env sets the session and its parent over any inherited values, once per session');

// The plugin's shell.env hook exports the calling session, and a task
// subagent's parent session, to every bash command.
import { pathToFileURL } from 'url';

const [, , pluginPath] = process.argv;
if (!pluginPath) {
  console.error('Usage: node test-session-env.mjs PLUGIN_PATH');
  process.exit(2);
}

const parents = { ses_child: 'ses_coord', ses_coord: undefined };
const client = {
  session: {
    get: async ({ path }) => {
      if (path.id === 'ses_broken') throw new Error('server unavailable');
      return { data: { id: path.id, parentID: parents[path.id] } };
    },
  },
};

const mod = await import(pathToFileURL(pluginPath).href);
const plugin = await mod.SuperpowersPlugin({ client, directory: '.' });
const hook = plugin['shell.env'];
if (typeof hook !== 'function') throw new Error('plugin has no shell.env hook');

async function envFor(sessionID) {
  const output = { env: {} };
  await hook({ cwd: '.', sessionID, callID: 'call_1' }, output);
  return output.env;
}

const expect = (name, got, want) => {
  if (JSON.stringify(got) !== JSON.stringify(want)) {
    throw new Error(`${name}: got ${JSON.stringify(got)}, want ${JSON.stringify(want)}`);
  }
};

expect('coordinator', await envFor('ses_coord'), { OPENCODE_SESSION_ID: 'ses_coord' });
expect('child', await envFor('ses_child'), { OPENCODE_SESSION_ID: 'ses_child', OPENCODE_PARENT_SESSION_ID: 'ses_coord' });
expect('lookup failure', await envFor('ses_broken'), { OPENCODE_SESSION_ID: 'ses_broken' });
expect('no session (a PTY)', await envFor(undefined), {});
console.log('  [PASS] shell.env exports the session and a subagent\'s parent');

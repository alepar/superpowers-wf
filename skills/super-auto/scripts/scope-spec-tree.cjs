// Committed run specs at HEAD, for the scope grader's spec projection.
// Usage: node scope-spec-tree.cjs <spec-dir> <byte-limit>, run in the worktree.
// Prints {head, specs}: every regular .md blob under <spec-dir> at HEAD,
// base64-encoded and keyed by its repository path. Exits nonzero when their
// total size exceeds <byte-limit>.
const {execFileSync} = require("node:child_process")
const dir = process.argv[2], limit = Number(process.argv[3])
const git = (...args) => execFileSync("git", args, {maxBuffer: limit, stdio: ['ignore', 'pipe', 'pipe']})
const head = git("rev-parse", "--verify", "HEAD").toString().trim()
const list = git("ls-tree", "-r", "-z", "--full-tree", head, "--", dir).toString("utf8")
const specs = Object.create(null)
let size = 0
for (const entry of list.split("\0")) {
  const pos = entry.indexOf("\t")
  const [mode, type, object] = entry.slice(0, pos).split(" ")
  if (pos < 0 || type !== "blob" || !["100644", "100755"].includes(mode)) continue
  const name = entry.slice(pos + 1)
  if (!name.startsWith(dir + "/") || !name.endsWith(".md")) continue
  const data = git("cat-file", "blob", object)
  size += data.length
  if (size > limit) throw Error("committed run specs exceed the scope projection limit")
  specs[name] = data.toString("base64")
}
process.stdout.write(JSON.stringify({head, specs}))

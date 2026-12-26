package superauto

import (
	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

// IMPORTANT: pyLinkNodeModulesHelper and linkWorktreeNodeModulesPy are passed
// inline to shell.Run / shell.RunWith and must contain ZERO '{' or '}'
// characters and zero single quotes so wf's placeholder binder and shell
// callers never treat script text as workflow placeholders.
const pyLinkNodeModulesHelper = `def link_node_modules(anchor_wt, target_wt):
    if not target_wt or not os.path.isdir(target_wt):
        return
    dst = os.path.join(target_wt, "node_modules")
    if os.path.lexists(dst):
        return
    query_wt = anchor_wt if (anchor_wt and os.path.isdir(anchor_wt)) else target_wt
    p_wt = subprocess.run(["git", "-C", query_wt, "worktree", "list", "--porcelain"], capture_output=True, text=True)
    if p_wt.returncode != 0:
        return
    root = ""
    for ln in p_wt.stdout.splitlines():
        if ln.startswith("worktree "):
            root = ln[9:].strip()
            break
    if not root or os.path.realpath(root) == os.path.realpath(target_wt):
        return
    src = os.path.join(root, "node_modules")
    if not os.path.isdir(src):
        return
    chk = subprocess.run(["git", "-C", target_wt, "check-ignore", "-q", "--", "node_modules"], capture_output=True)
    if chk.returncode != 0:
        ep = subprocess.run(["git", "-C", target_wt, "rev-parse", "--git-path", "info/exclude"], capture_output=True, text=True)
        if ep.returncode == 0 and ep.stdout.strip():
            excl = ep.stdout.strip()
            if not os.path.isabs(excl):
                excl = os.path.join(target_wt, excl)
            excl_dir = os.path.dirname(excl)
            if excl_dir:
                os.makedirs(excl_dir, exist_ok=True)
            have = ""
            if os.path.isfile(excl):
                with open(excl, "r", encoding="utf-8", errors="replace") as f_in:
                    have = f_in.read()
            if "/node_modules" not in [x.strip() for x in have.splitlines()]:
                with open(excl, "a", encoding="utf-8") as f_out:
                    if have and not have.endswith("\n"):
                        f_out.write("\n")
                    f_out.write("/node_modules\n")
    try:
        os.symlink(os.path.abspath(src), dst)
    except FileExistsError:
        pass
`

const linkWorktreeNodeModulesPy = "import os, subprocess, sys\n" + pyLinkNodeModulesHelper + `wt_arg = sys.argv[1] if len(sys.argv) > 1 else ""
link_node_modules(wt_arg, wt_arg)
`

func linkWorktreeNodeModulesEffect(key wf.Key, worktreeTmpl string) wf.Effect {
	return shell.Effect(
		key,
		shell.RunWith("python3", "-c", linkWorktreeNodeModulesPy, wf.PathText(worktreeTmpl)),
	)
}

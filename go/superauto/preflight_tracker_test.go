package superauto

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/alepar/super-workflow/docs/proposals/go-api/bd"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

type (
	ptTracker struct{}
	ptDone    struct{}
	ptStop    struct{}
)

// ptBackoffs counts the run's backoff_scheduled records.
func ptBackoffs(t *testing.T, h *harness, run wf.RunID) int {
	t.Helper()
	unlock, err := h.j.Lock(run)
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	recs, err := h.j.Records(run)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, r := range recs {
		if r.Kind == wf.JournalBackoffScheduled {
			n++
		}
	}
	return n
}

// ptEnded fails t unless the run ended at terminal.
func ptEnded(t *testing.T, h *harness, run wf.RunID, terminal string) {
	t.Helper()
	if st := h.status(run); st.Phase != wf.RunEnded || st.Terminal != terminal {
		t.Fatalf("status %s/%s, want ended at %s", st.Phase, st.Terminal, terminal)
	}
}

// trackerDef is PreflightTracker as the entries wire it: trackerReady over
// bd ready, the same backoff, true onward, false to the stop.
func trackerDef() *wf.Def {
	d := wf.New("pt")
	probe := bd.Ready("")
	tracker := wf.NewCompute[ptTracker, bool](d, func(c wf.Ctx) (bool, error) { return trackerReady(c, probe) })
	done := wf.NewTerminal[ptDone](d, wf.Success)
	stop := wf.NewTerminal[ptStop](d, wf.Stopped)
	tracker.Observes(probe)
	tracker.Retry(wf.Retry[ptTracker](wf.Const(1), tracker.To(stop, "failed")).
		OnClassBackoff(wf.Unavailable, tracker.To(stop, "unavailable after backoff"), 30*time.Second, time.Minute, 2*time.Minute))
	ok, notThere := tracker.To(done, "bd answers"), tracker.To(stop, "bd not usable").Ends(endsEnvironment)
	tracker.Route(func(up bool, _ wf.Ctx) wf.Edge[ptTracker] {
		if up {
			return ok
		}
		return notThere
	}, ok, notThere)
	return d
}

// fakeBD writes a bd that fails `ready` with stderr text and exit code until
// the release file exists, then answers an empty ready set.
func fakeBD(t *testing.T, text string, code int) (bin, release string) {
	t.Helper()
	dir := t.TempDir()
	bin, release = filepath.Join(dir, "bd"), filepath.Join(dir, "release")
	script := "#!/bin/sh\nif [ -e " + release + " ]; then echo '[]'; exit 0; fi\necho '" + text + "' >&2\nexit " + string(rune('0'+code)) + "\n"
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return bin, release
}

// A held database lock is transient, through the real bd runtime: the
// tracker backs off and the next read, once the lock is gone, goes on. A
// missing bd, a workspace with no beads database and a lock file that cannot
// be created (a permission or path failure, though it names a lock) stop at
// once with the install remedy, with no backoff.
func TestTrackerReadyClassesTheRealBDErrors(t *testing.T) {
	t.Parallel()
	t.Run("lock held", func(t *testing.T) {
		bin, release := fakeBD(t, "Error: failed to open database: database is locked", 1)
		d := trackerDef()
		h := newHarness(t, d, skillsRootDir(t), bd.Runtime(bd.Config{Bin: bin}))
		run := h.run(d, nil)
		h.next(run)
		if st := h.status(run); st.Phase == wf.RunEnded || ptBackoffs(t, h, run) != 1 {
			t.Fatalf("after a lock-held read: phase %s, backoffs %d; want a backoff", st.Phase, ptBackoffs(t, h, run))
		}
		if err := os.WriteFile(release, nil, 0o644); err != nil {
			t.Fatal(err)
		}
		h.now = h.now.Add(31 * time.Second)
		h.next(run)
		ptEnded(t, h, run, "ptDone")
	})
	for name, bin := range map[string]string{
		"missing bd": filepath.Join(t.TempDir(), "no-such-bd"),
		"no database": func() string {
			b, _ := fakeBD(t, "Error: no beads database found", 1)
			return b
		}(),
		"lock file not creatable": func() string {
			b, _ := fakeBD(t, "Error: cannot create lock file: permission denied", 1)
			return b
		}(),
		// Names contention and a permission failure: the permission wins.
		"lock held, permission denied": func() string {
			b, _ := fakeBD(t, "Error: lock held: open .beads/dolt/LOCK: permission denied", 1)
			return b
		}(),
	} {
		t.Run(name, func(t *testing.T) {
			d := trackerDef()
			h := newHarness(t, d, skillsRootDir(t), bd.Runtime(bd.Config{Bin: bin}))
			run := h.run(d, nil)
			h.next(run)
			ptEnded(t, h, run, "ptStop")
			if n := ptBackoffs(t, h, run); n != 0 {
				t.Errorf("backoffs %d: a tracker that is not there stops at once", n)
			}
		})
	}
}

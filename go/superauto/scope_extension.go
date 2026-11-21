package superauto

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

type scopeExtensionAnswer string

const (
	extendScope scopeExtensionAnswer = "extend"
	freezeScope scopeExtensionAnswer = "freeze"
	stopScope   scopeExtensionAnswer = "stop"
)

type scopeCheckpoint struct {
	scopeFacts
	RawTree          string               `json:"rawTree"`
	Budget           scopeBudget          `json:"budget"`
	Dimension        string               `json:"dimension"`
	Checkpoint       int                  `json:"checkpoint"`
	Selection        localDesignSelection `json:"selection"`
	Tokens           int64                `json:"tokens"`
	ElapsedSeconds   int64                `json:"elapsedSeconds"`
	UsageUnavailable string               `json:"usageUnavailable,omitempty"`
}

type scopeProposal struct {
	Reason   string `json:"reason"`
	Proposed int    `json:"proposed"`
}

func (s scopeCheckpoint) minimum() int {
	switch s.Dimension {
	case "epics":
		return max(s.Budget.Limits.Epics+1, s.Counts.Epics)
	case "depth":
		return max(s.Budget.Limits.Depth+1, s.Counts.Depth)
	case "files":
		return max(s.Budget.Limits.Files+1, s.Counts.Files)
	}
	return 1
}

func validateScopeProposal(p scopeProposal, minimum int) error {
	if strings.TrimSpace(p.Reason) == "" || strings.Contains(strings.TrimSpace(p.Reason), "\n\n") {
		return fmt.Errorf("scope reason must be one nonempty paragraph")
	}
	if p.Proposed < minimum {
		return fmt.Errorf("proposed limit must be at least %d", minimum)
	}
	return nil
}

func (s *scopeCheckpoint) usage(raw string) {
	var status struct {
		Tokens       int64
		Started, Now time.Time
	}
	if err := json.Unmarshal([]byte(raw), &status); err != nil || status.Started.IsZero() || status.Now.Before(status.Started) {
		s.UsageUnavailable = "run token/time snapshot unavailable"
		return
	}
	s.Tokens = status.Tokens
	s.ElapsedSeconds = int64(status.Now.Sub(status.Started).Seconds())
}

const scopeHistoryReadScript = `set -e; if [ -e "$1" ]; then cat "$1"; fi`

// Detached command: status takes the run lock. Each checkpoint owns its snapshot.
const scopeUsagePath = "design-scope-usage-{run}-{checkpoint}.json"
const scopeUsageScript = `set -e
mkdir -p "$(dirname "$5")"
t=$(mktemp "$5.XXXXXX")
trap 'rm -f "$t"' EXIT
sd=$(cd "$3/../../.." && pwd)
"$1" wf status --run-id "$2" --state-dir "$sd" --assets "$4" --json > "$t"
mv -f "$t" "$5"`

const scopeExtensionQuestion = `Read the scope checkpoint and proposal. It shows epics, depth and declared files against all three limits, pending promotions, largest subtrees and token/time usage. Only a person may answer. extend accepts the proposal for the dimension that fired, or use --value extend --number N for your own limit. freeze stops further decomposition, keeps pending childless promotions as tasks and continues coverage, roast and code with Degraded counts. stop ends this run. Extend and freeze resume this same run. An autonomous run is not asked: it records freeze at admission and reports it.`

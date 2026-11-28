package superauto

import (
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/alepar/super-workflow/docs/proposals/go-api/bd"
)

// spDataField is the bead metadata field that holds the run's data record
// for a bead it files (sw-xjwn slice 5b): what the run reads back about the
// bead. The description is prose for people and is never parsed for a bead
// that carries the record; only a bead filed before it (no record) is read
// from its description's prefix lines, read-only (legacyBeadData).
const spDataField = "sp_data"

// spDataVersion is the record's version. A record of another version is an
// error, never read as no record.
const spDataVersion = 1

// The kinds of bead the run files with a record.
const (
	spKindFix     = "fix"
	spKindKept    = "kept"
	spKindBlocker = "blocker"
)

// spData is the record. Each kind uses its own fields:
//
//	fix      covers (the work items' keys), entry (the ledger entry and the
//	         Seq of the event it was filed under) for a fix-loop fix bead,
//	         notLanded once Code closes it unlanded
//	kept     entry
//	blocker  task and run (whose blocker it is), cause (verbatim), retired
//	         once a re-fix retires it (it is no longer the run's blocker of
//	         the task, and a new block files a fresh one)
type spData struct {
	V         int      `json:"v"`
	Kind      string   `json:"kind"`
	Covers    []string `json:"covers,omitempty"`
	Entry     *spEntry `json:"entry,omitempty"`
	NotLanded string   `json:"notLanded,omitempty"`
	Task      string   `json:"task,omitempty"`
	Run       string   `json:"run,omitempty"`
	Cause     string   `json:"cause,omitempty"`
	Retired   bool     `json:"retired,omitempty"`
}

// spEntry names the ledger entry a bead was filed for and the Seq of the
// ledger event (an attempt or a kept decision) it was filed under.
type spEntry struct {
	Ref string `json:"ref"`
	Seq int    `json:"seq"`
}

// errSPData is a bead whose record does not decode, or is of another
// version: an error, never a bead without a record.
var errSPData = errors.New("sp_data unreadable")

// spMetadata is a bead's metadata holding d as its record. Its strings may
// hold placeholders ({id}, {finding.key}): the engine binds an effect's
// strings, metadata included, before the bd adapter runs.
func spMetadata(d spData) json.RawMessage {
	d.V = spDataVersion
	raw, err := json.Marshal(map[string]spData{spDataField: d})
	if err != nil {
		panic(err) // spData always encodes
	}
	return raw
}

// beadSPData is b's record: ok false when b carries none, an errSPData
// error when it carries one that does not decode.
func beadSPData(b bd.Issue) (spData, bool, error) {
	if len(b.Metadata) == 0 {
		return spData{}, false, nil
	}
	meta := b.Metadata
	var text string
	if json.Unmarshal(meta, &text) == nil {
		meta = json.RawMessage(text) // printed as a string (bd list's dependencies)
	}
	var md map[string]json.RawMessage
	if json.Unmarshal(meta, &md) != nil {
		return spData{}, false, nil // not an object: bd stores none like it
	}
	raw, ok := md[spDataField]
	if !ok || string(raw) == "null" {
		return spData{}, false, nil
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		raw = json.RawMessage(s) // stored as a string (bd --set-metadata)
	}
	var d spData
	if err := json.Unmarshal(raw, &d); err != nil {
		return spData{}, false, fmt.Errorf("%w on %s: %v", errSPData, b.ID, err)
	}
	if d.V != spDataVersion {
		return spData{}, false, fmt.Errorf("%w on %s: version %d", errSPData, b.ID, d.V)
	}
	return d, true, nil
}

// beadData is what the run reads about b: its record, or, for a bead filed
// before the record (none), what its description's prefix lines said
// (legacyBeadData). A record that does not decode is an error.
func beadData(b bd.Issue) (spData, error) {
	d, ok, err := beadSPData(b)
	if err != nil || ok {
		return d, err
	}
	return legacyBeadData(b.Description), nil
}

// legacyBeadData reads the prefix lines a bead filed before the record
// carried in its description: "Covers: <key>", "entry: <ref> seq: <n>" and
// "not landed: <cause>". It is the read-only fallback for those beads; the
// run never writes these lines.
func legacyBeadData(description string) spData {
	var d spData
	for _, l := range strings.Split(description, "\n") {
		t := strings.TrimSpace(l)
		if c, ok := strings.CutPrefix(t, unlandedLinePrefix); ok && d.NotLanded == "" {
			d.NotLanded = strings.TrimSpace(c)
		}
		if k, ok := strings.CutPrefix(l, "Covers: "); ok {
			d.Covers = append(d.Covers, k)
		}
	}
	if m := reEntryLine.FindStringSubmatch(description); m != nil {
		seq, _ := strconv.Atoi(m[2])
		d.Entry = &spEntry{Ref: m[1], Seq: seq}
	}
	return d
}

// legacyEntries are every entry line of a description without a record, in
// order (a bead filed before the record could carry more than one).
func legacyEntries(description string) []spEntry {
	var out []spEntry
	for _, m := range reEntryLine.FindAllStringSubmatch(description, -1) {
		seq, _ := strconv.Atoi(m[2])
		out = append(out, spEntry{Ref: m[1], Seq: seq})
	}
	return out
}

// beadEntries are the ledger entries b was filed for: its record's entry,
// or every entry line of a bead without one.
func beadEntries(b bd.Issue) ([]spEntry, error) {
	d, ok, err := beadSPData(b)
	if err != nil {
		return nil, err
	}
	if !ok {
		return legacyEntries(b.Description), nil
	}
	if d.Entry == nil {
		return nil, nil
	}
	return []spEntry{*d.Entry}, nil
}

// spDataJQ defines, for the scripts, what beadSPData and the blocker match
// are in Go:
//
//	spdata             the bead's record, null when it carries none; a record
//	                   that does not decode, or is of another version, halts
//	                   the script with exit 4 (errSPData), never reads as none
//	runblocker($id;$k) the match of a blocker filed before the record: the
//	                   blocker label, key label $k, the title "blocker: <id>"
//	                   and the first line "Blocked task: <id>" (read-only)
//	blockerof($id;$run;$k)
//	                   the run's own blocker of task $id: a record of kind
//	                   blocker for $id and $run, not retired, on a bead with
//	                   the blocker label; or, for a bead without a record,
//	                   runblocker. A blocker record without a task or run
//	                   halts with exit 4.
//	runblockers($id;$run;$k)
//	                   the run's own blockers of $id from the slurped reads
//	                   [deps, labelled, keyed]: the task's blocks edges
//	                   first (the run adds that edge itself), then every bead
//	                   labelled blocker, both matched by record only; then
//	                   the beads without a record under key label $k. When
//	                   the edge and the label reads both find blockers and
//	                   they differ, it halts with exit 3 (uncertain), never
//	                   picks one; so does an open bead without a record that
//	                   carries key label $k but is not the exact blocker (the
//	                   scripts' guard from before the record).
const spDataJQ = `def spdata: (.id // "") as $bid | (.metadata // null) as $m0
  | (if ($m0 | type) == "string" then ($m0 | fromjson? // null) else $m0 end) as $m
  | (if ($m | type) == "object" then $m.sp_data else null end) as $s
  | if $s == null then null
    elif ($s | type) == "object" then $s
    elif ($s | type) == "string" then ($s | try fromjson catch ("sp_data on \($bid) is not JSON\n" | halt_error(4)))
    else ("sp_data on \($bid) is not an object\n" | halt_error(4)) end
  | if . == null or ((type == "object") and .v == 1) then . else ("sp_data on \($bid) is not version 1\n" | halt_error(4)) end;
def runblocker($id; $k): ((.labels // []) | index("blocker")) != null and ((.labels // []) | index($k)) != null and .title == "blocker: \($id)" and (((.description // "") | split("\n") | first) == "Blocked task: \($id)");
def blockerof($id; $run; $k): . as $b | spdata as $s
  | if $s == null then ($b | runblocker($id; $k))
    elif $s.kind != "blocker" then false
    elif ($s.task | type) != "string" or ($s.run | type) != "string" or $s.task == "" or $s.run == "" then ("blocker sp_data on \($b.id) lacks its task or run\n" | halt_error(4))
    else (($b.labels // []) | index("blocker")) != null and $s.task == $id and $s.run == $run and ($s.retired != true) end;
def runblockers($id; $run; $k): .[0] as $d | .[1] as $l | .[2] as $g
  | [$d[] | select((.dependency_type // "blocks") == "blocks") | select(spdata != null and blockerof($id; $run; $k))] as $e
  | [$l[] | select(spdata != null and blockerof($id; $run; $k))] as $s
  | [$g[] | select(spdata == null and runblocker($id; $k))] as $legacy
  | [$g[] | select(spdata == null and .status != "closed" and (runblocker($id; $k) | not)) | .id] as $odd
  | if ($odd | length) > 0
    then ("uncertain: \($odd | join(" ")) carry the blocker key of task \($id) but are not its blocker\n" | halt_error(3))
    elif ($e | length) > 0 and ($s | length) > 0 and (($e | map(.id) | sort) != ($s | map(.id) | sort))
    then ("uncertain: the blocks edges of task \($id) name blockers \($e | map(.id) | join(" ")) and its blocker records name \($s | map(.id) | join(" "))\n" | halt_error(3))
    else (if ($e | length) > 0 then $e else $s end) + $legacy end;
`

// runBlockersSH defines run_blockers <task> <run> <key id>: it prints the
// JSON array of the run's own blockers of the task (spDataJQ's
// runblockers), open and closed, with bd's fields. It exits 3 when the
// lookups disagree and 4 on an unreadable record; any read that fails exits
// 1. It needs keyLabelSH.
const runBlockersSH = `run_blockers() {
  local k deps lab leg
  k=$(keylabel "$3")
  deps=$(bd dep list "$1" -t blocks --json) || return 1
  lab=$(bd list --label blocker --all --limit 0 --json) || return 1
  leg=$(bd list --label "$k" --all --limit 0 --json) || return 1
  printf '%s\n%s\n%s\n' "${deps:-[]}" "${lab:-[]}" "${leg:-[]}" | jq -cs --arg id "$1" --arg run "$2" --arg k "$k" '` + spDataJQ + ` runblockers($id; $run; $k)'
}
`

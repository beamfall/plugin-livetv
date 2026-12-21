#!/usr/bin/env bash
# CORE-4887: `make gate-affected` — the narrowed tier below the full `make gate`, adapted from core's
# CORE-0944 script. It runs `corvint test --base` (only the Go packages and declared language
# commands the change can reach), and the static checks in `make gate-affected-static` (format, vet,
# build, lint and the contract checks: everything in the gate except the full test run and coverage
# floors).
#
# It FAILS CLOSED: when corvint is missing, planning fails, or the plan is not a complete narrowed
# plan (scope FULL, an incomplete language, a language with no suite, an unreadable manifest), it
# runs the full `make gate` instead. A PASS is still not a merge signal on its own: `make gate` on
# the exact head stays the gate for anything the train does not route here.
#
# BASE defaults to the merge-base with origin/main (local main when there is no origin/main);
# uncommitted changes are part of the plan. The plan is computed once with --dry-run and the run is
# bound to it with --manifest, so what ran is what was planned. When the plan already ran
# `make gate-affected-static` (a declared language in .corvint/test-commands.json maps to it), it is
# not run a second time.
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT"

static_argv='["make", "gate-affected-static"]'

base_request="${1:-}"
if [ -z "$base_request" ]; then
  main_ref=origin/main
  git rev-parse --verify --quiet "$main_ref^{commit}" > /dev/null || main_ref=main
  base_request="$(git merge-base "$main_ref" HEAD)" || {
    echo "gate-affected: no merge-base with $main_ref; pass BASE=<commit>" >&2
    exit 2
  }
fi
case "$base_request" in
  -*) echo "gate-affected: BASE must be a commit, not an option: $base_request" >&2; exit 2 ;;
esac
base="$(git rev-parse --verify --quiet "$base_request^{commit}")" || {
  echo "gate-affected: BASE does not name a commit: $base_request" >&2
  exit 2
}
echo "gate-affected: base $base ($base_request)"

work=""
child=""
prior_job=""
cleanup() {
  [ -z "$work" ] || rm -rf "$work"
  work=""
}
# The full gate replaces this process, so the work directory goes first.
full_gate() {
  echo "gate-affected: FALLBACK $1; running the full gate (make gate)" >&2
  cleanup
  trap - EXIT HUP INT TERM
  exec make gate
}

corvint="${CORVINT:-corvint}"
command -v "$corvint" > /dev/null || full_gate "$corvint not found on PATH (set CORVINT=<path>)"

work="$(mktemp -d "${TMPDIR:-/tmp}/gate-affected.XXXXXX")"
# A signal trap that returns lets the shell resume, so each signal exits with 128+N; EXIT cleans
# up. corvint kills its own process groups on the signal.
# CORE-4889: a signal can land after a corvint fork but before child=$! records it. There child is
# "pending"; a $! that moved past the value before_fork recorded names the new corvint. If $! has
# not moved, the fork has not happened and exiting here prevents it.
interrupt() {
  trap - "$1"
  if [ "$child" = pending ]; then
    child=""
    set +u # $! is unbound under set -u until the first job (and bash 3.2 rejects ${!:-})
    [ "$!" = "$prior_job" ] || child="$!"
    set -u
  fi
  if [ -n "$child" ]; then
    # A non-interactive shell starts background jobs with INT ignored, so a child that does not
    # reset it (the test stub; corvint itself does) never sees a forwarded INT. Ctrl-C therefore
    # forwards TERM, which corvint handles the same way.
    fwd="$1"
    [ "$fwd" != INT ] || fwd=TERM
    # A signal that reaches the child before it has exec'd corvint is lost, so resend until it
    # exits (a zombie, or gone). corvint's handler takes the first signal it sees and absorbs
    # repeats until the run is torn down.
    while kill -s "$fwd" "$child" 2> /dev/null; do
      case "$(ps -o stat= -p "$child" 2> /dev/null)" in Z* | "") break ;; esac
      sleep 0.2
    done
    wait "$child" 2> /dev/null || true
  fi
  exit "$2"
}
# Call right before each corvint fork; see interrupt.
before_fork() {
  set +u
  prior_job="$!"
  set -u
  child=pending
}
# Test-only: GATE_AFFECTED_TEST_SIGNAL_AFTER_FORK=<plan|run>:SIG signals this script between that
# fork and its pid capture (CORE-4889).
after_fork() {
  case "${GATE_AFFECTED_TEST_SIGNAL_AFTER_FORK:-}" in
    "$1":*) kill -s "${GATE_AFFECTED_TEST_SIGNAL_AFTER_FORK#*:}" "$$" || true ;;
  esac
}
trap cleanup EXIT
trap 'interrupt HUP 129' HUP
trap 'interrupt INT 130' INT
trap 'interrupt TERM 143' TERM

# Planning has no side effects. It runs in the background like the bound run, so a signal reaches
# the trap at once. corvint exits non-zero for an incomplete plan, so the status is read after the
# manifest has had its say.
plan_status=0
before_fork
"$corvint" test --base "$base" --dry-run --summary --manifest "$work/manifest.json" &
after_fork plan
child=$!
wait "$child" || plan_status=$?
child=""

# Prints "NARROWED <static unit or ->" for a complete narrowed plan, otherwise the fallback reason.
verdict="$(python3 -I - "$work/manifest.json" .corvint/test-commands.json "$static_argv" <<'PY'
import json, sys

def main():
    try:
        manifest = json.load(open(sys.argv[1]))
        languages = json.load(open(sys.argv[2])).get("languages", {})
    except (OSError, ValueError) as err:
        return f"unreadable plan ({err.__class__.__name__})"
    if not isinstance(manifest, dict) or not isinstance(manifest.get("units"), list):
        return "unreadable plan (no units)"
    scope = manifest.get("scope")
    if scope != "NARROWED":
        return f"plan scope {scope}: {manifest.get('reason') or 'no reason given'}"
    for key in ("incomplete", "noSuite"):
        gaps = manifest.get(key)
        if gaps:
            return f"plan {key}: {'; '.join(map(str, gaps))}"
    static = json.loads(sys.argv[3])
    declared = {f"declared:{lang}" for lang, argv in languages.items() if argv == static}
    ran = sorted(declared & {unit.get("unit") for unit in manifest["units"] if isinstance(unit, dict)})
    return "NARROWED " + (ran[0] if ran else "-")

print(main())
PY
)" || verdict="plan check failed"
case "$verdict" in
  NARROWED\ *) ;;
  *) full_gate "$verdict" ;;
esac
[ "$plan_status" -eq 0 ] || full_gate "corvint planning exited $plan_status"
static_ran="${verdict#NARROWED }"

status=0
before_fork
"$corvint" test --base "$base" --manifest "$work/manifest.json" &
after_fork run
child=$!
wait "$child" || status=$?
child=""
if [ "$status" -ne 0 ]; then
  echo "gate-affected: corvint test exited $status" >&2
  exit "$status"
fi

if [ "$static_ran" != "-" ]; then
  echo "gate-affected: PASS (gate-affected-static ran as $static_ran)"
  exit 0
fi
echo "gate-affected: corvint test PASS; running gate-affected-static"
cleanup
trap - EXIT HUP INT TERM
exec make gate-affected-static

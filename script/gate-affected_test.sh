#!/usr/bin/env bash
# CORE-4887: script/gate-affected.sh against a stub corvint and a stub make — BASE resolution and
# refusal, the fail-closed fallback to `make gate`, the dry-run/run manifest binding, exit-status
# passthrough, the gate-affected-static dedupe and signal exit codes, including a signal between a
# corvint fork and its pid capture (CORE-4889).
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
TMP="$(mktemp -d "${TMPDIR:-/tmp}/gate-affected-test.XXXXXX")"
trap 'rm -rf "$TMP"' EXIT

fail() {
  echo "gate-affected_test: $*" >&2
  exit 1
}

# The fixture repository ignores global and system Git config, so a developer's hooks, signing
# or templates cannot break it.
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1

repo="$TMP/repo"
mkdir -p "$repo/script" "$repo/.corvint" "$TMP/bin"
cp "$ROOT/script/gate-affected.sh" "$repo/script/"
cp "$ROOT/.corvint/test-commands.json" "$repo/.corvint/"
git -C "$repo" init -q -b main
git -C "$repo" config user.name "Gate Affected Test"
git -C "$repo" config user.email "gate-affected@example.invalid"
git -C "$repo" config commit.gpgsign false
git -C "$repo" add -A
git -C "$repo" commit -qm base
main_sha="$(git -C "$repo" rev-parse HEAD)"
git -C "$repo" switch -qc lane
echo change > "$repo/change.txt"
git -C "$repo" add change.txt
git -C "$repo" commit -qm change

# The stub corvint writes a manifest from STUB_SCOPE, STUB_UNITS, STUB_INCOMPLETE and STUB_NOSUITE
# on the dry run (or garbage when STUB_GARBAGE is set) and exits STUB_PLAN_STATUS; on the bound run
# it exits STUB_STATUS (or sleeps for the signal case). STUB_SLEEP_PLAN sleeps in the dry run
# first, for a signal during planning. Every call is logged.
cat > "$TMP/bin/corvint" <<'STUB'
#!/usr/bin/env bash
echo "corvint $*" >> "$STUB_LOG"
# Traps go in before the fork and kill $!, so a signal at any point after the fork still takes the
# sleeper down; before the fork $! is empty and there is nothing to leave behind.
nap() {
  trap 'echo "corvint got TERM" >> "$STUB_LOG"; kill $! 2> /dev/null; exit 143' TERM
  trap 'echo "corvint got HUP" >> "$STUB_LOG"; kill $! 2> /dev/null; exit 129' HUP
  sleep "$1" &
  echo $! > "$STUB_READY.sleeper"
  echo ready > "$STUB_READY"
  wait $!
}
manifest=""
dry=0
while [ $# -gt 0 ]; do
  case "$1" in
    --manifest) manifest="$2"; shift ;;
    --dry-run) dry=1 ;;
  esac
  shift
done
if [ "$dry" = 1 ]; then
  [ -z "${STUB_SLEEP_PLAN:-}" ] || nap "$STUB_SLEEP_PLAN"
  if [ -n "${STUB_GARBAGE:-}" ]; then
    echo "not json" > "$manifest"
  else
    python3 -c '
import json, sys
words = lambda s: [w for w in s.split(",") if w]
json.dump({"scope": sys.argv[2], "reason": "stub reason", "units": [{"unit": u} for u in sys.argv[3].split()],
           "incomplete": words(sys.argv[4]), "noSuite": words(sys.argv[5])}, open(sys.argv[1], "w"))
' "$manifest" "${STUB_SCOPE:-NARROWED}" "${STUB_UNITS:-}" "${STUB_INCOMPLETE:-}" "${STUB_NOSUITE:-}"
  fi
  exit "${STUB_PLAN_STATUS:-0}"
fi
# STUB_SKIP_MANIFEST: the fork-window case, where the script's cleanup can delete the manifest
# before the stub reads it; the stub must not exit on its own there.
[ -n "${STUB_SKIP_MANIFEST:-}" ] || [ -f "$manifest" ] || { echo "stub: bound manifest missing" >&2; exit 9; }
[ -z "${STUB_SLEEP:-}" ] || nap "$STUB_SLEEP"
exit "${STUB_STATUS:-0}"
STUB
cat > "$TMP/bin/make" <<'STUB'
#!/usr/bin/env bash
echo "make $*" >> "$STUB_LOG"
exit "${STUB_MAKE_STATUS:-0}"
STUB
chmod +x "$TMP/bin/corvint" "$TMP/bin/make"
# An inherited CORVINT=<path> would bypass the stub on PATH.
unset CORVINT
export PATH="$TMP/bin:$PATH" STUB_LOG="$TMP/log" STUB_READY="$TMP/ready"

run() {
  : > "$STUB_LOG"
  status=0
  (cd "$repo" && script/gate-affected.sh "$@") > "$TMP/out" 2>&1 || status=$?
}

# Each fallback runs only the full gate, after the dry run and never the bound run.
expect_full_gate() {
  [ "$status" = 0 ] || fail "$1: full-gate fallback exited $status: $(cat "$TMP/out")"
  [ "$(tail -1 "$STUB_LOG")" = "make gate" ] || fail "$1: full gate did not run: $(cat "$STUB_LOG")"
  [ "$(grep -c '^corvint' "$STUB_LOG" || true)" -le 1 ] || fail "$1: corvint ran past planning"
  grep -q "FALLBACK $2" "$TMP/out" || fail "$1: fallback reason missing: $(cat "$TMP/out")"
}

# BASE refusals exit 2 before corvint runs.
run -x
[ "$status" = 2 ] && [ ! -s "$STUB_LOG" ] || fail "an option-shaped BASE must exit 2 (got $status)"
run no-such-commit
[ "$status" = 2 ] && [ ! -s "$STUB_LOG" ] || fail "an unresolvable BASE must exit 2 (got $status)"

# Default BASE is the merge-base with main; the run is bound to the dry-run's manifest; a plan
# without the static language runs gate-affected-static after.
STUB_UNITS="go:example/pkg" run
[ "$status" = 0 ] || fail "passing run exited $status: $(cat "$TMP/out")"
grep -q "gate-affected: base $main_sha (" "$TMP/out" || fail "default BASE is not the merge-base with main"
dry_manifest="$(sed -n 1p "$STUB_LOG" | sed 's/.*--manifest //')"
grep -qx "corvint test --base $main_sha --dry-run --summary --manifest $dry_manifest" "$STUB_LOG" || fail "dry-run call wrong: $(cat "$STUB_LOG")"
grep -qx "corvint test --base $main_sha --manifest $dry_manifest" "$STUB_LOG" || fail "run is not bound to the dry-run manifest"
[ "$(tail -1 "$STUB_LOG")" = "make gate-affected-static" ] || fail "gate-affected-static did not run after a go-only plan"
[ ! -e "$dry_manifest" ] || fail "manifest workdir not removed before exec"

# gate-affected-static's own status is the result.
STUB_UNITS="go:example/pkg" STUB_MAKE_STATUS=1 run
[ "$status" = 1 ] || fail "gate-affected-static failure must fail gate-affected (got $status)"

# A plan whose declared language command is gate-affected-static does not run it twice.
STUB_UNITS="go:example/pkg declared:shell" run "$main_sha"
[ "$status" = 0 ] || fail "dedupe run exited $status"
! grep -q '^make' "$STUB_LOG" || fail "gate-affected-static ran twice"
grep -q 'ran as declared:shell' "$TMP/out" || fail "dedupe not reported"

# corvint's status passes through and nothing else runs.
for want in 1 3; do
  STUB_UNITS="go:example/pkg" STUB_STATUS="$want" run
  [ "$status" = "$want" ] || fail "corvint exit $want became $status"
  ! grep -q '^make' "$STUB_LOG" || fail "make ran after corvint exit $want"
done

# Fail closed: anything short of a complete narrowed plan runs the full gate, and the full gate's
# status is the result.
STUB_SCOPE=FULL run
expect_full_gate "FULL scope" "plan scope FULL: stub reason"
STUB_UNITS="go:example/pkg" STUB_INCOMPLETE="shell: no adapter" STUB_PLAN_STATUS=3 run
expect_full_gate "incomplete plan" "plan incomplete: shell: no adapter"
STUB_UNITS="go:example/pkg" STUB_NOSUITE="python" run
expect_full_gate "no-suite plan" "plan noSuite: python"
STUB_GARBAGE=1 run
expect_full_gate "unreadable manifest" "unreadable plan"
STUB_UNITS="go:example/pkg" STUB_PLAN_STATUS=4 run
expect_full_gate "failed planning" "corvint planning exited 4"
: > "$STUB_LOG"
status=0
(cd "$repo" && CORVINT=no-such-corvint script/gate-affected.sh) > "$TMP/out" 2>&1 || status=$?
expect_full_gate "missing corvint" "no-such-corvint not found"
STUB_SCOPE=FULL STUB_MAKE_STATUS=2 run
[ "$status" = 2 ] || fail "full-gate failure must fail gate-affected (got $status)"

# TERM during the run is forwarded to corvint and exits 143.
: > "$STUB_LOG"
rm -f "$STUB_READY"
(cd "$repo" && STUB_UNITS="go:example/pkg" STUB_SLEEP=30 exec script/gate-affected.sh) > "$TMP/out" 2>&1 &
pid=$!
for _ in $(seq 100); do [ -f "$STUB_READY" ] && break; sleep 0.1; done
[ -f "$STUB_READY" ] || fail "stub corvint never started"
kill -TERM "$pid"
status=0
wait "$pid" || status=$?
[ "$status" = 143 ] || fail "TERM must exit 143 (got $status)"
grep -q 'corvint got TERM' "$STUB_LOG" || fail "TERM not forwarded to corvint"

# Bash cannot trap a signal that was ignored when it started, and a background job of a
# non-interactive shell (this test, or its runner) starts with INT ignored. The INT tests start
# the script under test with INT restored to its default, as from a terminal.
int_default=(python3 -c 'import os, signal, sys; signal.signal(signal.SIGINT, signal.SIG_DFL); os.execvp(sys.argv[1], sys.argv[1:])')

# INT (Ctrl-C) during the run exits 130 and stops corvint with TERM: the stub, like any child
# started in the background, ignores a forwarded INT.
: > "$STUB_LOG"
rm -f "$STUB_READY"
(cd "$repo" && STUB_UNITS="go:example/pkg" STUB_SLEEP=30 exec "${int_default[@]}" script/gate-affected.sh) > "$TMP/out" 2>&1 &
pid=$!
for _ in $(seq 100); do [ -f "$STUB_READY" ] && break; sleep 0.1; done
[ -f "$STUB_READY" ] || fail "stub corvint never started"
started=$SECONDS
kill -INT "$pid"
status=0
wait "$pid" || status=$?
[ "$status" = 130 ] || fail "INT must exit 130 (got $status)"
[ $((SECONDS - started)) -lt 10 ] || fail "INT waited out corvint ($((SECONDS - started))s)"
grep -q 'corvint got TERM' "$STUB_LOG" || fail "INT did not stop corvint with TERM"

# CORE-4889: a signal between either corvint fork and its pid capture still reaches corvint. The
# hook signals the script right after the fork, usually before the stub sets its traps, so the
# forwarded signal kills it outright; a stub the script lost track of would instead sleep on past
# the script's exit.
for phase in plan run; do
  for sig in TERM:143 HUP:129 INT:130; do
    name="${sig%%:*}"
    : > "$STUB_LOG"
    rm -f "$STUB_READY" "$STUB_READY.sleeper"
    status=0
    started=$SECONDS
    if [ "$phase" = plan ]; then sleep_var=STUB_SLEEP_PLAN; else sleep_var=STUB_SLEEP; fi
    (cd "$repo" && export "$sleep_var=30" && STUB_UNITS="go:example/pkg" STUB_SKIP_MANIFEST=1 \
      GATE_AFFECTED_TEST_SIGNAL_AFTER_FORK="$phase:$name" exec "${int_default[@]}" script/gate-affected.sh) > "$TMP/out" 2>&1 || status=$?
    [ "$status" = "${sig##*:}" ] || fail "$phase: $name after the fork must exit ${sig##*:} (got $status): $(cat "$TMP/out")"
    # A signal lost before corvint's exec would leave the stub sleeping its 30s out, with the
    # script waiting on it.
    [ $((SECONDS - started)) -lt 10 ] || fail "$phase: $name after the fork waited out corvint ($((SECONDS - started))s)"
    sleep 0.5
    if pgrep -f "$TMP/bin/corvint" > /dev/null; then
      [ ! -s "$STUB_READY.sleeper" ] || kill "$(cat "$STUB_READY.sleeper")" 2> /dev/null || true
      pkill -f "$TMP/bin/corvint" || true
      fail "$phase: $name after the fork did not reach corvint"
    fi
    ! grep -q '^make' "$STUB_LOG" || fail "make ran after $name during $phase"
    [ "$(grep -c '^corvint test' "$STUB_LOG" || true)" -le "$([ "$phase" = plan ] && echo 1 || echo 2)" ] || fail "$phase: corvint ran again after $name"
  done
done

echo "gate-affected_test: PASS"

#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."

# >>> machine gate slot (CORE-1470)
# The full gate runs under core's machine-wide gate slot, so one full gate runs on the machine at a
# time across repositories. The cheap checks (this block's own contract test and gofmt) run first and
# stop a red gate before it queues. A waiting gate prints the holder and its queue position;
# BEAMFALL_GATE_SLOT_NOWAIT=1 exits 69 with GATE_SLOT_BUSY instead, and
# `python3 ../beamfall/script/gate-slot.py --status` shows the queue. A gate started under a slot
# holder re-enters without queueing. Without a core checkout (CORE_REPO, or ../beamfall) the gate says
# so and runs without the slot. Named steps and self-test runs do not queue.
if [ "${BEAMFALL_GATE_BODY:-}" = 1 ]; then
  unset BEAMFALL_GATE_BODY
elif { [ "$#" -eq 0 ] || [ "$1" = gate ]; } && [ "${BEAMFALL_GATE_SELF_TEST:-0}" != 1 ]; then
  echo "== machine gate slot contract =="
  script/gate_slot_test.sh
  echo "== gofmt =="
  fmt_out="$(gofmt -l .)"
  if [ -n "$fmt_out" ]; then
    echo "gofmt: files need formatting:"
    echo "$fmt_out"
    exit 1
  fi
  gate_core="${CORE_REPO:-${BEAMFALL_SERVER_REPO:-../beamfall}}"
  if [ -f "$gate_core/script/gate-slot.py" ]; then
    BEAMFALL_GATE_BODY=1 exec python3 "$gate_core/script/gate-slot.py" -- "$PWD/script/gate.sh" "$@"
  fi
  echo "gate: no core checkout at $gate_core (set CORE_REPO); running without the machine gate slot" >&2
fi
# <<< machine gate slot

run_contracts() {
  echo "== gate-affected contract (CORE-4887) =="
  script/gate-affected_test.sh
  echo "== gate contracts =="
  python3 .github/workflows/coverage_gate_test.py
  echo "== workflow least-authority policy (CORE-0502) =="
  python3 -I .github/workflows/workflow_policy.py
}

run_coverage() {
  echo "== per-package coverage =="
  python3 .github/workflows/coverage_gate.py
}

run_govulncheck() {
  echo "== govulncheck (pinned tools module) =="
  if ! go -C tools tool 2>/dev/null | grep -q '(golang.org/x/vuln/cmd/govulncheck)$'; then
    echo "govulncheck: tools module does not declare golang.org/x/vuln/cmd/govulncheck" >&2
    exit 1
  fi
  go -C tools tool govulncheck -C .. ./...
}

# run_fast_gate [static]: with "static" (CORE-4887, `make gate-affected-static`) it skips the
# coverage run, which is the gate's test run; `make gate-affected` runs the tests the change reaches.
run_fast_gate() {
  echo "== gofmt =="
  fmt_out="$(gofmt -l .)"
  if [ -n "$fmt_out" ]; then
    echo "gofmt: files need formatting:"
    echo "$fmt_out"
    exit 1
  fi

  echo "== go vet =="
  go vet ./...

  run_contracts
  if [ "${1:-}" = static ]; then
    echo "== per-package coverage: skipped (static) =="
  else
    run_coverage
  fi

  echo "== golangci-lint =="
  golangci-lint run ./...

  run_govulncheck

  if [ "${1:-}" = static ]; then
    echo "STATIC GATES GREEN (not a merge gate: run script/gate.sh)"
  else
    echo "ALL GATES GREEN"
  fi
}

case "${1:-gate}" in
  gate)
    run_fast_gate
    ;;
  static)
    run_fast_gate static
    ;;
  govulncheck)
    run_govulncheck
    ;;
  contracts)
    run_contracts
    ;;
  coverage)
    run_coverage
    ;;
  race)
    echo "== race =="
    go test -race -count=1 ./...
    ;;
  *)
    echo "usage: $0 [gate|static|govulncheck|contracts|coverage|race]" >&2
    exit 2
    ;;
esac

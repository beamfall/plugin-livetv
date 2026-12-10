#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."

run_contracts() {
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
  run_coverage

  echo "== golangci-lint =="
  golangci-lint run ./...

  run_govulncheck

  echo "ALL GATES GREEN"
}

case "${1:-gate}" in
  gate)
    run_fast_gate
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
    echo "usage: $0 [gate|govulncheck|contracts|coverage|race]" >&2
    exit 2
    ;;
esac

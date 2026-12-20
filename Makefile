# Thin entry points for workspace tooling; script/gate.sh stays the gate.
.PHONY: gate gate-affected gate-affected-static

gate:
	@script/gate.sh

# gate-affected — narrowed tier (CORE-4887): corvint test on the packages the change since BASE
# (default: merge-base with origin/main) reaches, plus gate-affected-static. Any FULL, incomplete
# or unreadable plan runs the full `make gate` instead. See script/gate-affected.sh.
gate-affected:
	@script/gate-affected.sh "$(BASE)"

# Everything in the gate except the full test run and the coverage floors (the slot contract runs
# here because script/gate.sh runs it only for a full gate).
gate-affected-static:
	@script/gate_slot_test.sh
	@script/gate.sh static

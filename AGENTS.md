# AGENTS.md — Beamfall Live TV

Live TV plugin for [Beamfall Core](https://github.com/beamfall/core). Current support is live channels from owner-supplied M3U/XMLTV plus a dormant bounded owner-authorized Xtream-compatible parser/contract foundation. Dormant bounded HDHomeRun and TVHeadend LAN connector foundations also exist. Every Xtream product method and every LAN stream open remain blocked on host security contracts.

> **This file is canonical.** `CLAUDE.md` is a symlink to it — edit `AGENTS.md`, never maintain a
> second copy.

> **Documentation:** keep public docs in `README.md`, `CONTRIBUTING.md`, `SECURITY.md` and this file.
> When this repo is checked out inside the Beamfall multi-repo workspace, also follow that workspace's
> `DOCUMENTATION-GOVERNANCE.md` before adding, moving, or archiving any doc.

Use normal repo-local CLI and shell tools.

## Layout

- `bundle.go` — plugin bundle: identity, store boundary, `live-source` capability, certification scale.
- `tuner_bundle.go` — the store-safe `livetv-tuner` bundle (ADR-0244 D6) and its offline setup validator; declarative only until Core #239/#245 let a host compose it.
- `provider.go`, `config.go`, `rating.go` — the M3U/XMLTV `sdk.LiveSourceProvider`: lineup, tune-time resolve, guide slots, redacted config.
- `xtream.go` — dormant owner-authorized Xtream-compatible contract/parser foundation. Synthetic tests use the opaque structured provider client; product methods make no requests until owner configuration, keyed identity, pagination and tagged SDK adoption land. Tune resolution also remains fail-closed while credentials would occupy URL path segments.
- `lan_device.go`, `hdhomerun.go`, `tvheadend.go` — dormant LAN connector foundations over a host-supplied device-bound transport; `Resolve` fails closed.
- `m3u/`, `xmltv/` — bounded playlist and streaming guide parsers, each with `testdata/` fixtures.
- `conformance_test.go` — `sdktest.RunBundleConformance` plus the store-suppression floor.
- `tools/` — pinned tool module; `script/gate.sh`, `.github/workflows/`, `testing/` — gate and CI.

## Build and test

- `go test ./...` — unit tests plus the plugin SDK conformance runners (`sdktest`).
- `script/gate.sh` — default local gate includes gate contracts, per-package coverage, govulncheck (pinned `tools/` module), gofmt, vet, golangci-lint.
  Requires `golangci-lint` and `python3` on `PATH`.
- Run `script/gate.sh race` separately.
- `make gate-affected BASE=<sha>` — narrowed tier (CORE-4887): `corvint test --base` on the packages the change reaches, plus the
  static checks (`make gate-affected-static`: everything but the full test run and coverage floors).
  A FULL, incomplete or unreadable Corvint plan runs the full gate instead. Not a merge gate.
- `.github/workflows/conformance.yml` runs the same checks in CI against the pinned plugin SDK, plus
  a race job. Keep the local gate and the workflow in step.
- Per-package coverage floors live in `testing/coverage-floor.json`; raise them with new tests, do
  not lower them to pass the gate.

## Conventions

- Plugins require a tagged SDK version in `go.mod`; never commit a `replace` for
  `github.com/beamfall/plugin-sdk` (an uncommitted `go.work` is fine for local cross-repo work).
- Format with `gofmt`; the lint rule set is `.golangci.yml`, shared verbatim across Beamfall plugin
  repos — do not fork it per plugin.
- Plugins are pure Go metadata providers built on `github.com/beamfall/plugin-sdk`; keep the
  dependency set minimal and the public behavior covered by conformance vectors.
- Keep `THIRD_PARTY_NOTICES.md` current when adding or updating a dependency.

## Preview first

For routine edits, implement the request, run the smallest useful check and put the result
on an isolated preview or test device. Give the owner the link or build and a short test
step immediately. Iterate there. Fix small in-scope bugs directly without a separate ticket,
review, PR, preflight or full gate per edit. Track unresolved work in the existing queue.
Use fresh or isolated data and read-only source media. Check security, authentication,
destructive operations, migrations and contracts before exercising them.
Batch accepted changes for integration. Use scoped checks where permitted and reserve
required full gates for the combined head, high-risk changes and releases. A preview
never supplies a merge receipt. Existing spec, signing and release rules still apply.

## Corvint context

Before editing, read `corvint context --path <path>` or `corvint impact <path>...`; before choosing tests,
run `corvint affected --base <origin/main sha>`. **Integration verification:** `script/gate.sh`.

## Contributing and license

- Licensed under the GNU AGPL v3 (`LICENSE`). Preserve license headers and third-party notices.
- External contribution intake is temporarily paused pending operator/legal review of the
  Contributor License Agreement. Do not ask contributors to sign or send `CLA.md`; follow
  `CONTRIBUTING.md`. Report vulnerabilities as described in `SECURITY.md`, not in public issues.

## Spec-driven changes (OpenSpec)

New or changed behaviour needs an OpenSpec change in `openspec/changes/<id>/` committed before the
code: `proposal.md` (naming its `CORE` ticket), the spec delta and `tasks.md`. A fix that restores an
existing requirement or ADR cites it instead. Tickets stay the work queue; `tasks.md` is a
checklist. Existing ADRs and `docs/` stay canonical; do not backfill specs. Run
`openspec validate --all --strict` before review and `openspec archive <id>` after landing, before
completing the ticket. Agent commands are generated per checkout with `openspec update`. The
workflow is specified in beamfall/core, `openspec/changes/adopt-openspec/`.

## App Store boundary

The `livetv` bundle must keep `StoreSensitivity: "acquisition-adjacent"`; `TestBundleIsStoreSuppressed`
pins it. The `livetv-tuner` bundle is the store path (ADR-0244 D6): it declares no sensitivity and
names no playlist, IPTV, M3U, Xtream or provider-account source (`TestTunerBundle*` pin both). Store-distributed clients also carry a structural denylist of first-party sensitive
plugin IDs, and this plugin's ID must be on it before core compiles the bundle in.

**`script/gate.sh` takes the machine gate slot** (CORE-1470): a full gate runs its slot contract test
(`script/gate_slot_test.sh`) and gofmt first, then queues for core's machine-wide gate slot
(`../beamfall/script/gate-slot.py`, or `$CORE_REPO`), so one full gate runs on the machine at a time
across repositories. A waiting gate prints the holder and its queue position;
`BEAMFALL_GATE_SLOT_NOWAIT=1` exits 69 with `GATE_SLOT_BUSY` instead, and
`python3 ../beamfall/script/gate-slot.py --status` shows the queue. Named steps and self-test runs do
not queue. Without a core checkout the gate says so and runs without the slot.

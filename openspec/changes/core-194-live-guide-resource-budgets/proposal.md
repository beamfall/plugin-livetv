# Bound Live TV guide resources

Ticket: CORE-194 (`queue:core:main`). Extends CORE-2685 and ADR-0244.

## Why

XMLTV guides are remote, frequently compressed documents. The document byte limits prevent an
infinite input, but retained values, matching aliases and concurrent schedule reads also need
aggregate budgets so one unusually shaped guide cannot consume disproportionate server memory or
repeat the same expensive work for simultaneous clients.

## What Changes

- Decode retained XMLTV text and icon values through byte- and count-bounded streaming collectors.
- Bound the aggregate guide channels and programmes retained for one schedule operation and fail
  closed, without partial slots, when a relevant-guide budget is exceeded.
- Coalesce identical concurrent schedule reads and reuse their immutable result for a short,
  bounded lifetime. A lineup refresh invalidates this cache.

## Behaviour

- Extra XMLTV values are parsed for well-formedness but discarded after the retained count is full.
- Retained scalar values contain at most the existing field byte limit and are not cut within a
  UTF-8 rune.
- Irrelevant guide channels and programmes do not consume the relevant-guide budgets.
- An operation that exceeds a relevant-channel or retained-programme budget returns a redacted
  resource-limit error and no Schedule Slots.
- Concurrent callers for the same lineup generation and schedule window share one guide operation.
  A waiting caller may cancel independently without cancelling work still needed by another caller.
- Completed results are cached briefly, cloned for each caller, and discarded when the lineup is
  refreshed or the cache lifetime expires.

## Non-goals

- Persisting guide data on disk.
- Serving stale guide results after a playlist refresh.
- Changing the public lineup, locator or Schedule Slot vocabulary.

## Acceptance evidence

- Adversarial parser tests cover huge retained text, repeated scalar/list/icon elements and malformed
  discarded XML.
- Provider tests cover alias fan-out, aggregate programme exhaustion, deterministic redacted errors,
  concurrent coalescing, independent cancellation, expiry and lineup invalidation.
- `script/gate.sh` and strict OpenSpec validation pass on the landing head.

## Rollback

Revert the change. The cache is in-memory only and no stored data or wire contract depends on it.

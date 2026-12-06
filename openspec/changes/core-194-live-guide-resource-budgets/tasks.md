## 1. Implementation

- [x] 1.1 Stream and bound retained XMLTV scalar, list and icon values.
- [x] 1.2 Bound aggregate relevant guide channels and programmes with redacted errors.
- [x] 1.3 Coalesce and briefly cache schedule work with cancellation and lineup invalidation.
- [ ] 1.4 Bound queued distinct schedule windows and actively cancel invalidated lineup generations.
- [ ] 1.5 Observe cancellation during channel-only XMLTV parsing.

## 2. Verification

- [x] 2.1 Add adversarial parser and provider resource-bound tests.
- [x] 2.2 Add concurrent coalescing, cancellation, expiry and invalidation tests.
- [ ] 2.2a Add queue saturation, in-flight invalidation and channel-only cancellation regressions.
- [ ] 2.2b Add adversarial large-guide and coalesced schedule benchmarks.
- [x] 2.3 Run `openspec validate --all --strict`.
- [ ] 2.4 Run `script/gate.sh` on the exact landing head.
- [ ] 2.5 Archive this change after landing.

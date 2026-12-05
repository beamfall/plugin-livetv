## 1. Implementation

- [ ] 1.1 Stream and bound retained XMLTV scalar, list and icon values.
- [ ] 1.2 Bound aggregate relevant guide channels and programmes with redacted errors.
- [ ] 1.3 Coalesce and briefly cache schedule work with cancellation and lineup invalidation.

## 2. Verification

- [ ] 2.1 Add adversarial parser and provider resource-bound tests.
- [ ] 2.2 Add concurrent coalescing, cancellation, expiry and invalidation tests.
- [ ] 2.3 Run `openspec validate --all --strict`.
- [ ] 2.4 Run `script/gate.sh` on the exact landing head.
- [ ] 2.5 Archive this change after landing.

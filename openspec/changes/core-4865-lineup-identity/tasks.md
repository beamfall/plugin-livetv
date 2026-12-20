## 1. Implementation

- [x] 1.1 Order-independent keys for shared identities; collapse identical entries.
- [x] 1.2 One-to-one display-name guide matching; exact guide ids win.
- [x] 1.3 Bounded, redacted identity conflict report.

## 2. Verification

- [x] 2.1 Adversarial tests: duplicate ids, regional names, reordering, confusables, conflicting guides.
- [x] 2.2 `openspec validate --all --strict`.
- [ ] 2.3 `script/gate.sh` on the landing head.
- [ ] 2.4 Archive this change after landing.

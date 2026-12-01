## 1. Implementation

- [x] 1.1 Pin plugin-sdk v0.5.0 and declare `live-source`, the certification field and scale.
- [x] 1.2 Add the bounded M3U parser with fixtures.
- [x] 1.3 Add the streaming XMLTV parser with fixtures.
- [x] 1.4 Add `Provider` (lineup, schedule, resolve) over the host `Fetcher`, with redacted `Config`.

## 2. Verification

- [x] 2.1 Unit and fixture tests for parsers, provider, redaction and bounds.
- [x] 2.2 `openspec validate --all --strict`.
- [ ] 2.3 `script/gate.sh` on the landing head.
- [ ] 2.4 Archive this change after landing.

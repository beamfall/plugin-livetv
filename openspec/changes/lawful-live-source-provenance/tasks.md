## 1. Contract

- [x] Define bundling, provenance, rights, catch-up, protection and identity boundaries.
- [x] Write the field-level design (`design.md`): SDK fields and validation (CORE-4868), Core
  duties (CORE-4869) and the M3U emission table (CORE-4871).
- [ ] Add closed bounded fields to plugin-sdk and conformance vectors.
- [ ] Persist/project/enforce the contract in Core and clients.

## 2. Connectors

- [ ] Add the explicitly user-connected LAN tuner/DVR seam from #9.
- [ ] Add bounded user-connected Xtream ingestion from #10.
- [ ] Add deterministic provider-scoped dedupe and owner aliasing from #12. Deterministic keys,
  duplicate collapse and one-to-one guide names are built in CORE-4865 (not yet landed); host conflict surface, owner
  aliases, failover and guide overrides remain in CORE-4867.

## 3. Verification

- [ ] Add hostile cross-repository vectors for geo/window expiry, key/token redaction, replay,
  duplicate identity, address rebinding and unsupported DRM.
- [ ] Keep this change open until SDK, Core and consumer contracts align end to end.

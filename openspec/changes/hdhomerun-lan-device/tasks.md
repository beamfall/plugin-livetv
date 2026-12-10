# Tasks

- [x] Define a provider-neutral, device-bound LAN transport without changing Fetcher.
- [x] Validate explicit endpoint and pinned private, non-link-local address.
- [x] Implement bounded HDHomeRun discover, lineup status and lineup parsing.
- [x] Recheck DeviceID/model before refresh, status and tune.
- [x] Derive stable opaque channel identities and omit DRM channels.
- [x] Carry tuner count through the Library-wide MaxTunes contract.
- [x] Reject redirects, final-URL changes, rebinding and foreign tune URLs.
- [x] Redact device coordinates, auth and response bodies.
- [x] Fail tune resolution closed while sdk.LiveOrigin cannot carry the LAN grant.
- [x] Cover the connector with synthetic fixtures, cancellation and concurrency tests.
- [ ] Add a same-capability tune-open contract and integrate it in the Core #239 owner flow.
- [ ] Replace deterministic source hashes with host-keyed opaque identities through Core #245.
- [x] Add TVHeadend as a separate, dormant connector change over the shared LAN seam.

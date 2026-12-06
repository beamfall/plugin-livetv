<p align="center">
  <img src=".github/brand/beamfall-logo.png" alt="Beamfall" width="96" height="96">
</p>

# Beamfall Live TV

The Live TV plugin adds live channels to
[Beamfall Core](https://github.com/beamfall/core) from sources you already
have: M3U playlists and XMLTV programme guides.

**Status: M3U/XMLTV playback plus a dormant, owner-authorized
Xtream-compatible parser/contract foundation.** The plugin supplies M3U live
channels and XMLTV guides to core through the plugin SDK's live source seam
(ADR-0244). Every product-facing Xtream method currently fails closed without
making a request, pending the structured owner-secret host capability in
[core#249](https://github.com/beamfall/core/issues/249).
Core compilation, secure configuration and the owner setup flow are tracked in
[core#239](https://github.com/beamfall/core/issues/239) and
[web#59](https://github.com/beamfall/web/issues/59).

## How it works

`NewProvider(cfg, fetcher)` returns an `sdk.LiveSourceProvider` for one live
Library. The fetcher is the host's bounded document fetch, so every request
goes through core's egress and SSRF limits.

- **Lineup.** The M3U playlist (`Config.PlaylistURL`, at most 32 MiB) becomes
  one Live Source per entry with an http or https stream: its title, channel
  number, logo and guide id. `Config.Groups` keeps only the named groups.
  Each source's key and locator is a hash of the entry's guide id, guide name
  or title, so core never stores a stream address or a credential.
- **Tuning.** `Resolve` maps a locator back to its stream when someone tunes
  in. Credentials in the stream address move into an `Authorization` header,
  and per-entry user agent and referrer options become request headers.
- **Guide.** The XMLTV guide (`Config.GuideURL`, or the address the playlist
  advertises; plain or gzip, at most 128 MiB fetched and 1 GiB decoded) is
  read as a stream. Programmes match sources by guide id, then by display
  name. A missing stop time is taken from the next programme. Ratings are
  normalized to the bundle's certification scale. A rating off the scale is
  passed through as-is, so a Profile ceiling withholds the entry.

Addresses and header values can carry credentials. `Config` redacts them in
every format, JSON and log output, and errors from the provider never include
them.

### Owner-authorized Xtream-compatible accounts

`NewXtreamProvider` validates a public HTTPS endpoint and an account the owner
explicitly attests they are authorized to use. It performs no network work.
`Categories`, `Lineup`, `Schedule` and `Resolve` return
`ErrXtreamHostTransportUnavailable` before invoking the generic fetcher. The
existing Core document fetch deliberately rejects credential-bearing query
parameters, so it cannot safely carry this protocol. Activation is blocked on
[core#249](https://github.com/beamfall/core/issues/249): Core must own URL
assembly from opaque secret references and return an origin-, purpose- and
secret-epoch-bound redacted receipt. Beamfall supplies no providers,
catalogues, credentials or discovery.

The synthetic-only internal foundation proves the intended hostile-input
behavior without claiming product integration: public-only HTTPS, exact final
URL, no redirects, per-request and whole-schedule deadlines, 16 MiB compressed
and 64 MiB decoded guide limits, a 64:1 expansion-ratio limit, JSON/XML scalar
and item bounds, request/work/parser concurrency bounds, cancellable
single-flight refresh publication and post-operation authorization checks.
Private provenance is redacted for `fmt`, Go syntax, JSON and structured logs.
The compatibility API has no trustworthy portable pagination contract, so the
foundation accepts one capped catalogue document and rejects excess items
rather than inventing page semantics.

The current internal locator hash is stable across category, order and display
name changes, but its non-secret namespace makes it an internal deduplication
key, not a non-enumerable client identifier. Client projection and activation
are blocked on Core's keyed re-identification contract in
[core#245](https://github.com/beamfall/core/issues/245). The structured request
receipt from core#249 must also be revalidated after each operation so an
account authorization or secret-epoch swap cannot publish stale data.

The protocol also places username and password in the live path. The current
URL-only `sdk.LiveOrigin` cannot prove that every host transport diagnostic and
receipt redacts those path segments. The dormant public `Resolve` returns the
fixed transport-unavailable error with an empty origin. The internal synthetic
foundation also never constructs that credential-bearing path. LAN/private
endpoints, catch-up and DRM remain unsupported until their owning Core/SDK
contracts can preserve the security and rights capability end to end.

## Source coverage and rights boundary

Beamfall can bundle connector code and synthetic conformance fixtures. It does
not bundle third-party channel lists, credentials, entitlement tokens, geo
workarounds or unlicensed restream providers. A stream being free to view does
not by itself grant Beamfall permission to redistribute its address or
catalogue.

| Source shape | Today | Safe delivery model |
| --- | --- | --- |
| Owner M3U + XMLTV | Implemented in this plugin; Core setup is pending | User supplies authorized endpoints and secret headers |
| HDHomeRun / TVHeadend / DVB backend | Not implemented ([#9](https://github.com/beamfall/plugin-livetv/issues/9)) | Bundle the connector; user connects owned hardware/backend through a device-bound LAN grant |
| Xtream-compatible account | Dormant bounded parser/contract foundation; every product method is blocked on core#249 and client IDs on core#245 ([#10](https://github.com/beamfall/plugin-livetv/issues/10)) | User connects an account they are authorized to use; Beamfall supplies no providers or lists |
| Official broadcaster / FAST | Generic M3U works when the owner has an endpoint; provenance/rights fields are missing ([#11](https://github.com/beamfall/plugin-livetv/issues/11)) | Bundle only metadata/endpoints explicitly licensed for redistribution; otherwise user-connected |
| Catch-up | Not represented by the SDK ([#11](https://github.com/beamfall/plugin-livetv/issues/11)) | Programme-bound replay window and tune-time origin; never arbitrary URL rewriting |
| Geo/auth/DRM protected | Basic/headers only; no DRM contract | Enforce declared boundaries and use a supported licensed flow, or fail clearly; never bypass protection |

Cross-provider identity and owner-reviewed alias/failover behavior are tracked
in [#12](https://github.com/beamfall/plugin-livetv/issues/12). The optional
signed lawful-source directory is tracked in
[core#240](https://github.com/beamfall/core/issues/240); it is provenance and
rights metadata, not a default stream catalogue. Local owner-connected OTA,
M3U and XMLTV playback remains a Free-tier capability
([cloud#70](https://github.com/beamfall/cloud/issues/70)).

## App Store boundary

The bundle declares `StoreSensitivity: "acquisition-adjacent"`. Clients
distributed through the App Store or Google Play never show a Library, a
navigation entry or a Layout bound to this plugin. The web client and the
directly distributed desktop builds do.

## Build and test

```sh
go test ./...
script/gate.sh         # gofmt, vet, coverage, govulncheck, golangci-lint
script/gate.sh race
```

## Security

Please report vulnerabilities privately. See [SECURITY.md](SECURITY.md).

## License

Beamfall Live TV is licensed under the GNU Affero General Public License,
version 3 only (AGPL-3.0-only). See [LICENSE](LICENSE).

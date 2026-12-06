<p align="center">
  <img src=".github/brand/beamfall-logo.png" alt="Beamfall" width="96" height="96">
</p>

# Beamfall Live TV

The Live TV plugin adds live channels to
[Beamfall Core](https://github.com/beamfall/core) from sources you already
have: M3U playlists and XMLTV programme guides.

**Status: M3U and XMLTV only.** The plugin supplies live channels and their
guide to core through the plugin SDK's live source seam (ADR-0244). Xtream
accounts are tracked in [#10](https://github.com/beamfall/plugin-livetv/issues/10);
they are not implemented today. Core compilation, secure configuration and the
owner setup flow are tracked in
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
| Xtream-compatible account | Not implemented ([#10](https://github.com/beamfall/plugin-livetv/issues/10)) | User connects an account they are authorized to use; Beamfall supplies no providers or lists |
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

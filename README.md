<p align="center">
  <img src=".github/brand/beamfall-logo.png" alt="Beamfall" width="96" height="96">
</p>

# Beamfall Live TV

The Live TV plugin adds live channels to
[Beamfall Core](https://github.com/beamfall/core) from sources you already
have: M3U playlists and XMLTV programme guides.

**Status: M3U/XMLTV playback, plus dormant foundations for owner-authorized
Xtream-compatible accounts and bounded HDHomeRun and TVHeadend LAN
connectors.** The plugin supplies M3U live channels and XMLTV guides to core
through the plugin SDK's live source seam (ADR-0244). Every product-facing
Xtream method currently fails closed without making a request; its parser
foundation consumes only the structured provider-client shape through closed
purposes. Core does not compose or configure either LAN foundation. Core
compilation, secure configuration, the owner setup flow and the device-bound
transport are tracked in [core#239](https://github.com/beamfall/core/issues/239)
and [web#59](https://github.com/beamfall/web/issues/59); activation remains
blocked on keyed opaque source identities in
[core#245](https://github.com/beamfall/core/issues/245).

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

### HDHomeRun on the local network

`NewHDHomeRunProvider` implements SiliconDust's official device HTTP API for
hardware an owner explicitly configures. It reads `discover.json`,
`lineup_status.json` and `lineup.json`; it does not use broadcast discovery,
scrape a web interface or bundle channel data. Device-auth values returned by
the API are ignored.

The connector does not relax the public fetcher's SSRF protection and never
opens a socket. Its `LANDeviceTransport` is a capability Core #239 must create
after an owner confirms one endpoint and Core pins one private address. Every
response is checked for a redirect, final-URL change and peer-address rebinding.
The configured DeviceID and observed model are checked again before each tune.
Lineup/status bytes, channel and string counts, request time and concurrency are
bounded. DRM-marked channels are omitted, stable stored locators reveal no
device or stream URL, and the device tuner count is enforced as the Library's
`MaxTunes`.

The current plugin SDK's `LiveOrigin` can carry only a URL, not the pinned LAN
capability. Returning that private URL would either fail the public SSRF gate or
allow a new DNS resolution at stream-open time. `Resolve` therefore fails
closed with `ErrLANDeviceStreamUnsupported`, even for a valid cached channel.
Core #239 must add a tune-open contract that carries the same device-bound
capability through the actual connection before this connector can have an
end-user activation path. The normal public-address egress gate remains
unchanged. The TVHeadend foundation below reuses that provider-neutral seam.

### Store-safe network tuner bundle

`TunerBundle()` (`livetv-tuner`) is the store path for Live TV (ADR-0244 D6): a
second bundle for a network broadcast tuner on the owner's home network that
declares no store sensitivity, so store-distributed clients may show its
Libraries. Its `tuner` library type asks for the tuner's address and device ID;
`TunerSetupValidator` checks them offline against the LAN binding's address
rules. It is declarative only: a host must not compose it until the HDHomeRun
connector's stream open and source identities above are supported. Guide data
from an owner-supplied XMLTV file is a follow-up.

### TVHeadend on the local network

`NewTVHeadendProvider` implements the read-only subset of TVHeadend's official
[JSON API](https://docs.tvheadend.org/documentation/development/json-api):
`/api/serverinfo` and one explicitly bounded
[`/api/channel/grid`](https://docs.tvheadend.org/documentation/development/json-api/api-description/channel)
page. It does not use discovery, administer TVHeadend, access a raw DVB device
or bundle channel data.

Use a dedicated non-admin TVHeadend account with only the web-interface and
streaming access needed for its assigned channels. Credentials support valid
UTF-8 but reject control characters (and a colon in the username), are sent
only in the bound request's Authorization header, and never enter a URL.

The connector sends HTTP Basic authentication only and has no Digest support.
TVHeadend's own default for "HTTP authentication type" (Configuration > General >
Base) is Digest (`config.http_auth = HTTP_AUTH_DIGEST`, `src/config.c`), which
answers a Basic request with 401. The owner must set it to "Plain (insecure)" or
"Both plain and digest" before configuring this connector, and should reach
TVHeadend only over the trusted local network because Basic sends the password
in the clear. `/api/serverinfo` is registered `ACCESS_ANONYMOUS` (`src/api.c`),
so the identity probe needs no credentials; the channel grid does.

The connector cannot relax the public fetcher's SSRF protection or open a
socket. Core #239 must supply a `LANDeviceTransport` already bound to the
owner-confirmed endpoint and one pinned private address. Each response is
checked for redirects, final-URL changes and peer rebinding. A fingerprint of
the documented server-info fields is checked before and after operations;
software upgrades intentionally require owner reconfirmation. API bytes,
channels, strings, request time and concurrency are bounded. Stable stored
locators reveal no endpoint, channel UUID or credential, and disabled channels
are omitted.

TVHeadend documents temporary tickets as a relative path plus a short-lived
secret, including through HTSP
[`getTicket`](https://docs.tvheadend.org/documentation/development/htsp/client-to-server-rpc-methods#getticket).
The current plugin SDK's `LiveOrigin` cannot preserve the pinned LAN capability
through the stream open, so `Resolve` does not request a ticket and fails closed
with `ErrLANDeviceStreamUnsupported`. Core #239 must add a same-capability
ticket-and-open contract before this connector can have an end-user activation
path. The normal public-address egress gate remains unchanged.

### Owner-authorized Xtream-compatible accounts

`NewXtreamProvider` accepts only non-secret account policy plus an opaque,
host-issued structured provider client. Core retains the endpoint, credentials,
request schema and receipt. Construction performs no network work.
`Categories`, `Lineup`, `Schedule` and `Resolve` return
`ErrXtreamHostTransportUnavailable` before invoking that client. The four
synthetic document paths select only closed account, category, catalogue and
guide purposes with no raw URL, credential, secret reference or transport
fallback. Beamfall supplies no providers, catalogues, credentials or discovery.

The synthetic-only internal foundation proves the intended hostile-input
behavior without claiming product integration: Core-owned public-only HTTPS,
no redirects, per-request and whole-schedule deadlines, 16 MiB compressed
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
[core#245](https://github.com/beamfall/core/issues/245). Core's composition
adapter validates each receipt's origin commitment, purpose, decision, byte
count and duration before returning bytes; the capability service separately
checks the bound secret epoch during resolution and rejects a successful body
that reflects credentials or the provider origin. An invalid, stale or
authority-reflecting capability result cannot reach the parser.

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
not itself grant Beamfall permission to redistribute its address or catalogue.

| Source shape | Today | Safe delivery model |
| --- | --- | --- |
| Owner M3U + XMLTV | Implemented in this plugin; Core setup is pending | User supplies authorized endpoints and secret headers |
| HDHomeRun | Dormant bounded foundation; no Core composition or stream resolution ([#9](https://github.com/beamfall/plugin-livetv/issues/9)) | User connects owned hardware through a device-bound LAN grant |
| TVHeadend | Dormant bounded foundation; no Core composition or stream resolution ([#9](https://github.com/beamfall/plugin-livetv/issues/9)) | User connects an owned backend through a device-bound LAN grant |
| Other DVR or DVB backend | Not implemented ([#9](https://github.com/beamfall/plugin-livetv/issues/9)) | Bundle the connector; user connects an owned backend through a device-bound LAN grant |
| Xtream-compatible account | Dormant bounded parser/contract foundation; every product method is blocked on owner setup, core#245, core#248 and a tagged SDK client contract ([#10](https://github.com/beamfall/plugin-livetv/issues/10)) | User connects an account they are authorized to use; Beamfall supplies no providers or lists |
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

## Virtual Channels (preview)

`VirtualBundle()` declares a separate shelf for channels made from owned media.
It is not registered by Core yet. It needs neither a tuner nor a stream URL.

Wrap the host's authorized channel lookup in a `VirtualProvider`. For each
request, return up to 200 playable items in channel order, with known durations,
a stable start time and the repeat setting. Filter for the acting profile
before returning any titles or durations. Equal windows and clocks give the
same programme. Changes to the visible items can shift the schedule.

Call `Tune(ctx, profileID, channelID, now)` for a read-only guide. Call it again
when the viewer presses play. The host must confirm queue replacement, start
the first media ID at the returned offset and mark playback with channel
context. Pause or seek stays in ordinary queue playback until the next tune.
Run `go test -run Virtual ./...` for conformance and scheduling examples.

# Add the first device-bound LAN tuner connector

Issue: beamfall/plugin-livetv#9. Core integration seam: beamfall/core#239.

Owners cannot currently connect a LAN HDHomeRun without weakening the public
document fetcher's SSRF policy. Add a separate provider-neutral transport that
is already bound by the host to one explicitly configured endpoint and one
pinned private address. The plugin never dials, resolves DNS, follows redirects
or mints a grant.

Implement the official HDHomeRun `discover.json`, `lineup_status.json` and
`lineup.json` HTTP API as the first connector over that seam. Device identity is
checked before every refresh, status read and tune. Lineup documents, status,
channel count, string sizes, request duration and request concurrency are
bounded. Stable opaque channel keys derive from device ID and guide number;
device auth and LAN coordinates never enter stored locators or diagnostics.

The returned source `MaxTunes` is the device tuner count. Core's Live Source
contract enforces that value across the Library. DRM-marked channels are not
offered. This change does not add discovery broadcasts, TVHeadend, guide data,
raw DVB access or a general private-network exception.

Core #239 must construct the bound transport during an owner-only setup flow and
add a tune contract that carries that same capability through the actual stream
open. Core #245 must also replace the connector's deterministic, unkeyed source
hashes with host-keyed opaque identities before activation. The current SDK
`LiveOrigin` carries only a URL, so `Resolve` explicitly fails unsupported
instead of exposing a private URL that could be re-resolved. Until both Core
contracts land, this provider is available to synthetic conformance tests but
is not composed by production or reachable from an end-user configuration path.

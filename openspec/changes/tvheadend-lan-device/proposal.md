# Add a device-bound TVHeadend connector foundation

Issue: beamfall/plugin-livetv#9. Core integration seam: beamfall/core#239.

Add a TVHeadend connector over a provider-neutral, owner-approved LAN transport.
The transport is pinned to one explicitly configured private endpoint and
address; the existing public-only document Fetcher remains unchanged. API
credentials are sent only as an Authorization header and are redacted from all
values that can be formatted, logged or encoded.

Use TVHeadend's documented `/api/serverinfo` and `/api/channel/grid` endpoints.
The owner confirms a deterministic fingerprint of the server name, software
version, API version and web root; every operation checks that identity before
and after reading data. Channel pages are explicitly limited, validated as one
bounded response and converted to stable opaque locators derived from the
server fingerprint and channel UUID.

TVHeadend documents five-minute HTTP tickets and HTSP `getTicket` as returning a
relative path plus a ticket. The current plugin SDK `LiveOrigin` can carry only
a URL, not the pinned LAN capability. The connector therefore does not request
a ticket and `Resolve` fails closed without returning an origin. Core #239 must
add a same-capability ticket-and-stream-open contract before this connector can
be wired to an owner flow. Core #245 must replace the deterministic, unkeyed
source hashes with host-keyed opaque identities before activation. Until both
contracts land, production does not compose or configure this foundation.

This slice does not implement HTSP framing, EPG ingestion, DVR control,
discovery, TVHeadend administration, persistent-auth URLs or raw DVB access.
It uses only synthetic fixtures and does not bundle credentials or channel
lists.

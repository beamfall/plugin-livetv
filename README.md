<p align="center">
  <img src=".github/brand/beamfall-logo.png" alt="Beamfall" width="96" height="96">
</p>

# Beamfall Live TV

The Live TV plugin adds live channels to
[Beamfall Core](https://github.com/beamfall/core) from sources you already
have: M3U playlists and XMLTV programme guides.

**Status: M3U and XMLTV.** The plugin supplies live channels and their guide to
core through the plugin SDK's live source seam (ADR-0244). Xtream Codes
accounts follow in CORE-3776. Core does not compile the plugin in yet: that
waits on the store denylists in CORE-2693, along with the screens where an
owner adds a playlist.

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

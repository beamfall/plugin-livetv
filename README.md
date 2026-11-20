<p align="center">
  <img src=".github/brand/beamfall-logo.png" alt="Beamfall" width="96" height="96">
</p>

# Beamfall Live TV

The Live TV plugin will add live channels to
[Beamfall Core](https://github.com/beamfall/core) from sources you already
have: M3U playlists, Xtream Codes accounts and XMLTV programme guides.

**Status: scaffold.** The bundle declares only its identity and its App Store
boundary. Building the plugin out waits on two decisions tracked in Beamfall's
ticket store:

- CORE-1704 — how live channels fit Beamfall's owned-catalog boundary, and the
  core extension point a live source needs (guide data, tuning, recording).
- CORE-2685 — this plugin: M3U, Xtream and XMLTV ingestion against that seam.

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

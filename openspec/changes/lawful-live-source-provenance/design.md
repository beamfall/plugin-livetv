# Design: live source provenance, availability, catch-up and protection

Tickets: CORE-4868 (plugin-sdk fields), CORE-4869 (Core persistence, projection and enforcement),
CORE-4871 (this plugin's emission). Identity foundation: CORE-4865 (branch
`claude/core-4865-lineup-identity`, not yet landed). Remaining identity work: CORE-4867.

This document proposes the wire shape the requirements in `specs/` need. Nothing here ships in
this plugin until a tagged plugin-sdk release carries the fields and Core stores and enforces them.
Field names are proposals for the SDK owners to accept or rename. The limits and fail-closed rules
are the requirements.

## Current contract

`sdk.LiveSource` (plugin-sdk v0.7.12) carries `Key`, `Number`, `Title`, `ArtworkRef`, `Locator` and
`MaxTunes`. `sdk.ScheduleSlot` carries programme text, times, tags, artwork and rating. Nothing
records where a source came from, where or when it may be played, whether it can be replayed, or
whether its origin is protected.

## Proposed SDK additions (CORE-4868)

Each addition is optional, so a provider that omits it validates as today. Core treats an absent
value as unknown and never as a grant.

```go
type LiveSource struct {
    // ...existing fields...
    Provenance   *LiveProvenance   // where the source came from
    Country      string            // ISO 3166-1 alpha-2, upper case; "" unknown
    Language     string            // BCP 47 tag, at most 35 bytes; "" unknown
    Availability *LiveAvailability // nil: unknown, never "worldwide, forever"
    CatchUp      *LiveCatchUp      // nil: no replay
    Protection   LiveProtection    // zero value: unknown
}

type LiveProvenance struct {
    Namespace   string // provider namespace: [a-z0-9-]{1,32}, e.g. "m3u", "hdhomerun"
    UpstreamID  string // "" when the upstream has none, else [A-Za-z0-9._-]{1,128}; not unique on its own (every playlist shares
                       // "m3u", and tvg-id repeats): identity is Namespace + UpstreamID + the
                       // variant the source Key carries, as the spec requires
    Attribution string // owner-visible credit; printable, at most 200 bytes, no URL
}

type LiveAvailability struct {
    Territories   []string  // ISO 3166-1 alpha-2, at most 64, sorted, unique; empty: not stated
    NotBefore     time.Time // zero: not stated
    NotAfter      time.Time // zero: not stated
    Authoritative bool      // a claim only: Core honours it solely from bundles the host grants
                            // rights authority (see Core responsibilities)
}

type LiveCatchUp struct {
    Window        time.Duration // replay reaches back this far; 1 minute to 30 days
    Authoritative bool
}

type LiveProtection uint8

const (
    ProtectionUnknown LiveProtection = iota
    ProtectionNone
    ProtectionAuthRequired   // the origin needs a credential Resolve adds
    ProtectionDRMUnsupported // DRM with no supported licensed flow: discoverable, not playable
)
```

`LiveSource.Validate` refuses the following. Its error names the key but never a value that could
be secret:

- a namespace or upstream id outside its charset or length (the upstream id charset excludes
  `/`, `:`, `@`, `?`, `=` and anything else a URL or token needs);
- an attribution with a URL, a control character or more than 200 bytes;
- a country or territory that is not two upper-case ASCII letters, more than 64 territories, or
  duplicates;
- a language tag that does not parse as BCP 47 or is longer than 35 bytes;
- `NotAfter` not after `NotBefore` when both are set;
- a catch-up window outside 1 minute to 30 days;
- a protection value outside the enum.

Conformance vectors in `sdktest` cover each refusal, plus a redaction vector: a refusal message
must not contain the upstream id, the attribution or the locator.

### Replay resolution

Catch-up gets its own optional interface, so a live provider without replay needs no change:

```go
type LiveReplayResolver interface {
    // ResolveReplay returns a programme-bound origin for the slot that starts
    // at programmeStart on the source with this locator, or ErrReplayUnavailable.
    ResolveReplay(ctx context.Context, locator string, programmeStart time.Time) (LiveOrigin, error)
}
```

Core calls it only when `programmeStart` is the start of a Schedule slot it holds for that
source, the slot has started (`programmeStart <= now`, so a future programme is never "within"
the window), and `now - programmeStart` is within the source's authoritative `CatchUp.Window`.
The provider checks the same conditions again at resolve time. Replay is playback, so
it must also pass every availability check a new tune does, evaluated at request time: an
authoritative `NotBefore`/`NotAfter` that excludes now, or authoritative `Territories` that exclude
the viewer or meet an unknown viewer territory, refuses replay even inside the catch-up window. The returned origin is
short-lived: Core must not persist it, cache it past the request, or put it in an API response.

## Core responsibilities (CORE-4869)

- Store the new fields with the source, keep them across refresh and backup, and project them
  through the API unchanged apart from redaction.
- Treat `Authoritative` as a claim. Core honours it only from a bundle the host grants rights
  authority (a host-side capability the bundle declares and the owner approves), and ignores it
  from every other provider, including the owner's own M3U playlist.
- Refuse a new tune when the source carries an authoritative availability that excludes the
  current time or the viewer's resolved territory, with a typed refusal. When authoritative
  `Territories` is non-empty and the viewer's territory is unknown, refuse too (fail closed).
  Unknown availability is not a refusal, but clients label it unknown.
- Refuse playback of `ProtectionDRMUnsupported` with a typed unsupported-protection reason.
- Offer replay only through `LiveReplayResolver`, only within the authoritative window, and only
  when the same availability checks as a new tune pass.
- Keep Core vocabulary domain-neutral: these are source metadata fields, not "Live TV" concepts.

## This plugin's emission (CORE-4871)

Once a tagged SDK carries the fields and Core enforces them. `m3u.Entry` does not read
`tvg-country` or `tvg-language` today; CORE-4871 adds both to the parser, bounded like the other
attributes.

| Field | M3U/XMLTV source |
|---|---|
| `Provenance.Namespace` | `"m3u"` |
| `Provenance.UpstreamID` | `tvg-id` only when it passes the `UpstreamID` rules above (`[A-Za-z0-9._-]`, at most 128 bytes), else unset; the CORE-4865 key carries the variant |
| `Provenance.Attribution` | unset: a playlist is the owner's own list, not a credited feed |
| `Country` | `tvg-country` when it is exactly one valid alpha-2 code, else unset |
| `Language` | `tvg-language` when it parses as one BCP 47 tag of at most 35 bytes, else unset (a longer valid tag is dropped, not truncated) |
| `Availability` | unset: playlist text is never authoritative |
| `CatchUp` | unset: `catchup`/`catchup-source` attributes are untrusted text, and a replay URL is never derived from them |
| `Protection` | `ProtectionAuthRequired` when the stream's own origin carries credentials (userinfo in the stream URL becomes an `Authorization` header at tune time), else `ProtectionUnknown`. `PlaylistHeaders` and `GuideHeaders` only apply to document fetches, and a per-entry User-Agent or Referer is not authentication, so neither decides it |

The Xtream, HDHomeRun and TVHeadend connectors set their own namespaces and upstream ids when their
host contracts (CORE-3776, CORE-3992, CORE-3777) land. Only a connector whose upstream is
authorized to state rights may set `Authoritative`.

## Risks

- A provider can lie in authoritative fields. Core honours them only from bundles granted rights
  authority host-side, never from the provider's own say-so, and still applies its own policy.
- Territory enforcement needs a viewer territory. Until Core resolves one, a source with
  authoritative territories is refused (fail closed); time windows are enforced regardless.
- Adding fields to `LiveSource` is additive for Go callers, but plugins built against an older SDK
  emit none of them, so Core must keep the unknown path.

# Design: live source provenance, availability, catch-up and protection

Tickets: CORE-4868 (plugin-sdk fields), CORE-4869 (Core persistence, projection and enforcement),
CORE-4871 (this plugin's emission). Identity foundation: CORE-4865. Remaining identity work:
CORE-4867.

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
    UpstreamID  string // the upstream's stable id within Namespace; printable, at most 128 bytes
    Attribution string // owner-visible credit; printable, at most 200 bytes, no URL
}

type LiveAvailability struct {
    Territories   []string  // ISO 3166-1 alpha-2, at most 64, sorted, unique; empty: not stated
    NotBefore     time.Time // zero: not stated
    NotAfter      time.Time // zero: not stated
    Authoritative bool      // true only when an authorized connector supplied it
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

- a namespace or upstream id outside its charset or length, or an upstream id containing `://`
  or `@`;
- an attribution with a URL, a control character or more than 200 bytes;
- a country or territory that is not two upper-case ASCII letters, more than 64 territories, or
  duplicates;
- a language tag that does not parse as BCP 47;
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

Core calls it only while `now - programmeStart` is within the source's authoritative
`CatchUp.Window`, and the provider checks the window again at resolve time. The returned origin is
short-lived: Core must not persist it, cache it past the request, or put it in an API response.

## Core responsibilities (CORE-4869)

- Store the new fields with the source, keep them across refresh and backup, and project them
  through the API unchanged apart from redaction.
- Refuse a new tune when the source carries an authoritative availability that excludes the
  current time or the viewer's resolved territory, with a typed refusal. Unknown availability is
  not a refusal, but clients label it unknown.
- Refuse playback of `ProtectionDRMUnsupported` with a typed unsupported-protection reason.
- Offer replay only through `LiveReplayResolver` and only within the authoritative window.
- Keep Core vocabulary domain-neutral: these are source metadata fields, not "Live TV" concepts.

## This plugin's emission (CORE-4871)

Once a tagged SDK carries the fields and Core enforces them:

| Field | M3U/XMLTV source |
|---|---|
| `Provenance.Namespace` | `"m3u"` |
| `Provenance.UpstreamID` | `tvg-id` only when it passes the `UpstreamID` rules above (printable, at most 128 bytes, no `://` or `@`), else unset; the CORE-4865 key already covers identity |
| `Provenance.Attribution` | unset: a playlist is the owner's own list, not a credited feed |
| `Country` | `tvg-country` when it is exactly one valid alpha-2 code, else unset |
| `Language` | `tvg-language` when it parses as one BCP 47 tag, else unset |
| `Availability` | unset: playlist text is never authoritative |
| `CatchUp` | unset: `catchup`/`catchup-source` attributes are untrusted text, and a replay URL is never derived from them |
| `Protection` | `ProtectionAuthRequired` when the stream's own origin carries credentials (userinfo in the stream URL becomes an `Authorization` header at tune time), else `ProtectionUnknown`. `PlaylistHeaders` and `GuideHeaders` only apply to document fetches, and a per-entry User-Agent or Referer is not authentication, so neither decides it |

The Xtream, HDHomeRun and TVHeadend connectors set their own namespaces and upstream ids when their
host contracts (CORE-3776, CORE-3992, CORE-3777) land. Only a connector whose upstream is
authorized to state rights may set `Authoritative`.

## Risks

- A provider can lie in authoritative fields. Only connectors the owner explicitly connected can
  set them, and Core still applies its own policy.
- Territory enforcement needs a viewer territory. Until Core resolves one, it enforces only time
  windows and reports territory as unknown.
- Adding fields to `LiveSource` is additive for Go callers, but plugins built against an older SDK
  emit none of them, so Core must keep the unknown path.

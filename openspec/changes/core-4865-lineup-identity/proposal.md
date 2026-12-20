# Deterministic M3U lineup identity and unambiguous guide matching

Ticket: CORE-4865 (`queue:core:main`). Issue: beamfall/plugin-livetv#12. Contract:
`lawful-live-source-provenance` ("Cross-provider identity never merges by display name alone").
Follow-up: CORE-4867 (owner-reviewed aliases, failover order and a host conflict surface).

## Why

Two M3U entries with the same guide id, name or title take a positional `-2`, `-3` suffix today,
so reordering a playlist moves a key, and its guide, recordings and favourites, to a different
stream. XMLTV display-name fallback attaches one guide channel to every source with that name and
merges several same-named guide channels into one source, so regional variants can show each
other's programmes.

## What Changes

- An entry whose identity (guide id, else name, else title) is unique keeps today's `ch-` key.
- Entries that share an identity get a `cv-` key derived from the identity and guide id plus
  their case-folded title and name. The key does not depend on playlist order, group or category, and never hashes
  the stream address, which can carry a credential.
- Entries identical in identity, guide id, title and name are one channel: the first in playlist order is
  kept and the rest are dropped. An identity whose entries are all identical keeps its `ch-` key.
- Display-name guide matching is used only for a one-to-one pair: the guide channel matches
  exactly one source, that source is matched by no other guide channel, the guide channel is not
  claimed by an exact guide id, and the source's own guide id is not in the guide. Everything
  else stays unmatched.
- The provider records bounded identity conflicts (`IdentityConflicts`): collapsed duplicates,
  shared identities and ambiguous guide names, with source keys and counts only.

## Behaviour change and migration

- A key that carried a positional suffix, and the first entry of a shared identity, get a new key
  on the next refresh. Core sees the old source go and a new one appear; nothing attaches to the
  wrong channel. Unique identities, the common case, keep their keys.
- Guide channels that previously fed several same-named sources, or several channels feeding one
  source by name, no longer do. Exact guide id matches are unchanged.

## Non-goals

- Owner aliases, failover priority and conflict review in Core (CORE-4867).
- Xtream, HDHomeRun and TVHeadend keys, which are already provider-scoped.

## Acceptance evidence

- Tests cover duplicate guide ids, same-name regional channels, reordered and regrouped
  playlists, Unicode confusables, conflicting guides and redaction of the conflict report.
- `openspec validate --all --strict` and `script/gate.sh` green.

## Rollback

Revert the change. Core does not compile this bundle in yet, so no stored data depends on the keys.

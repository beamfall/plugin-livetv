## Why

CORE-4968 brings clock-based tuning to owned media per ADR-0158. A viewer can join a programme already in progress without an idle stream.

## What Changes

Add a separate Virtual Channels bundle and a provider for a bounded, ordered window supplied by Core. Return a guide and a queue start position without exposing media addresses. Core registration, profile policy enforcement and playback remain host responsibilities. Existing live sources stay unchanged.

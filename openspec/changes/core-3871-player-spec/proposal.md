# Player Spec

CORE-3871 (ADR-0246): plugin-sdk v0.7.0 adds `Bundle.PlayerSpecs`, so a plugin declares how the player presents its Media instead of each client hardcoding it. Declare one `channel` spec: the `live` host preset: a live-edge control and scrubbing only within the DVR window. Every spec has `schemaVersion` 1 and an explicit `requiredCapabilities`.

Non-goals: change kinds, layouts, scrapers or parsing; set an items label (the items tab takes its title from the child kind's display label). Evidence: package tests (including `RunBundleConformance` and a test pinning the spec IDs with zero validator diagnostics), gofmt, lint and strict specs against plugin-sdk v0.7.0. Rollback: remove the specs; core falls back to the host preset for the media class.

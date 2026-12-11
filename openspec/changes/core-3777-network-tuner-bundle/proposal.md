# Add the store-safe network tuner bundle

Ticket: CORE-3777. Decision: ADR-0244 D6.

The playlist and Xtream sources in this module stay `acquisition-adjacent`, so
App Store and Play builds suppress every Library bound to the `livetv` bundle.
ADR-0244 D6 names the store path for Live TV: a second bundle in this module for
user-owned network broadcast tuners (HDHomeRun-class) that declares no store
sensitivity.

Add `TunerBundle()` (ID `livetv-tuner`) with one `tuner` library type whose
setup asks for the tuner's home-network address and its eight-character device
ID, the two values `HDHomeRunConfig` needs, and an offline
`TunerSetupValidator` that accepts only addresses `NewLANDeviceBinding` could
bind. The bundle shares the module's version and SDK range and the `channel`
Player Spec, and names no playlist, provider account or internet stream source
in any declared string.

Out of scope: composing the bundle in a host (the connector's `Resolve` stays
fail-closed until Core #239 carries the device-bound capability through the
stream open, and Core #245 keys source identities), guide data from an
owner-supplied XMLTV file, and TVHeadend, which can also ingest internet
playlists and so needs its own store review before it joins this bundle.

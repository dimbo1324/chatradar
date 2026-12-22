// The package comment: what the archive is and the three rules that hold in all of it.

// Package archive is the Telegram archive on disk (Q69): ChatImport's folder format, read and
// written byte for byte. No network and no Telegram here; the collector, the search index and the
// command line all stand on this package.
//
// Three rules hold everywhere:
//
//   - The JSONL parts are the only truth about messages; state.json is a cache of them.
//   - A line that was read is never serialised again. Rewriting a month carries the original
//     bytes, because a re-serialised line could lose fields this version does not know.
//   - Functions that stamp a time take it as an argument. Nothing here reads the clock.
package archive

package fixture

// words is a small neutral vocabulary for generated text. Changing it changes expected hashes of
// every generated fixture: bump fixture set versions if you edit it.
var words = []string{
	"account", "agenda", "amber", "anchor", "archive", "audit", "balance", "basket", "beacon", "binder",
	"budget", "cabinet", "calendar", "canvas", "capital", "carbon", "channel", "chapter", "circuit", "client",
	"cobalt", "column", "compass", "contract", "copper", "corner", "courier", "credit", "crystal", "delta",
	"desk", "draft", "eastern", "echo", "ledger", "engine", "estimate", "export", "falcon", "figure",
	"filter", "forecast", "forest", "freight", "garden", "gateway", "granite", "harbor", "horizon", "index",
	"invoice", "island", "journal", "kernel", "lantern", "library", "linear", "margin", "meadow", "memo",
	"meridian", "metric", "mirror", "module", "network", "notice", "oasis", "office", "orbit", "packet",
	"parcel", "pattern", "pebble", "pilot", "planner", "portal", "quarter", "quota", "radius", "record",
	"region", "report", "review", "river", "sample", "schedule", "section", "signal", "silver", "summit",
	"supply", "table", "tender", "thread", "timber", "transit", "update", "valley", "vector", "window",
}

// unicodeCorpus holds strings that commonly break text handling. Each entry documents why.
var unicodeCorpus = []string{
	"Caf\u00e9",                                // precomposed e-acute (NFC, U+00E9)
	"Cafe\u0301",                               // decomposed e-acute (NFD: e + U+0301), must NOT be normalised
	"\u05e9\u05dc\u05d5\u05dd",                 // right-to-left Hebrew
	"\u0645\u0631\u062d\u0628\u0627",           // right-to-left Arabic with joining
	"\U0001F469\u200d\U0001F467 family",        // ZWJ emoji sequence
	"\U0001F1F5\U0001F1F0\U0001F1EC\U0001F1E7", // regional-indicator flags (PK, GB)
	"\u6f22\u5b57\u304b\u306a\u30ab\u30ca",     // CJK + kana
	"Zalgo: Z\u0351\u0362a\u0353",              // stacked combining marks
	"tab\there",                                // control character inside text
	"line1\r\nline2",                           // CRLF line ending
	"\u200bzero\u200bwidth",                    // zero-width spaces
	"\U0001D518\U0001D52B math",                // astral-plane characters (surrogate pairs in UTF-16)
}

// dstCorpus holds instants on or around daylight-saving and calendar edges (all UTC).
var dstCorpus = []string{
	"2026-03-29T00:59:59Z",     // one second before EU summer-time switch (01:00 UTC)
	"2026-03-29T01:00:00Z",     // EU switch instant
	"2026-03-08T09:59:59Z",     // one second before US Pacific spring switch (02:00 PST = 10:00 UTC)
	"2026-10-25T00:30:00Z",     // EU autumn switch day: 02:30 CEST, first of two local 02:30s
	"2026-11-01T06:30:00Z",     // US Eastern autumn switch day: 01:30 EST, second of two local 01:30s
	"2028-02-29T12:00:00Z",     // leap day
	"2026-12-31T23:59:59Z",     // year boundary
	"2027-01-01T00:00:00Z",     // year boundary
	"2026-06-15T10:00:00.123Z", // millisecond precision
	"2026-06-15T10:00:00.5Z",   // sub-second, single digit
}

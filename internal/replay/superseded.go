package replay

// Content digests recorded by revisions whose installed content this build has
// since superseded, in revisions that left the recorded battles reproducing
// tick for tick. A recording carrying one of them still composes; the checksum
// that ends the playback reports any revision that did change the simulation.
// Every other digest must match the frozen content, so an install pointed at
// different content is still refused before the first tick.
//
// Adding an entry is a deliberate act, taken only after the whole recording set
// verifies against the new content. Name the revision that retired the digest,
// so the next reader can tell a known revision from a hole in the identity.
var supersededContentDigests = [][32]byte{
	// Retired by ab4e63c00: a build page's product tiles are now the 64x64
	// buttons, which moves the content manifest's build-menu entry without
	// changing any recorded outcome.
	{
		0x60, 0xc8, 0x18, 0x68, 0x1d, 0x31, 0xbe, 0xac,
		0xd5, 0xed, 0x4e, 0x57, 0x20, 0xbc, 0x4b, 0xd6,
		0x5e, 0xb5, 0x0b, 0xcc, 0xcd, 0xa4, 0x85, 0x77,
		0x04, 0x27, 0xe4, 0xa0, 0xd7, 0x28, 0xb9, 0xc3,
	},
	// Retired by the same revision: the modern and online fixtures recorded
	// the same content, so they share one digest.
	{
		0xdd, 0xd0, 0xa5, 0x6d, 0x38, 0x98, 0xca, 0xd1,
		0x7a, 0x2c, 0xd4, 0x4e, 0xec, 0xad, 0xb4, 0x53,
		0x5c, 0xf7, 0x5e, 0x0d, 0xba, 0xf9, 0x3a, 0x93,
		0x1c, 0x5c, 0x17, 0xf0, 0x0b, 0x58, 0x16, 0x8d,
	},
}

// supersededContent reports whether a recorded content digest is one this
// build still plays.
func supersededContent(d [32]byte) bool {
	for _, h := range supersededContentDigests {
		if h == d {
			return true
		}
	}
	return false
}

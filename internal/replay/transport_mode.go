package replay

// The transport-mode header extension records which pickup and drop legs a
// battle ran, because the legs are a simulation input: a recording played back
// under the other handling would diverge from the ticks it stored. The field
// is optional, so a recording written before it existed still plays, and a
// build that does not know it still reads the file.
const (
	// transportModeExtensionID identifies the transport-mode field. IDs are
	// assigned here, in ascending order, and never reused.
	transportModeExtensionID uint16 = 1
	// transportModeRetail is the payload of a battle that dispatched the
	// retail pickup and drop legs. Any other payload — absent, empty or zero —
	// means the direct link, which is the default handling.
	transportModeRetail byte = 1
)

// transportRetailFromHeader reports whether h recorded the retail transport
// legs. A header without the extension linked cargo directly.
func transportRetailFromHeader(h Header) bool {
	for _, field := range h.Extensions {
		if field.ID == transportModeExtensionID {
			return len(field.Data) == 1 && field.Data[0] == transportModeRetail
		}
	}
	return false
}

// withTransportMode returns fields with the transport-mode field carrying
// retail, keeping ascending ID order. A direct-link battle needs no field: the
// absent value already means the direct link, and leaving it out keeps
// recordings of the default handling byte-identical to what older builds
// wrote.
func withTransportMode(fields []HeaderExtension, retail bool) []HeaderExtension {
	if !retail {
		return fields
	}
	field := HeaderExtension{ID: transportModeExtensionID, Data: []byte{transportModeRetail}}
	for i, existing := range fields {
		if existing.ID == transportModeExtensionID {
			fields[i] = field
			return fields
		}
		if existing.ID > transportModeExtensionID {
			out := make([]HeaderExtension, 0, len(fields)+1)
			out = append(out, fields[:i]...)
			out = append(out, field)
			return append(out, fields[i:]...)
		}
	}
	return append(fields, field)
}

package replay

import "testing"

func TestTransportModeFieldRoundTrips(t *testing.T) {
	fields := withTransportMode(nil, true)
	if err := validateHeaderExtensions(fields); err != nil {
		t.Fatalf("validate: %v", err)
	}
	if !transportRetailFromHeader(Header{Extensions: fields}) {
		t.Fatal("retail field did not read back as retail")
	}
}

func TestTransportModeAbsentMeansDirect(t *testing.T) {
	if transportRetailFromHeader(Header{}) {
		t.Fatal("a header without the field must mean the direct link")
	}
	// A direct-link battle writes no field, so its header stays what older
	// builds wrote.
	if fields := withTransportMode(nil, false); len(fields) != 0 {
		t.Fatalf("direct link wrote %d fields", len(fields))
	}
}

func TestTransportModeKeepsAscendingIDs(t *testing.T) {
	fields := []HeaderExtension{{ID: 5, Data: []byte{1}}}
	got := withTransportMode(fields, true)
	if len(got) != 2 || got[0].ID != transportModeExtensionID || got[1].ID != 5 {
		t.Fatalf("fields not in ascending order: %+v", got)
	}
	if err := validateHeaderExtensions(got); err != nil {
		t.Fatalf("validate: %v", err)
	}
	// Recording twice must not duplicate the field.
	if again := withTransportMode(got, true); len(again) != 2 {
		t.Fatalf("field duplicated: %+v", again)
	}
}

func TestTransportModeOnlyOneByteIsRetail(t *testing.T) {
	for _, data := range [][]byte{nil, {}, {0}, {1, 0}, {2}} {
		h := Header{Extensions: []HeaderExtension{{ID: transportModeExtensionID, Data: data}}}
		if transportRetailFromHeader(h) {
			t.Fatalf("payload %v read as retail", data)
		}
	}
}

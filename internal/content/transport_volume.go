// This file: transport hold volume [04 §10.2] gate 3.
//
// Retail's engine only derives the vertical extent from model geometry; the X
// and Z extents come from the authored footprint (formats/three_do.go
// ModelTop). A hold therefore measures a piece as footprint area times model
// height, and the carrier's capacity point is a fixed multiple of that volume.
package content

// transportVolumeScale is the model volume one transportcapacity point holds.
// Calibrated so a stock Arm transport ship (transportcapacity 20) takes seven
// cormist and five corgol, which is the shipped behaviour.
const transportVolumeScale = 60

// TransportCost is the hold volume one piece occupies: footprint area times
// model height. Negative or absent values contribute nothing.
func (d *UnitDef) TransportCost() int64 {
	if d == nil {
		return 0
	}
	x := int64(d.FootprintX)
	if x < 0 {
		x = 0
	}
	z := int64(d.FootprintZ)
	if z < 0 {
		z = 0
	}
	top := int64(d.ModelTop)
	if top < 0 {
		top = 0
	}
	cost := x * z * top
	if cost <= 0 {
		// A definition without model geometry still occupies the hold; without
		// this floor an unmodelled piece would be weightless and a hold would
		// never fill.
		return 1
	}
	return cost
}

// TransportHold is the carrier's hold volume in the same units as
// TransportCost. A zero or negative capacity holds nothing.
func (d *UnitDef) TransportHold() int64 {
	if d == nil {
		return 0
	}
	cap := int64(d.TransportCapacity)
	if cap <= 0 {
		return 0
	}
	return cap * transportVolumeScale
}
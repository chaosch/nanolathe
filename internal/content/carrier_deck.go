package content

// CarriesFreight answers whether a hull can take a hold at all, which is a
// wider question than canload.
//
// canload is the retail answer and the one the engine's own Load and Unload
// orders read. The MOD transports that swing their arms from their own script
// comment canload out and declare the deck instead -- transportcapacity, or
// transportmaxunits -- because their loading is engine state their script polls,
// not an order the hull is given. Both kinds carry freight, so both kinds must
// show the transport row and take a drawn box; only the first kind still runs
// the retail order.
func (u *UnitDef) CarriesFreight() bool {
	if u == nil {
		return false
	}
	return u.CanLoad || u.TransportCapacity > 0 || u.TransportMaxUnits > 0
}

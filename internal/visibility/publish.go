// Observer publication and retirement: C2, C3, C5, C6 [PLAN_05 WU-05-2].

package visibility

import (
	"runtime"
	"sync"
)

// Publish publishes an observer's footprint [03 §3.2] C2-C6.
//
// Mode bit 2 selects the raster shape only; both paths write the same word mask
// and the same per-player byte refcount [C2].
func (s *Service) Publish(owner PlayerID, cx, cz int32, heightByte uint8, radius int32) {
	s.publish(owner, cx, cz, heightByte, radius, nil)
}

// publish is Publish's body. A non-nil record collects every cell the walk
// visits, in visit order, and is returned extended; Refresh keeps it as the
// footprint's removal record (removalRecord). A publication that returns
// before walking returns nil, which leaves its removal to the walk.
func (s *Service) publish(owner PlayerID, cx, cz int32, heightByte uint8, radius int32, record []int32) []int32 {
	if s == nil || !validPlayer(owner) || s.wordMask == nil || s.W == 0 || s.H == 0 {
		return nil
	}
	cells := s.walkCells(owner, cx, cz, heightByte, radius, record)
	changed := s.applyCells(owner, cells)
	// Only a LOCAL player's cell change clears the fog-cache-valid bit and wakes
	// the composer; remote players' changes dirty nothing [03 §3.2] C15.
	if s.localSide(owner) && changed {
		s.invalidatePresentation()
	}
	return cells
}

// walkCells collects the cells one publication visits, in visit order, without
// touching a grid. Both rasters read only authored data fixed for the battle —
// the shape table, the ray tables and the load-time LOS words [03 §3.2] — and
// the throttled observer records this service keeps, so a walk with the same
// inputs returns the same cells wherever it runs. RefreshBatch relies on that
// and walks on worker goroutines, then applies the collected lists here.
func (s *Service) walkCells(owner PlayerID, cx, cz int32, heightByte uint8, radius int32, cells []int32) []int32 {
	visit := func(idx int) { cells = append(cells, int32(idx)) }
	if s.mode&ModeTerrainRay != 0 {
		s.walkTerrainRay(cx, cz, heightByte, radius, visit)
	} else {
		s.walkSpriteMask(cx, cz, radius, visit)
	}
	return cells
}

// applyCells writes a walked cell list into the grids: the history bit per
// local-visible cell and the per-player current-coverage count. The order of
// the list is the raster's visit order, and every write it performs is
// commutative — a bit set and a count added — so the result of a list does not
// depend on which goroutine collected it.
func (s *Service) applyCells(owner PlayerID, cells []int32) bool {
	// Disabled stores are prefilled by rebuild and are not publication
	// targets. This also makes the dirty result describe the selected mode.
	history := s.mode.HistoryEnabled()
	current := s.mode.CurrentEnabled()
	changed := false
	if history {
		changed = s.setWordCells(owner, cells)
	}
	if current {
		// One hoisted pass over the owner's grids instead of a lookup per cell.
		changed = s.incCells(owner, cells, s.coverageSaturates()) || changed
	}
	return changed
}

// Unpublish removes an observer's contribution from the byte refcount. The word
// mask never decrements — it is cleared only by a full rebuild [03 §3.2] C4.
func (s *Service) Unpublish(owner PlayerID, cx, cz int32, heightByte uint8, radius int32) bool {
	if s == nil || !validPlayer(owner) || s.wordMask == nil || s.W == 0 || s.H == 0 {
		return false
	}
	changed := false
	saturates := s.mode.CurrentEnabled() && s.coverageSaturates()
	visit := func(idx int) {
		if s.mode.CurrentEnabled() {
			changed = s.decByteGrid(idx, owner, saturates) || changed
		}
	}
	if s.mode&ModeTerrainRay != 0 {
		s.walkTerrainRay(cx, cz, heightByte, radius, visit)
	} else {
		s.walkSpriteMask(cx, cz, radius, visit)
	}
	if s.localSide(owner) && changed {
		s.invalidatePresentation()
	}
	return changed
}

// removalRecord is the exact cell sequence one Refresh publication visited,
// with the walk inputs that produced it. Both rasters are pure functions of
// those inputs and of authored data fixed for the battle — the shape table,
// the ray tables and the load-time LOS words [03 §3.2] — so a removal whose
// footprint carries the same inputs, under the same raster, would walk exactly
// these cells in this order. Replaying them applies the same decrements in the
// same order without walking the shape a second time: a moved observer used to
// pay two walks a tick, one to publish and one to remove.
//
// The record is derived storage, never simulation state: no checkpoint or
// save carries it, and a footprint with no matching record — a mode-refresh
// publication, a raster switch, a record dropped by a rebuild — removes by
// walking, which stays the reference behaviour.
type removalRecord struct {
	ray        bool
	cx, cz     int32
	heightByte uint8
	radius     int32
	cells      []int32
}

// matches reports whether the record was produced by the walk a removal of
// old would run now.
func (r *removalRecord) matches(old footprint, ray bool) bool {
	return r != nil && r.cells != nil && r.ray == ray && r.cx == old.cx && r.cz == old.cz &&
		r.heightByte == old.heightByte && r.radius == old.radius
}

// unpublishRecorded is Unpublish replaying a removal record instead of
// walking: the same entry test, the same decrements in the same order under
// the same arithmetic — wrapping bytes or the saturating wide count, whichever
// the bound rule answers now — and the same local invalidation.
func (s *Service) unpublishRecorded(owner PlayerID, cells []int32) bool {
	if s == nil || !validPlayer(owner) || s.wordMask == nil || s.W == 0 || s.H == 0 {
		return false
	}
	changed := false
	saturates := s.mode.CurrentEnabled() && s.coverageSaturates()
	if s.mode.CurrentEnabled() {
		changed = s.decCells(owner, cells, saturates)
	}
	if s.localSide(owner) && changed {
		s.invalidatePresentation()
	}
	return changed
}

// dropRemovalRecords discards every removal record. Any later removal walks.
func (s *Service) dropRemovalRecords() {
	if s != nil {
		s.removalRecords = nil
	}
}

// spriteShapeIndex quantizes a sight radius to a shape index [03 §3.2] C2 [P0-18].
//
// Common quantization q = floor(radius/32) via (s+(s>>31&0x1F))>>5 then idx=clamp(q-5,0,nsMask-1).
// The -5 is an INDEX bias, not a radius reduction: shape k covers a radius of
// k+5 tiles, so the subtraction is undone by the frame geometry. The division
// floors via signed bias (s>>31 &0x1F) which differs from truncation only for negative radii,
// where the clamp absorbs the difference but the formula is preserved for bit-exactness [P0-18].
func (s *Service) spriteShapeIndex(radius int32) int {
	n := s.shapes.Count()
	if n == 0 {
		return -1
	}
	q := int(floorDiv32(radius)) - 5 // [P0-18] q=floor(r/32) via (s+(s>>31&0x1F))>>5
	if q < 0 {
		q = 0
	}
	if q >= n {
		q = n - 1
	}
	return q
}

// rayTableIndex quantizes a sight radius to the terrain-ray table GROUP
// g = clamp(floor(radius/32), 0, numtables-1) [03 §3.2] C2 [P0-18][SC9].
//
// The table-by-index accessor is one-based, so the record read for group g is
// g-1 — and that record was filled from the section named TABLE g, because the
// loader builds each slot's section name from the slot plus one. The two
// off-by-ones cancel: group g walks TABLE g [03 R-COMP-02 §1]. walkTerrainRay
// hands g-1 to raySpokes, which indexes the compiled slot list.
func (s *Service) rayTableIndex(radius int32) int {
	n := s.rayTableCount()
	if n == 0 {
		return -1
	}
	q := int(floorDiv32(radius)) // [P0-18] q=floor(r/32) via (s+(s>>31&0x1F))>>5
	if q < 0 {
		q = 0
	}
	if q >= n {
		q = n - 1
	}
	return q
}

// floorDiv32 implements q = floor(radius/32) via (s+(s>>31&0x1F))>>5 [P0-18][03 §3.2].
func floorDiv32(s int32) int32 {
	return (s + (s >> 31 & 0x1F)) >> 5
}

// walkSpriteMask visits every covered cell of the authored shape [03 §3.2] C3.
//
// Clipping is start-inclusive/end-exclusive: right and bottom ends clip to the
// half-resolution grid, negative left and top origins skip to max(0, -origin),
// every bounds compare is unsigned so signed underflow cannot wrap into border
// cells, and only opaque mask bytes touch the grids.
func (s *Service) walkSpriteMask(cx, cz, radius int32, visit func(idx int)) {
	i := s.spriteShapeIndex(radius)
	shape := s.shapes.Shape(i)
	if shape == nil {
		// No authored shape table: publish nothing rather than synthesize a
		// footprint. A fabricated circle is worse than an absent one — it is
		// indistinguishable from real coverage at every call site.
		return
	}
	ox := cx - shape.AnchorX
	oz := cz - shape.AnchorY
	startX, startZ := int32(0), int32(0)
	if ox < 0 {
		startX = -ox // skip to max(0, -origin) [C3]
	}
	if oz < 0 {
		startZ = -oz
	}
	for dz := startZ; dz < shape.H; dz++ {
		gz := oz + dz
		if uint32(gz) >= uint32(s.H) { // unsigned compare [C3]
			continue
		}
		for dx := startX; dx < shape.W; dx++ {
			gx := ox + dx
			if uint32(gx) >= uint32(s.W) {
				continue
			}
			if !shape.Covers(dx, dz) { // transparent sentinel [C3]
				continue
			}
			visit(int(gz*s.W + gx))
		}
	}
}

// walkTerrainRay visits every cell the horizon rule admits [03 §3.2] C5.
//
// The origin cell is admitted unconditionally before any spoke is walked. Each
// spoke step bounds-checks unsigned BEFORE any terrain read, and is admitted
// only when its height-relative slope strictly exceeds the retained horizon —
// equality fails. The retained numerator/distance pair starts at (-1, 0) per
// spoke and step distances count from one:
//
//	admit iff retainedNumerator*stepDistance < candidateDiff*retainedDistance
//
// The candidate difference comes from the LOW byte of the aggregated two-byte
// terrain word. After admission the HIGH byte is tested with the identical
// comparison against the same retained pair, and only then does the pair become
// that high-byte difference and step distance.
func (s *Service) walkTerrainRay(cx, cz int32, heightByte uint8, radius int32, visit func(idx int)) {
	if s.terrain == nil {
		return
	}
	g := s.rayTableIndex(radius)
	if g < 0 {
		return
	}
	// Group g reads slot g-1, which the loader filled from the section named
	// TABLE g, so group g walks TABLE g and covers exactly g cells — the same
	// extent the sprite-mask raster's index bias produces [03 R-COMP-02 §1].
	// The surviving off-by-one is at the top: the clamp stops at numtables-1
	// while the one-based accessor would need numtables, so the last loaded
	// table (TABLE 9 with the reference install's declared nine) is unreachable,
	// as are its three undeclared sections (SC9).
	//
	// Group 0 (sightdistance < 32) reads the record 16 bytes BEFORE the table
	// list's storage in retail, and what those bytes hold at run time is still
	// Unknown [03 R-COMP-02 §1]; the doc sanctions an empty line list as a
	// stated divergence, so only the origin is admitted. That divergence is
	// unobservable on stock content: WU-19-158's census of all 278 stock
	// definitions found every one authoring a sightdistance, the smallest being
	// 55, so the lowest group any stock unit selects is 1 and group 0 is never
	// reached [03 R-COMP-02 §1]. It becomes visible only under a mod, and only
	// a retail capture of such a unit could settle what retail draws there.
	var spokes [][]step
	if g >= 1 {
		spokes = s.raySpokes(g - 1)
	}
	// Origin admitted unconditionally when the selected authored table exists
	// [C5]. A missing table is an absent asset, not a synthetic one.
	if uint32(cx) < uint32(s.W) && uint32(cz) < uint32(s.H) {
		visit(int(cz*s.W + cx))
	}
	for _, spoke := range spokes {
		retainedNum, retainedDen := int32(-1), int32(0)
		for _, step := range spoke {
			gx, gz := cx+step.dx, cz+step.dz
			// Skip out-of-map points before any terrain read [03 R-VIS-01 §3].
			// Later authored points can re-enter; their original ordinal remains
			// the denominator even when intervening points were skipped.
			if uint32(gx) >= uint32(s.W) || uint32(gz) >= uint32(s.H) {
				continue
			}
			lo, hi := s.terrain.LOSHeightWord(gx, gz)
			candidateDiff := int32(lo) - int32(heightByte)
			// Strictly greater; an exact tie never admits [C5]. With the
			// retained pair still (-1, 0) the right side is zero and the left
			// is negative, so the first candidate on each spoke admits.
			if int64(retainedNum)*int64(step.dist) >= int64(candidateDiff)*int64(retainedDen) {
				continue
			}
			visit(int(gz*s.W + gx))
			// The high byte gates the horizon UPDATE, not the admission [C5].
			highDiff := int32(hi) - int32(heightByte)
			if int64(retainedNum)*int64(step.dist) < int64(highDiff)*int64(retainedDen) {
				retainedNum, retainedDen = highDiff, step.dist
			}
		}
	}
}

// Refresh is the throttled per-observer entry point [03 §3.2] C6.
//
// Nothing is recomputed unless something the raster depends on moved. In
// terrain-ray mode that is: coverage tile X changed, tile Y changed, or the
// observer height byte moved by MORE than 5. Sprite-mask mode substitutes a
// changed quantized-radius byte for the height test.
//
// On a refresh the old footprint is removed first — current coverage must be
// enabled, and, ray branch only, the old height byte must have been nonzero;
// the sprite branch carries no such guard [03 R-VIS-01 §2] — the new origin is
// stored, and the new raster publishes. Only terrain-ray rejects an out-of-bounds
// observer cell; sprite masks clip their footprint even when the center is off-map.
//
// Publish and Unpublish remain the unconditional primitives underneath; this is
// the state machine that decides whether to call them.
func (s *Service) Refresh(id ObserverID, ob Observer) {
	s.refresh(id, ob, nil)
}

// refresh is Refresh's body. A non-nil walked list is that observer's raster
// cells, already collected by walkCells: RefreshBatch walks on worker
// goroutines and commits each list here, in the batch's own order, so every
// grid write and every presentation invalidation still happens on the caller's
// goroutine exactly as a serial Refresh would.
func (s *Service) refresh(id ObserverID, ob Observer, walked []int32) {
	if s == nil || !validPlayer(ob.Owner) || s.wordMask == nil {
		return
	}
	if s.footprints == nil {
		s.footprints = make(map[ObserverID]footprint)
	}
	ray, quantized, storedCX, storedCZ, storedByte := s.storedRaster(ob)

	old, had := s.footprints[id]
	record := s.removalRecords[id]
	if had {
		if !s.rasterChanged(old, ob, ray, storedCX, storedCZ, storedByte) {
			return // throttled even when no active contribution remains [C6]
		}
		if old.live {
			s.removeFootprint(old, record)
		}
	}

	next := footprint{
		owner: ob.Owner, cx: ob.CX, cz: ob.CZ, heightByte: ob.HeightByte,
		radius: ob.Radius, quantized: quantized,
		storedCX: storedCX, storedCZ: storedCZ, storedByte: storedByte,
	}
	// Only the ray branch rejects an off-map observer cell. Circular masks
	// still publish their clipped overlap [03 R-VIS-01 §2].
	if ray && (uint32(ob.CX) >= uint32(s.W) || uint32(ob.CZ) >= uint32(s.H)) {
		s.footprints[id] = next
		return
	}
	next.live = true
	s.footprints[id] = next
	if record == nil {
		if s.removalRecords == nil {
			s.removalRecords = make(map[ObserverID]*removalRecord)
		}
		record = &removalRecord{cells: make([]int32, 0, 64)}
		s.removalRecords[id] = record
	}
	previous := record.cells
	cells := walked
	if cells == nil {
		if s.CurrentEnabled() || s.HistoryEnabled() {
			cells = s.walkCells(ob.Owner, ob.CX, ob.CZ, ob.HeightByte, ob.Radius, record.cells[:0])
		} else {
			// Both rasters are disabled: every cell a walk could produce would
			// be applied to a store that writes nothing, so the record keeps the
			// buffer it already owns and the pass costs no raster walk [03 §3.1].
			cells = previous[:0]
		}
	}
	changed := s.applyCells(ob.Owner, cells)
	*record = removalRecord{ray: ray, cx: ob.CX, cz: ob.CZ, heightByte: ob.HeightByte, radius: ob.Radius,
		cells: cells}
	if walked != nil && previous != nil {
		// The record now owns the walked list; the list it replaced becomes this
		// observer's idle buffer for the next batch walk, so a stamp sweep
		// allocates a cell list once instead of once per tick.
		if s.walkScratch == nil {
			s.walkScratch = make(map[ObserverID][]int32)
		}
		s.walkScratch[id] = previous[:0]
	}
	// Only a LOCAL player's cell change clears the fog-cache-valid bit and wakes
	// the composer; remote players' changes dirty nothing [03 §3.2] C15.
	if s.localSide(ob.Owner) && changed {
		s.invalidatePresentation()
	}
}

// storedRaster resolves an observer's raster inputs and the saved record the
// refresh throttle compares: the raster branch, the quantized radius, and the
// stored origin/byte each branch keeps [03 §3.2] C6.
func (s *Service) storedRaster(ob Observer) (ray bool, quantized int32, storedCX, storedCZ int32, storedByte uint8) {
	ray = s.mode&ModeTerrainRay != 0
	quantized = int32(s.spriteShapeIndex(ob.Radius))
	if ray {
		quantized = int32(s.rayTableIndex(ob.Radius))
	}
	storedCX, storedCZ = ob.CX, ob.CZ
	storedByte = ob.HeightByte
	if !ray {
		storedCX, storedCZ = s.spriteStoredOrigin(ob.CX, ob.CZ, ob.Radius)
		storedByte = uint8(quantized)
	}
	return ray, quantized, storedCX, storedCZ, storedByte
}

// rasterChanged is the refresh throttle of [03 §3.2] C6: an observer is
// republished only when its owner, stored origin or stored byte moved — and in
// terrain-ray mode the height byte by strictly more than 5.
func (s *Service) rasterChanged(old footprint, ob Observer, ray bool, storedCX, storedCZ int32, storedByte uint8) bool {
	moved := old.owner != ob.Owner || old.storedCX != storedCX || old.storedCZ != storedCZ
	changed := old.storedByte != storedByte
	if ray {
		d := int32(ob.HeightByte) - int32(old.storedByte)
		if d < 0 {
			d = -d
		}
		changed = d > 5 // strictly more than 5 [C6]
	}
	return moved || changed
}

// RefreshBatch publishes a run of observers in the given order, which is the
// order the caller would pass them to Refresh. Each observer's raster is
// walked on a worker goroutine — the walk reads only authored data and the
// terrain's load-time LOS words, never a grid — and the collected cell lists
// are applied on the caller's goroutine one observer at a time. The throttled
// observers are not walked at all.
//
// The result is exactly the serial result: the same grids, the same fog marks,
// the same presentation invalidation, and the same removal records, because
// every stateful step still runs in the caller's order. Only the pure walks
// move, so the worker count cannot change any outcome.
func (s *Service) RefreshBatch(ids []ObserverID, observers []Observer) {
	if s == nil || len(ids) == 0 || len(ids) != len(observers) {
		return
	}
	if len(ids) == 1 {
		s.Refresh(ids[0], observers[0])
		return
	}
	if !s.CurrentEnabled() && !s.HistoryEnabled() {
		// Neither raster is on, so the batch owes no walk and no write: hand
		// every observer to the serial refresh in caller order, which retires
		// its record in place instead of walking a raster nobody reads [03 §3.1].
		for i := range ids {
			s.refresh(ids[i], observers[i], nil)
		}
		return
	}
	s.prewarmRasterTables(observers)
	walked := make([][]int32, len(ids))
	workers := runtime.GOMAXPROCS(0) - 1
	if workers > len(ids) {
		workers = len(ids)
	}
	if workers > 1 {
		chunk := (len(ids) + workers - 1) / workers
		var wg sync.WaitGroup
		for start := 0; start < len(ids); start += chunk {
			end := start + chunk
			if end > len(ids) {
				end = len(ids)
			}
			wg.Add(1)
			go func(start, end int) {
				defer wg.Done()
				for i := start; i < end; i++ {
					if s.unchangedAfterLast(ids[i], observers[i]) {
						continue // Refresh will throttle it; no walk is owed
					}
					walked[i] = s.walkCells(observers[i].Owner, observers[i].CX, observers[i].CZ,
						observers[i].HeightByte, observers[i].Radius, s.walkBuffer(ids[i]))
				}
			}(start, end)
		}
		wg.Wait()
	} else {
		for i := range ids {
			if s.unchangedAfterLast(ids[i], observers[i]) {
				continue
			}
			walked[i] = s.walkCells(observers[i].Owner, observers[i].CX, observers[i].CZ,
				observers[i].HeightByte, observers[i].Radius, s.walkBuffer(ids[i]))
		}
	}
	for i := range ids {
		s.refresh(ids[i], observers[i], walked[i])
	}
}

// walkBuffer is the observer's idle cell list for a batch walk, or nil on its
// first publication. Reading the map is safe while workers walk: the batch
// writes no record until its serial apply phase, and each buffer belongs to one
// observer.
func (s *Service) walkBuffer(id ObserverID) []int32 {
	if s == nil || s.walkScratch == nil {
		return nil
	}
	return s.walkScratch[id]
}

// unchangedAfterLast reports whether Refresh would return before walking:
// the observer's saved record under the current raster still matches.
func (s *Service) unchangedAfterLast(id ObserverID, ob Observer) bool {
	if s == nil || s.footprints == nil {
		return false
	}
	old, ok := s.footprints[id]
	if !ok {
		return false
	}
	ray, _, storedCX, storedCZ, storedByte := s.storedRaster(ob)
	return !s.rasterChanged(old, ob, ray, storedCX, storedCZ, storedByte)
}

// prewarmRasterTables builds each selected ray table's spoke cache before any
// worker reads it. The cache is filled lazily on first use and is never written
// again, so filling it here keeps the parallel walks read-only.
func (s *Service) prewarmRasterTables(observers []Observer) {
	if s == nil || s.rayTables == nil || s.mode&ModeTerrainRay == 0 {
		return
	}
	for _, ob := range observers {
		if g := s.rayTableIndex(ob.Radius); g >= 1 {
			s.raySpokes(g - 1)
		}
	}
}

// RetireObserver removes the stored current-coverage footprint, rather than
// reconstructing one from a unit that may already have moved or changed owner.
// It returns whether local presentation was dirtied [03 §3.2].
func (s *Service) RetireObserver(id ObserverID) bool {
	if s == nil || s.footprints == nil {
		return false
	}
	old, ok := s.footprints[id]
	if !ok {
		return false
	}
	dirty := s.removeFootprint(old, s.removalRecords[id])
	delete(s.footprints, id)
	delete(s.removalRecords, id)
	return dirty
}

// removeFootprint decides the removal by branch, because the stored coverage
// byte means something different in each [03 R-VIS-01 §2] "The stored coverage
// byte carries two different quantities":
//
//   - ray branch: heightByte is the emitter height byte, and retail guards its
//     removal call on storedByte != 0 — kept below.
//   - sprite branch: the "stored coverage byte" retail guards nothing on is
//     the quantized SHAPE INDEX, which this footprint keeps in `quantized`, not
//     `heightByte`; index 0 is a legitimate published shape (any sightdistance
//     below 192 clamps to it), so gating removal on `heightByte == 0` — a field
//     that is not even the sprite branch's stored byte — leaked coverage for
//     every such unit that moved. Retail's sprite removal call carries NO
//     nonzero guard at all [03 R-VIS-01 §2] "Retail edge, stated as a
//     contract"; `old.live` (already required above) is what bounds retail's
//     own unbalanced first-refresh decrement — a record that was never
//     actually published is never removed here, without reproducing that
//     decrement itself.
//
// record, when it matches old under the current raster, replays the cells
// old's publication visited instead of walking them again (removalRecord).
func (s *Service) removeFootprint(old footprint, record *removalRecord) bool {
	if s == nil || !old.live || !s.mode.CurrentEnabled() {
		return false
	}
	ray := s.mode&ModeTerrainRay != 0
	if ray && old.heightByte == 0 {
		return false // ray branch's storedByte != 0 guard [03 R-VIS-01 §2]
	}
	var changed bool
	if record.matches(old, ray) {
		changed = s.unpublishRecorded(old.owner, record.cells)
	} else {
		changed = s.Unpublish(old.owner, old.cx, old.cz, old.heightByte, old.radius)
	}
	return s.localSide(old.owner) && changed
}

// Forget drops an observer's stored footprint without touching the grids. The
// caller unpublishes first when it wants the coverage removed.
func (s *Service) Forget(id ObserverID) {
	if s != nil && s.footprints != nil {
		delete(s.footprints, id)
	}
	if s != nil {
		delete(s.removalRecords, id)
	}
}

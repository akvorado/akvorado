// SPDX-FileCopyrightText: 2022 Free Mobile
// SPDX-License-Identifier: AGPL-3.0-only

package bmp

import (
	"iter"
	"net/netip"
	"slices"
	"sync"
	"sync/atomic"
	"unsafe"

	"akvorado/common/helpers"
	"akvorado/common/helpers/intern"

	"github.com/gaissmai/bart"
	"github.com/osrg/gobgp/v4/pkg/packet/bgp"
)

// shardBits is the number of high bits used to encode the shard number.
const shardBits = 8

// localPrefixMask masks off the shard bits, leaving only the local prefix ID.
const localPrefixMask = (1 << (32 - shardBits)) - 1

// flushPeerLinearScanMax defines the threshold for using linear search when checking for
// routes to remove in FlushPeer(...). If more peers are passed a map is used instead.
const flushPeerLinearScanMax = 8

// prefixIndex is a typed index for prefixes in the RIB. The high shardBits
// encode the shard index, the remaining bits are the local ID.
type prefixIndex uint32

// shardIndex is a typed shard index.
type shardIndex uint8

// localPrefixIndex is a local index for prefixes in a RIB shard. It's high
// shardBits should be 0.
type localPrefixIndex uint32

// routeIndex is a typed index for routes within a prefix
type routeIndex uint32

// routeKey is a typed key for route map entries
type routeKey uint64

// generation tags a prefix index so a stale reference can be detected
type generation uint32

// makePrefixIndex creates a global prefixIndex from shard index and local ID.
func makePrefixIndex(shardIdx shardIndex, localIdx localPrefixIndex) prefixIndex {
	return prefixIndex(uint32(shardIdx)<<(32-shardBits)) | (prefixIndex(localIdx) & localPrefixMask)
}

// shardIdx extracts the shard index from a global prefix index.
func (idx prefixIndex) shardIdx() shardIndex {
	return shardIndex(idx >> (32 - shardBits))
}

// localIdx extracts the local prefix index from a global prefix index.
func (idx prefixIndex) localIdx() localPrefixIndex {
	return localPrefixIndex(idx & localPrefixMask)
}

// prefixRef combines a prefix index and a generation. This is useful to check
// if the prefix index was not recycled for something else.
type prefixRef struct {
	idx prefixIndex
	gen generation
}

// ribShard holds the per-shard state for a RIB shard.
type ribShard struct {
	mu                 sync.RWMutex
	idx                shardIndex
	routes             map[routeKey]route
	nlris              *intern.Pool[nlri]
	nextHops           *intern.Pool[nextHop]
	rtas               *intern.Pool[routeAttributes]
	nextLocalPrefixID  localPrefixIndex   // counter for next local prefix index
	freeLocalPrefixIDs []localPrefixIndex // free list for reused prefix indices
	generations        []generation       // generation per local prefix index, bumped on free
}

// rib represents the RIB. The prefix tree uses an atomic pointer for lock-free
// read. Writers should take take the mutex.
type rib struct {
	treeMu sync.Mutex                            // serializes tree writers
	tree   atomic.Pointer[bart.Table[prefixRef]] // global prefix indices, RCU-published
	shards []*ribShard
}

// route contains the peer (external opaque value), the NLRI, the next
// hop and route attributes. The primary key is prefix (implied), peer
// and nlri. References are interned within a shard.
type route struct {
	peer       uint32
	nlri       intern.Reference[nlri]
	nextHop    intern.Reference[nextHop]
	attributes intern.Reference[routeAttributes]
	prefixLen  uint8
}

// rawRoute contains raw (non-interned) values for adding a route.
type rawRoute struct {
	peer       uint32
	nlri       nlri
	nextHop    nextHop
	attributes routeAttributes
	prefixLen  uint8
}

// nlri is the NLRI for the route (when combined with prefix). The
// route family is included as we may normalize NLRI accross AFI/SAFI.
type nlri struct {
	family bgp.Family
	path   uint32
	rd     RD
}

// Hash returns a hash for an NLRI
func (n nlri) Hash() uint64 {
	state := makeHash()
	state.Add((*byte)(unsafe.Pointer(&n.family)), int(unsafe.Sizeof(n.family)))
	state.Add((*byte)(unsafe.Pointer(&n.path)), int(unsafe.Sizeof(n.path)))
	state.Add((*byte)(unsafe.Pointer(&n.rd)), int(unsafe.Sizeof(n.rd)))
	return state.Sum()
}

// Equal tells if two NLRI are equal.
func (n nlri) Equal(n2 nlri) bool {
	return n == n2
}

// nextHop is just an IP address.
type nextHop netip.Addr

// Hash returns a hash for the next hop.
func (nh nextHop) Hash() uint64 {
	ip := netip.Addr(nh).As16()
	state := makeHash()
	state.Add((*byte)(unsafe.Pointer(&ip[0])), 16)
	return state.Sum()
}

// Equal tells if two next hops are equal.
func (nh nextHop) Equal(nh2 nextHop) bool {
	return nh == nh2
}

// routeAttributes is a set of route attributes.
type routeAttributes struct {
	asn         uint32
	asPath      []uint32
	communities []uint32
	// extendedCommunities []uint64
	largeCommunities []bgp.LargeCommunity
}

// Hash returns a hash for route attributes. This may seem like black
// magic, but this is important for performance.
func (rta routeAttributes) Hash() uint64 {
	state := makeHash()
	state.Add((*byte)(unsafe.Pointer(&rta.asn)), int(unsafe.Sizeof(rta.asn)))
	if len(rta.asPath) > 0 {
		state.Add((*byte)(unsafe.Pointer(&rta.asPath[0])), len(rta.asPath)*int(unsafe.Sizeof(rta.asPath[0])))
	}
	if len(rta.communities) > 0 {
		state.Add((*byte)(unsafe.Pointer(&rta.communities[0])), len(rta.communities)*int(unsafe.Sizeof(rta.communities[0])))
	}
	if len(rta.largeCommunities) > 0 {
		// There is a test to check that this computation is
		// correct (the struct is 12-byte aligned, not
		// 16-byte).
		state.Add((*byte)(unsafe.Pointer(&rta.largeCommunities[0])), len(rta.largeCommunities)*int(unsafe.Sizeof(rta.largeCommunities[0])))
	}
	return state.Sum()
}

// Equal tells if two route attributes are equal.
func (rta routeAttributes) Equal(orta routeAttributes) bool {
	if rta.asn != orta.asn {
		return false
	}
	if len(rta.asPath) != len(orta.asPath) {
		return false
	}
	if len(rta.communities) != len(orta.communities) {
		return false
	}
	if len(rta.largeCommunities) != len(orta.largeCommunities) {
		return false
	}
	for idx := range rta.asPath {
		if rta.asPath[idx] != orta.asPath[idx] {
			return false
		}
	}
	for idx := range rta.communities {
		if rta.communities[idx] != orta.communities[idx] {
			return false
		}
	}
	for idx := range rta.largeCommunities {
		if rta.largeCommunities[idx] != orta.largeCommunities[idx] {
			return false
		}
	}
	return true
}

// shardForPrefix determines which shard a prefix belongs to using FNV-1a hash.
func (r *rib) shardForPrefix(prefix netip.Prefix) int {
	a := prefix.Addr().As16()
	h := uint32(2166136261)
	for _, b := range a {
		h ^= uint32(b)
		h *= 16777619
	}
	return int(h % uint32(len(r.shards)))
}

// newPrefixIndex allocates a prefix index for this shard, paired with its
// current generation.
func (rs *ribShard) newPrefixIndex() prefixRef {
	var localID localPrefixIndex
	if n := len(rs.freeLocalPrefixIDs); n > 0 {
		localID = rs.freeLocalPrefixIDs[n-1]
		rs.freeLocalPrefixIDs = rs.freeLocalPrefixIDs[:n-1]
	} else {
		localID = rs.nextLocalPrefixID
		rs.nextLocalPrefixID++
		rs.generations = append(rs.generations, 0)
	}
	return prefixRef{
		idx: makePrefixIndex(rs.idx, localID),
		gen: rs.generations[localID],
	}
}

// freePrefixIndex returns a prefix ID to the shard's free list and bumps its
// generation.
func (rs *ribShard) freePrefixIndex(idx prefixIndex) {
	localIdx := idx.localIdx()
	if helpers.Testing() {
		if localIdx == 0 {
			panic("cannot free index 0")
		}
	}
	rs.generations[localIdx]++
	rs.freeLocalPrefixIDs = append(rs.freeLocalPrefixIDs, localIdx)
}

// makeRouteKey creates a route key from prefix and route indices
func makeRouteKey(prefixIdx prefixIndex, routeIdx routeIndex) routeKey {
	return routeKey((uint64(prefixIdx) << 32) | uint64(routeIdx))
}

// iterateRoutesForPrefixIndex returns an iterator over all routes for a given prefix index
func (rs *ribShard) iterateRoutesForPrefixIndex(prefixIdx prefixIndex) iter.Seq[route] {
	return func(yield func(route) bool) {
		key := makeRouteKey(prefixIdx, 0)
		for {
			route, exists := rs.routes[key]
			if !exists {
				break
			}
			if !yield(route) {
				break
			}
			key++
		}
	}
}

// removeRoutes removes routes matching the predicate and compacts remaining
// routes. If once is true, stops after removing the first matching route. If
// prefix becomes empty, removes it from the tree and frees the prefix ID. It
// returns the number of routes removed and a boolean to say if the prefix
// should be removed from the tree.
func (rs *ribShard) removeRoutes(prefixIdx prefixIndex, shouldRemove func(route) bool, once bool) (int, bool) {
	removed := 0
	checkKey := makeRouteKey(prefixIdx, 0)
	nextKey := checkKey
	skip := false // skip remaining routes if once is true

	for {
		existingRoute, exists := rs.routes[checkKey]
		if !exists {
			break
		}

		if !skip && shouldRemove(existingRoute) {
			// Remove this route
			rs.nlris.Take(existingRoute.nlri)
			rs.nextHops.Take(existingRoute.nextHop)
			rs.rtas.Take(existingRoute.attributes)
			delete(rs.routes, checkKey)
			removed++
			if once {
				skip = true
			}
		} else {
			// Keep this route, move it to nextKey if needed
			if checkKey != nextKey {
				rs.routes[nextKey] = existingRoute
				delete(rs.routes, checkKey)
			}
			nextKey++ // advance to next position for kept routes
		}
		checkKey++ // always advance check position
	}

	return removed, nextKey == makeRouteKey(prefixIdx, 0)
}

// AddRoute adds a new route to the RIB. It returns the number of routes
// really added and whether the prefix is new in the tree.
func (r *rib) AddRoute(prefix netip.Prefix, rr rawRoute) (int, bool) {
	prefix = helpers.UnmapPrefix(prefix)
	shardIdx := r.shardForPrefix(prefix)
	rs := r.shards[shardIdx]

	rs.mu.Lock()
	defer rs.mu.Unlock()

	nlriRef := rs.nlris.Put(rr.nlri)
	nhRef := rs.nextHops.Put(rr.nextHop)
	rtaRef := rs.rtas.Put(rr.attributes)
	newRoute := route{
		peer:       rr.peer,
		nlri:       nlriRef,
		nextHop:    nhRef,
		attributes: rtaRef,
		prefixLen:  rr.prefixLen,
	}

	// Resolve the prefix to its reference, creating it in the tree if needed.
	// Only a brand-new prefix mutates the tree; updating a route on an
	// existing prefix leaves the tree untouched.
	r.treeMu.Lock()
	tree := r.tree.Load()
	ref, exists := tree.Get(prefix)
	isNew := !exists
	if isNew {
		ref = rs.newPrefixIndex()
		r.tree.Store(tree.InsertPersist(prefix, ref))
	}
	r.treeMu.Unlock()

	// Check if route already exists (same peer and nlri)
	key := makeRouteKey(ref.idx, 0)
	for {
		existingRoute, exists := rs.routes[key]
		if !exists {
			// Found empty slot, add new route
			rs.routes[key] = newRoute
			return 1, isNew
		}
		if existingRoute.peer == newRoute.peer && existingRoute.nlri == newRoute.nlri {
			// Found existing route, update it
			rs.nlris.Take(existingRoute.nlri)
			rs.nextHops.Take(existingRoute.nextHop)
			rs.rtas.Take(existingRoute.attributes)
			rs.routes[key] = newRoute
			return 0, false // Not really added, just updated
		}
		key++
	}
}

// RemoveRoute removes a route from the RIB. It returns the number of routes
// really removed and whether the prefix was removed from the tree.
func (r *rib) RemoveRoute(prefix netip.Prefix, rr rawRoute) (int, bool) {
	prefix = helpers.UnmapPrefix(prefix)
	shardIdx := r.shardForPrefix(prefix)
	rs := r.shards[shardIdx]

	rs.mu.Lock()
	defer rs.mu.Unlock()

	nlriRef, ok := rs.nlris.Ref(rr.nlri)
	if !ok {
		return 0, false
	}

	removedCount := 0
	prefixRemoved := false

	r.treeMu.Lock()
	tree := r.tree.Load()
	if ref, exists := tree.Get(prefix); exists {
		var empty bool
		removedCount, empty = rs.removeRoutes(ref.idx, func(route route) bool {
			return route.peer == rr.peer && route.nlri == nlriRef
		}, true)
		if empty {
			rs.freePrefixIndex(ref.idx)
			r.tree.Store(tree.DeletePersist(prefix))
			prefixRemoved = true
		}
	}
	r.treeMu.Unlock()

	return removedCount, prefixRemoved
}

// FlushPeer removes one or more peers from the RIB, returning the number
// of removed routes and the number of removed prefixes.
func (r *rib) FlushPeer(peers []uint32) (int, int) {
	type prefixEntry struct {
		prefix netip.Prefix
		ref    prefixRef
	}

	type workerState struct {
		prefixes        []prefixEntry
		prefixesRemoved int
		routesRemoved   int
	}

	// Check if route belongs to peer to remove: directly from the array for few peers and using a map for many.
	var shouldRemove func(route route) bool
	if len(peers) <= flushPeerLinearScanMax {
		shouldRemove = func(route route) bool {
			for _, p := range peers {
				if p == route.peer {
					return true
				}
			}
			return false
		}
	} else {
		peerSet := make(map[uint32]struct{}, len(peers))
		for _, p := range peers {
			peerSet[p] = struct{}{}
		}
		shouldRemove = func(route route) bool {
			_, found := peerSet[route.peer]
			return found
		}
	}

	// Lock all shards in order, then the tree writer lock.
	for _, rs := range r.shards {
		rs.mu.Lock()
	}
	r.treeMu.Lock()
	tree := r.tree.Load()

	// Group prefixes by shard to avoid traversing the full tree in each goroutine.
	states := make([]workerState, len(r.shards))
	for i := range states {
		states[i].prefixes = make([]prefixEntry, 0, tree.Size()/len(r.shards))
	}
	for prefix, ref := range tree.All() {
		state := &states[ref.idx.shardIdx()]
		state.prefixes = append(state.prefixes, prefixEntry{prefix: prefix, ref: ref})
	}

	// Iterate through all prefixes and remove peer routes.
	// Move removed prefixes to the beginning of each shard's list.
	var wg sync.WaitGroup
	for _, rs := range r.shards {
		wg.Go(func() {
			state := &states[rs.idx]
			for i, entry := range state.prefixes {
				removed, empty := rs.removeRoutes(entry.ref.idx, shouldRemove, false)
				state.routesRemoved += removed
				if empty {
					rs.freePrefixIndex(entry.ref.idx)
					if i != state.prefixesRemoved {
						state.prefixes[i], state.prefixes[state.prefixesRemoved] = state.prefixes[state.prefixesRemoved], state.prefixes[i]
					}
					state.prefixesRemoved++
				}
			}
		})
	}
	wg.Wait()

	prefixesRemoved := 0
	routesRemoved := 0
	for _, state := range states {
		prefixesRemoved += state.prefixesRemoved
		routesRemoved += state.routesRemoved
	}

	if prefixesRemoved > 0 && prefixesRemoved >= tree.Size()>>2 {
		// Rebuild the tree from remaining prefixes and publish it.
		newTree := &bart.Table[prefixRef]{}
		for _, state := range states {
			for _, entry := range state.prefixes[state.prefixesRemoved:] {
				newTree.Insert(entry.prefix, entry.ref)
			}
		}
		r.tree.Store(newTree)
	} else if prefixesRemoved > 0 {
		// Remove empty prefixes from the tree and publish it.
		tx := tree.Txn()
		for _, state := range states {
			for _, entry := range state.prefixes[:state.prefixesRemoved] {
				tx.Delete(entry.prefix)
			}
		}
		r.tree.Store(tx.Commit())
	}

	r.treeMu.Unlock()
	for _, v := range slices.Backward(r.shards) {
		v.mu.Unlock()
	}

	return routesRemoved, prefixesRemoved
}

// LookupRoute looks up the best matching route for an IP address,
// preferring routes with the given next hop. It returns route attributes,
// next hop, prefix length, and whether a route was found.
func (r *rib) LookupRoute(ip, preferredNH netip.Addr) (routeAttributes, nextHop, uint8, bool) {
	ref, found := r.tree.Load().Lookup(ip.Unmap())

	if !found {
		return routeAttributes{}, nextHop{}, 0, false
	}

	rs := r.shards[ref.idx.shardIdx()]

	rs.mu.RLock()
	defer rs.mu.RUnlock()

	// The tree snapshot may predate this index being freed and recycled for a
	// different prefix; a generation mismatch means exactly that.
	if rs.generations[ref.idx.localIdx()] != ref.gen {
		return routeAttributes{}, nextHop{}, 0, false
	}

	var preferredRef intern.Reference[nextHop]
	hasPreferred := false
	if preferredNH.IsValid() {
		preferredRef, hasPreferred = rs.nextHops.Ref(nextHop(preferredNH))
	}

	var selectedRoute route
	routeFound := false
	for route := range rs.iterateRoutesForPrefixIndex(ref.idx) {
		if !routeFound {
			selectedRoute = route
			routeFound = true
		}
		if !hasPreferred {
			break
		}
		if route.nextHop == preferredRef {
			selectedRoute = route
			break
		}
	}

	if !routeFound {
		return routeAttributes{}, nextHop{}, 0, false
	}

	return rs.rtas.Get(selectedRoute.attributes),
		rs.nextHops.Get(selectedRoute.nextHop),
		selectedRoute.prefixLen, true
}

// newRIB initializes a new RIB with the specified number of shards.
func newRIB(nShards int) *rib {
	shards := make([]*ribShard, nShards)
	for i := range nShards {
		shards[i] = &ribShard{
			idx:                shardIndex(i),
			routes:             make(map[routeKey]route),
			nlris:              intern.NewPool[nlri](),
			nextHops:           intern.NewPool[nextHop](),
			rtas:               intern.NewPool[routeAttributes](),
			nextLocalPrefixID:  1, // Start from 1, 0 means to be removed
			freeLocalPrefixIDs: make([]localPrefixIndex, 0),
			generations:        make([]generation, 1), // index 0 unused, kept in step with nextLocalPrefixID
		}
	}
	r := &rib{shards: shards}
	r.tree.Store(&bart.Table[prefixRef]{})
	return r
}

// SPDX-FileCopyrightText: 2022 Free Mobile
// SPDX-License-Identifier: AGPL-3.0-only

package bmp

import (
	"context"
	"errors"
	"net/netip"

	"akvorado/outlet/routing/provider"
)

// LookupResult is the result of the Lookup() function.
type LookupResult = provider.LookupResult

var errNoRouteFound = errors.New("no route found")

// Lookup lookups a route for the provided IP address in the RIB of the provided
// agent. It favors the provided next hop if provided. The result is approximate
// when the agent has no RIB, as we use the one from another exporter. It may block
// until the routes are complete. The returned result should not be modified!
func (p *Provider) Lookup(ctx context.Context, ip, nh, agent netip.Addr) (LookupResult, error) {
	if !p.config.CollectASNs && !p.config.CollectASPaths && !p.config.CollectCommunities {
		return LookupResult{}, nil
	}
	if !p.active.Load() {
		return LookupResult{}, nil
	}

	r := p.lookupRIB(ctx, agent)
	if r == nil {
		return LookupResult{}, errNoRouteFound
	}
	attributes, nhResult, plen, found := r.LookupRoute(ip, nh)
	if !found {
		return LookupResult{}, errNoRouteFound
	}

	nh = netip.Addr(nhResult)

	// Prefix length is for IPv4-mapped IPv6 address.
	if ip.Is4In6() {
		plen = plen - 96
	}
	return LookupResult{
		ASN:              attributes.asn,
		ASPath:           attributes.asPath,
		Communities:      attributes.communities,
		LargeCommunities: attributes.largeCommunities,
		NetMask:          plen,
		NextHop:          nh,
	}, nil
}

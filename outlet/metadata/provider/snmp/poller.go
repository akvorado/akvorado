// SPDX-FileCopyrightText: 2022 Free Mobile
// SPDX-License-Identifier: AGPL-3.0-only

package snmp

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"time"

	"github.com/gosnmp/gosnmp"

	"akvorado/outlet/metadata/provider"
)

// newSNMPSession builds a gosnmp session for the given target with the
// configured credentials applied.
func (p *Provider) newSNMPSession(ctx context.Context, exporter, agent netip.Addr, port uint16) (*gosnmp.GoSNMP, *gosnmp.UsmSecurityParameters, []string) {
	exporterStr := exporter.Unmap().String()
	g := &gosnmp.GoSNMP{
		Context:                 ctx,
		Target:                  agent.Unmap().String(),
		Port:                    port,
		Retries:                 p.config.PollerRetries,
		Timeout:                 p.config.PollerTimeout,
		UseUnconnectedUDPSocket: true,
		Logger:                  gosnmp.NewLogger(&goSNMPLogger{p.r}),
		OnRetry: func(*gosnmp.GoSNMP) {
			p.metrics.retries.WithLabelValues(exporterStr).Inc()
		},
		Version: gosnmp.Version2c,
	}
	communities := []string{"public"}
	credentials, ok := p.config.Credentials.Lookup(exporter)
	if !ok {
		// Nothing found, use the default communities.
		return g, nil, communities
	}
	if credentials.UserName == "" {
		// SNMPv2c with communities.
		g.Version = gosnmp.Version2c
		communities = credentials.Communities
		return g, nil, communities
	}
	// SNMPv3
	g.Version = gosnmp.Version3
	g.SecurityModel = gosnmp.UserSecurityModel
	usm := &gosnmp.UsmSecurityParameters{
		UserName:                 credentials.UserName,
		AuthenticationProtocol:   gosnmp.SnmpV3AuthProtocol(credentials.AuthenticationProtocol),
		AuthenticationPassphrase: credentials.AuthenticationPassphrase,
		PrivacyProtocol:          gosnmp.SnmpV3PrivProtocol(credentials.PrivacyProtocol),
		PrivacyPassphrase:        credentials.PrivacyPassphrase,
	}
	if p.applyV3Cache(usm, exporter) {
		p.metrics.v3CacheHits.WithLabelValues(exporterStr).Inc()
		g.ContextEngineID = usm.AuthoritativeEngineID
	} else {
		p.metrics.v3CacheMisses.WithLabelValues(exporterStr).Inc()
	}
	g.SecurityParameters = usm
	switch {
	case usm.AuthenticationProtocol == gosnmp.NoAuth:
		g.MsgFlags = gosnmp.NoAuthNoPriv
	case usm.PrivacyProtocol == gosnmp.NoPriv:
		g.MsgFlags = gosnmp.AuthNoPriv
	default:
		g.MsgFlags = gosnmp.AuthPriv
	}
	g.ContextName = credentials.ContextName
	return g, usm, communities
}

// applyV3Cache populates usm with cached engine state if available. It
// returns true on cache hit.
func (p *Provider) applyV3Cache(usm *gosnmp.UsmSecurityParameters, exporter netip.Addr) bool {
	p.v3CacheMu.RLock()
	state, ok := p.v3Cache[exporter]
	p.v3CacheMu.RUnlock()
	if !ok {
		return false
	}
	usm.AuthoritativeEngineID = state.AuthoritativeEngineID
	usm.AuthoritativeEngineBoots = state.AuthoritativeEngineBoots
	usm.AuthoritativeEngineTime = state.AuthoritativeEngineTime
	usm.SecretKey = state.SecretKey
	usm.PrivacyKey = state.PrivacyKey
	return true
}

// storeV3Cache snapshots the current engine state from usm into the
// cache for the given exporter.
func (p *Provider) storeV3Cache(usm *gosnmp.UsmSecurityParameters, exporter netip.Addr) {
	if usm.AuthoritativeEngineID == "" {
		return
	}
	state := cachedV3State{
		AuthoritativeEngineID:    usm.AuthoritativeEngineID,
		AuthoritativeEngineBoots: usm.AuthoritativeEngineBoots,
		AuthoritativeEngineTime:  usm.AuthoritativeEngineTime,
		SecretKey:                usm.SecretKey,
		PrivacyKey:               usm.PrivacyKey,
	}
	p.v3CacheMu.Lock()
	p.v3Cache[exporter] = state
	p.v3CacheMu.Unlock()
}

// Poll polls the SNMP provider for the requested interface index.
func (p *Provider) Poll(ctx context.Context, exporter, agent netip.Addr, port uint16, ifIndex uint) (provider.Answer, error) {
	exporterStr := exporter.Unmap().String()
	g, usm, communities := p.newSNMPSession(ctx, exporter, agent, port)
	start := time.Now()
	if err := g.Connect(); err != nil {
		p.metrics.errors.WithLabelValues(exporterStr, "connect").Inc()
		p.errLogger.Err(err).Str("exporter", exporterStr).Msg("unable to connect")
		return provider.Answer{}, err
	}
	defer g.Conn.Close()

	logError := func(err error) error {
		p.metrics.errors.WithLabelValues(exporterStr, "get").Inc()
		p.errLogger.Err(err).
			Str("exporter", exporterStr).
			Msgf("unable to GET OIDs for index %d", ifIndex)
		return err
	}

	// get sends a GET request for the provided OIDs and returns their values.
	get := func(requests []string) ([]gosnmp.SnmpPDU, error) {
		var results []gosnmp.SnmpPDU

		// performGET sends a single GET request and merges its result into
		// results on success. When canError is true, a non-fatal failure is
		// reported as a hard error (use it on the last attempt when no prior
		// attempt has succeeded).
		//
		//   ok    err     meaning
		//   ----  ------  -------------------------------------------------
		//   true  nil     GET succeeded, results updated
		//   false nil     attempt failed but canError is unset
		//   false non-nil fatal error
		performGET := func(canError bool) (bool, error) {
			currentResult, err := g.Get(requests)
			if errors.Is(err, context.Canceled) {
				return false, err
			}
			if err != nil {
				if canError {
					return false, logError(err)
				}
				return false, nil
			}
			if currentResult.Error != gosnmp.NoError && currentResult.ErrorIndex == 0 {
				// There is some error affecting the whole request
				if canError {
					return false, logError(fmt.Errorf("SNMP error %s(%d)", currentResult.Error, currentResult.Error))
				}
				return false, nil
			}
			if len(currentResult.Variables) != len(requests) {
				if canError {
					return false, logError(errors.New("SNMP mismatch on variable lengths"))
				}
				return false, nil
			}
			if results == nil {
				results = slices.Clone(currentResult.Variables)
			} else {
				for idx := range results {
					switch results[idx].Type {
					case gosnmp.NoSuchInstance, gosnmp.NoSuchObject, gosnmp.Null:
						// Current result is incomplete, use this value
						results[idx] = currentResult.Variables[idx]
					}
				}
			}
			return true, nil
		}

		if g.Version == gosnmp.Version3 {
			// For SNMPv3, performs a single attempt.
			ok, err := performGET(true)
			if err != nil {
				return nil, err
			}
			if ok {
				p.storeV3Cache(usm, exporter)
			}
		} else {
			// For SNMPv2, try each community and merge their results: a
			// community with partial access can be filled in by another
			// one.
			success := false
			for idx, community := range communities {
				g.Community = community
				// Fatal error if last community and no success.
				canError := idx == len(communities)-1 && !success
				ok, err := performGET(canError)
				if err != nil {
					return nil, err
				}
				if ok {
					success = true
				}
			}
		}
		return results, nil
	}

	processStr := func(pdu gosnmp.SnmpPDU, what string) (string, bool) {
		switch pdu.Type {
		case gosnmp.OctetString:
			return string(pdu.Value.([]byte)), true
		case gosnmp.NoSuchInstance, gosnmp.NoSuchObject, gosnmp.Null:
			p.metrics.errors.WithLabelValues(exporterStr, fmt.Sprintf("%s missing", what)).Inc()
			return "", false
		default:
			p.metrics.errors.WithLabelValues(exporterStr, fmt.Sprintf("%s unknown type", what)).Inc()
			return "", false
		}
	}
	toUint := func(pdu gosnmp.SnmpPDU) (uint, bool) {
		switch pdu.Type {
		case gosnmp.Integer, gosnmp.Gauge32, gosnmp.Counter64:
			return uint(gosnmp.ToBigInt(pdu.Value).Uint64()), true
		}
		return 0, false
	}
	processUint := func(pdu gosnmp.SnmpPDU, what string) (uint, bool) {
		if value, ok := toUint(pdu); ok {
			return value, true
		}
		switch pdu.Type {
		case gosnmp.NoSuchInstance, gosnmp.NoSuchObject, gosnmp.Null:
			p.metrics.errors.WithLabelValues(exporterStr, fmt.Sprintf("%s missing", what)).Inc()
			return 0, false
		default:
			p.metrics.errors.WithLabelValues(exporterStr, fmt.Sprintf("%s unknown type", what)).Inc()
			return 0, false
		}
	}

	results, err := get([]string{
		"1.3.6.1.2.1.1.5.0",                                        // sysName
		fmt.Sprintf("1.3.6.1.2.1.2.2.1.2.%d", ifIndex),             // ifDescr
		fmt.Sprintf("1.3.6.1.2.1.31.1.1.1.1.%d", ifIndex),          // ifName
		fmt.Sprintf("1.3.6.1.2.1.31.1.1.1.18.%d", ifIndex),         // ifAlias
		fmt.Sprintf("1.3.6.1.2.1.31.1.1.1.15.%d", ifIndex),         // ifSpeed
		fmt.Sprintf("1.3.6.1.4.1.6527.3.1.2.3.37.1.1.%d", ifIndex), // vRtrIfGlobalIndexvRtrID (Nokia SR OS)
		fmt.Sprintf("1.3.6.1.4.1.6527.3.1.2.3.37.1.2.%d", ifIndex), // vRtrIfGlobalIndexvRtrIfIndex (Nokia SR OS)
	})
	if err != nil {
		return provider.Answer{}, err
	}
	sysNameVal, ok := processStr(results[0], "sysname")
	if !ok {
		return provider.Answer{}, errors.New("unable to get sysName")
	}
	if sysNameVal == "" {
		p.metrics.errors.WithLabelValues(exporterStr, "system name empty").Inc()
		return provider.Answer{}, errors.New("sysName empty")
	}

	// Nokia SR OS exports the system-wide index of router interfaces
	// (vRtrIfGlobalIndex), not an IF-MIB index. When the index maps to a
	// virtual router (Base or VPRN) and an interface inside it, get the name,
	// the description, and the speed from TIMETRA-VRTR-MIB.
	vRtrID, okID := toUint(results[5])
	vRtrIfIndex, okIfIndex := toUint(results[6])
	if okID && okIfIndex {
		values, err := get([]string{
			fmt.Sprintf("1.3.6.1.4.1.6527.3.1.2.3.4.1.4.%d.%d", vRtrID, vRtrIfIndex),    // vRtrIfName
			fmt.Sprintf("1.3.6.1.4.1.6527.3.1.2.3.4.1.34.%d.%d", vRtrID, vRtrIfIndex),   // vRtrIfDescription
			fmt.Sprintf("1.3.6.1.4.1.6527.3.1.2.3.54.1.103.%d.%d", vRtrID, vRtrIfIndex), // vRtrIfSpeed
		})
		if err != nil {
			return provider.Answer{}, err
		}
		p.metrics.times.WithLabelValues(exporterStr).Observe(time.Since(start).Seconds())
		name, okName := processStr(values[0], "vrtrifname")
		description, _ := processStr(values[1], "vrtrifdescription")
		speed, okSpeed := processUint(values[2], "vrtrifspeed")
		if okName && okSpeed {
			p.metrics.successes.WithLabelValues(exporterStr).Inc()
			return provider.Answer{
				Found: true,
				Exporter: provider.Exporter{
					Name: sysNameVal,
				},
				Interface: provider.Interface{
					Name:        name,
					Description: description,
					Speed:       speed / 1_000_000, // bps to Mbps
				},
			}, nil
		}
		return provider.Answer{}, nil
	}
	p.metrics.times.WithLabelValues(exporterStr).Observe(time.Since(start).Seconds())

	var (
		name, description string
		speed             uint
	)
	ok = true
	ifDescrVal, okDescr := processStr(results[1], "ifdescr")
	ifNameVal, okName := processStr(results[2], "ifname")
	ifAliasVal, okAlias := processStr(results[3], "ifalias")
	ifSpeedVal, okSpeed := processUint(results[4], "ifspeed")

	// Many equipments are using ifDescr for the interface name and
	// ifAlias for the description, which is counter-intuitive. We want
	// both the name and the description.

	if okName {
		// If we have ifName, use ifDescr if it is different and ifAlias
		// is not. Otherwise, keep description empty.
		name = ifNameVal
		if okAlias && ifAliasVal != ifNameVal {
			description = ifAliasVal
		} else if okDescr && ifDescrVal != ifNameVal {
			description = ifDescrVal
		}
	} else {
		// Don't handle the other case yet. It would be unexpected to
		// have ifAlias and not ifName. And if we have only ifDescr, we
		// can't really know what this is.
		ok = false
	}

	// Speed is mandatory
	ok = ok && okSpeed
	speed = ifSpeedVal
	if ok {
		p.metrics.successes.WithLabelValues(exporterStr).Inc()
		return provider.Answer{
			Found: true,
			Exporter: provider.Exporter{
				Name: sysNameVal,
			},
			Interface: provider.Interface{
				Name:        name,
				Description: description,
				Speed:       speed,
			},
		}, nil
	}
	return provider.Answer{}, nil
}

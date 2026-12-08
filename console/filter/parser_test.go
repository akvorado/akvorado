// SPDX-FileCopyrightText: 2022 Free Mobile
// SPDX-License-Identifier: AGPL-3.0-only

package filter

import (
	"testing"

	"akvorado/common/helpers"
	"akvorado/common/schema"
	sb "akvorado/common/sqlbuilder"
)

func TestValidFilter(t *testing.T) {
	cases := []struct {
		Input   string
		Output  string
		MetaIn  Meta
		MetaOut Meta
	}{
		{Input: `ExporterName = 'something'`, Output: `ExporterName = 'something'`},
		{
			Input: `ExporterName = 'something'`, Output: `ExporterName = 'something'`,
			MetaIn: Meta{ReverseDirection: true}, MetaOut: Meta{ReverseDirection: true},
		},
		{Input: `exportername = 'something'`, Output: `ExporterName = 'something'`},
		{Input: `ExporterName='something'`, Output: `ExporterName = 'something'`},
		{Input: `ExporterName="something"`, Output: `ExporterName = 'something'`},
		{Input: `ExporterName="something'"`, Output: `ExporterName = 'something\''`},
		{Input: `ExporterName="something\\"`, Output: `ExporterName = 'something\\'`},
		{Input: `ExporterName="something with \"escaped quotes\""`, Output: `ExporterName = 'something with "escaped quotes"'`},
		{Input: `ExporterName='something with \'escaped quotes\''`, Output: `ExporterName = 'something with \'escaped quotes\''`},
		{Input: `ExporterName="backslash \\ test"`, Output: `ExporterName = 'backslash \\ test'`},
		{Input: `ExporterName='backslash \\ test'`, Output: `ExporterName = 'backslash \\ test'`},
		{Input: `ExporterName="mixed \\ and \" escapes"`, Output: `ExporterName = 'mixed \\ and " escapes'`},
		{Input: `ExporterName='mixed \\ and \' escapes'`, Output: `ExporterName = 'mixed \\ and \' escapes'`},
		{Input: `ExporterName!="something"`, Output: `ExporterName != 'something'`},
		{Input: `ExporterName IN ("something")`, Output: `ExporterName IN ('something')`},
		{Input: `ExporterName IN ("something","something else")`, Output: `ExporterName IN ('something', 'something else')`},
		{Input: `ExporterName LIKE "something%"`, Output: `ExporterName LIKE 'something%'`},
		{Input: `ExporterName UNLIKE "something%"`, Output: `ExporterName NOT LIKE 'something%'`},
		{Input: `ExporterName IUNLIKE "something%"`, Output: `ExporterName NOT ILIKE 'something%'`},
		{Input: `ExporterName="something with spaces"`, Output: `ExporterName = 'something with spaces'`},
		{Input: `ExporterName="something with 'quotes'"`, Output: `ExporterName = 'something with \'quotes\''`},
		{Input: `ExporterAddress=203.0.113.1`, Output: `ExporterAddress = toIPv6('203.0.113.1')`},
		{Input: `ExporterAddress=2001:db8::1`, Output: `ExporterAddress = toIPv6('2001:db8::1')`},
		{Input: `ExporterAddress=2001:db8:0::1`, Output: `ExporterAddress = toIPv6('2001:db8::1')`},
		{
			Input:  `ExporterAddress << 2001:db8:0::/64`,
			Output: `ExporterAddress BETWEEN toIPv6('2001:db8::') AND toIPv6('2001:db8::ffff:ffff:ffff:ffff')`,
		},
		{
			Input:  `ExporterAddress = 2001:db8:0::/64`,
			Output: `ExporterAddress BETWEEN toIPv6('2001:db8::') AND toIPv6('2001:db8::ffff:ffff:ffff:ffff')`,
		},
		{
			Input:  `ExporterAddress << 2001:db8::c000/115`,
			Output: `ExporterAddress BETWEEN toIPv6('2001:db8::c000') AND toIPv6('2001:db8::dfff')`,
		},
		{
			Input:  `ExporterAddress << 192.168.0.0/24`,
			Output: `ExporterAddress BETWEEN toIPv6('192.168.0.0') AND toIPv6('192.168.0.255')`,
		},
		{
			Input:   `DstAddr << 192.168.0.0/24`,
			Output:  `DstAddr BETWEEN toIPv6('192.168.0.0') AND toIPv6('192.168.0.255')`,
			MetaOut: Meta{MainTableRequired: true},
		},
		{
			Input:   `DstAddr = 192.168.0.0/24`,
			Output:  `DstAddr BETWEEN toIPv6('192.168.0.0') AND toIPv6('192.168.0.255')`,
			MetaOut: Meta{MainTableRequired: true},
		},
		{
			Input:   `DstAddr << 192.168.0.0/24`,
			Output:  `SrcAddr BETWEEN toIPv6('192.168.0.0') AND toIPv6('192.168.0.255')`,
			MetaIn:  Meta{ReverseDirection: true},
			MetaOut: Meta{ReverseDirection: true, MainTableRequired: true},
		},
		{
			Input:   `SrcAddr << 192.168.0.1/24`,
			Output:  `SrcAddr BETWEEN toIPv6('192.168.0.0') AND toIPv6('192.168.0.255')`,
			MetaOut: Meta{MainTableRequired: true},
		},
		{
			Input:   `DstAddr !<< 192.168.0.0/24`,
			Output:  `DstAddr NOT BETWEEN toIPv6('192.168.0.0') AND toIPv6('192.168.0.255')`,
			MetaOut: Meta{MainTableRequired: true},
		},
		{
			Input:   `DstAddr != 192.168.0.0/24`,
			Output:  `DstAddr NOT BETWEEN toIPv6('192.168.0.0') AND toIPv6('192.168.0.255')`,
			MetaOut: Meta{MainTableRequired: true},
		},
		{
			Input:   `DstAddr !<< 192.168.0.128/27`,
			Output:  `DstAddr NOT BETWEEN toIPv6('192.168.0.128') AND toIPv6('192.168.0.159')`,
			MetaOut: Meta{MainTableRequired: true},
		},
		{
			Input:   `DstNetPrefix = 192.168.0.128/27`,
			Output:  `DstAddr BETWEEN toIPv6('192.168.0.128') AND toIPv6('192.168.0.159') AND DstNetMask = 27`,
			MetaOut: Meta{MainTableRequired: true},
		},
		{
			Input:   `SrcNetPrefix = 192.168.0.128/27`,
			Output:  `SrcAddr BETWEEN toIPv6('192.168.0.128') AND toIPv6('192.168.0.159') AND SrcNetMask = 27`,
			MetaOut: Meta{MainTableRequired: true},
		},
		{
			Input:   `SrcNetPrefix = 2001:db8::/48`,
			Output:  `SrcAddr BETWEEN toIPv6('2001:db8::') AND toIPv6('2001:db8:0:ffff:ffff:ffff:ffff:ffff') AND SrcNetMask = 48`,
			MetaOut: Meta{MainTableRequired: true},
		},
		{
			// The address and the mask must both follow the reversed column.
			Input:   `SrcNetPrefix = 192.168.0.128/27`,
			Output:  `DstAddr BETWEEN toIPv6('192.168.0.128') AND toIPv6('192.168.0.159') AND DstNetMask = 27`,
			MetaIn:  Meta{ReverseDirection: true},
			MetaOut: Meta{ReverseDirection: true, MainTableRequired: true},
		},
		{
			Input:   `SrcNetPrefix != 192.168.0.128/27`,
			Output:  `NOT (DstAddr BETWEEN toIPv6('192.168.0.128') AND toIPv6('192.168.0.159') AND DstNetMask = 27)`,
			MetaIn:  Meta{ReverseDirection: true},
			MetaOut: Meta{ReverseDirection: true, MainTableRequired: true},
		},
		{
			// The address and the mask must both follow the reverted column.
			Input:   `SrcNetPrefix = 192.168.0.128/27`,
			Output:  `DstAddr BETWEEN toIPv6('192.168.0.128') AND toIPv6('192.168.0.159') AND DstNetMask = 27`,
			MetaIn:  Meta{ReverseDirection: true},
			MetaOut: Meta{ReverseDirection: true, MainTableRequired: true},
		},
		{
			Input:   `NOT SrcNetPrefix = 192.168.0.128/27`,
			Output:  `NOT (SrcAddr BETWEEN toIPv6('192.168.0.128') AND toIPv6('192.168.0.159') AND SrcNetMask = 27)`,
			MetaOut: Meta{MainTableRequired: true},
		},
		{
			Input:   `NOT SrcNetPrefix = 192.168.0.128/27 AND SrcAS = 12322`,
			Output:  `NOT (SrcAddr BETWEEN toIPv6('192.168.0.128') AND toIPv6('192.168.0.159') AND SrcNetMask = 27) AND SrcAS = 12322`,
			MetaOut: Meta{MainTableRequired: true},
		},
		{
			Input:   `DstNetPrefix != 192.168.0.128/27`,
			Output:  `NOT (SrcAddr BETWEEN toIPv6('192.168.0.128') AND toIPv6('192.168.0.159') AND SrcNetMask = 27)`,
			MetaIn:  Meta{ReverseDirection: true},
			MetaOut: Meta{ReverseDirection: true, MainTableRequired: true},
		},
		{Input: `ExporterGroup= "group"`, Output: `ExporterGroup = 'group'`},
		{
			Input: `SrcAddr=203.0.113.1`, Output: `SrcAddr = toIPv6('203.0.113.1')`,
			MetaOut: Meta{MainTableRequired: true},
		},
		{
			Input: `DstAddr=203.0.113.2`, Output: `DstAddr = toIPv6('203.0.113.2')`,
			MetaOut: Meta{MainTableRequired: true},
		},
		{
			Input: `SrcAddr IN (203.0.113.1)`, Output: `SrcAddr IN (toIPv6('203.0.113.1'))`,
			MetaOut: Meta{MainTableRequired: true},
		},
		{
			Input: `SrcAddr IN (203.0.113.1, 2001:db8::1)`, Output: `SrcAddr IN (toIPv6('203.0.113.1'), toIPv6('2001:db8::1'))`,
			MetaOut: Meta{MainTableRequired: true},
		},
		{
			Input:   `SrcAddr IN (192.168.0.0/24)`,
			Output:  `SrcAddr BETWEEN toIPv6('192.168.0.0') AND toIPv6('192.168.0.255')`,
			MetaOut: Meta{MainTableRequired: true},
		},
		{
			Input:   `SrcAddr IN (203.0.113.1, 192.168.0.0/24)`,
			Output:  `(SrcAddr IN (toIPv6('203.0.113.1')) OR SrcAddr BETWEEN toIPv6('192.168.0.0') AND toIPv6('192.168.0.255'))`,
			MetaOut: Meta{MainTableRequired: true},
		},
		{
			Input:   `SrcAddr IN (203.0.113.1, 192.168.0.0/24, 2001:db8::5)`,
			Output:  `(SrcAddr IN (toIPv6('203.0.113.1'), toIPv6('2001:db8::5')) OR SrcAddr BETWEEN toIPv6('192.168.0.0') AND toIPv6('192.168.0.255'))`,
			MetaOut: Meta{MainTableRequired: true},
		},
		{
			Input:   `DstAddr IN (192.168.0.0/24, 203.0.113.1, 2001:db8::/32)`,
			Output:  `(DstAddr IN (toIPv6('203.0.113.1')) OR DstAddr BETWEEN toIPv6('192.168.0.0') AND toIPv6('192.168.0.255') OR DstAddr BETWEEN toIPv6('2001:db8::') AND toIPv6('2001:db8:ffff:ffff:ffff:ffff:ffff:ffff'))`,
			MetaOut: Meta{MainTableRequired: true},
		},
		{
			Input:   `DstAddr IN (2001:db8::/48, 2001:db8:1::/48)`,
			Output:  `(DstAddr BETWEEN toIPv6('2001:db8::') AND toIPv6('2001:db8:0:ffff:ffff:ffff:ffff:ffff') OR DstAddr BETWEEN toIPv6('2001:db8:1::') AND toIPv6('2001:db8:1:ffff:ffff:ffff:ffff:ffff'))`,
			MetaOut: Meta{MainTableRequired: true},
		},
		{
			Input:   `SrcAddr NOTIN (192.168.0.0/24)`,
			Output:  `NOT (SrcAddr BETWEEN toIPv6('192.168.0.0') AND toIPv6('192.168.0.255'))`,
			MetaOut: Meta{MainTableRequired: true},
		},
		{
			Input:   `DstAddr NOTIN (203.0.113.1, 192.168.0.0/24)`,
			Output:  `NOT (DstAddr IN (toIPv6('203.0.113.1')) OR DstAddr BETWEEN toIPv6('192.168.0.0') AND toIPv6('192.168.0.255'))`,
			MetaOut: Meta{MainTableRequired: true},
		},
		{
			Input:   `SrcAddr NOTIN (192.168.0.0/24, 10.0.0.0/8, 172.16.0.0/12)`,
			Output:  `NOT (SrcAddr BETWEEN toIPv6('192.168.0.0') AND toIPv6('192.168.0.255') OR SrcAddr BETWEEN toIPv6('10.0.0.0') AND toIPv6('10.255.255.255') OR SrcAddr BETWEEN toIPv6('172.16.0.0') AND toIPv6('172.31.255.255'))`,
			MetaOut: Meta{MainTableRequired: true},
		},
		{Input: `SrcNetName="alpha"`, Output: `SrcNetName = 'alpha'`},
		{Input: `DstNetName="alpha"`, Output: `DstNetName = 'alpha'`},
		{Input: `DstNetRole="stuff"`, Output: `DstNetRole = 'stuff'`},
		{Input: `SrcNetTenant="mobile"`, Output: `SrcNetTenant = 'mobile'`},
		{Input: `SrcAS=12322`, Output: `SrcAS = 12322`},
		{Input: `SrcAS=AS12322`, Output: `SrcAS = 12322`},
		{
			Input: `SrcAS=AS12322`, Output: `DstAS = 12322`,
			MetaIn: Meta{ReverseDirection: true}, MetaOut: Meta{ReverseDirection: true},
		},
		{Input: `SrcAS=as12322`, Output: `SrcAS = 12322`},
		{Input: `SrcAS IN(12322, 29447)`, Output: `SrcAS IN (12322, 29447)`},
		{Input: `SrcAS IN( 12322  , 29447  )`, Output: `SrcAS IN (12322, 29447)`},
		{Input: `SrcAS NOTIN(12322, 29447)`, Output: `SrcAS NOT IN (12322, 29447)`},
		{Input: `SrcAS NOTIN (AS12322, 29447)`, Output: `SrcAS NOT IN (12322, 29447)`},
		{Input: `DstAS=12322`, Output: `DstAS = 12322`},
		{Input: `DstAS != SrcAS`, Output: `DstAS != SrcAS`},
		{Input: `dstas!=srcas`, Output: `DstAS != SrcAS`},
		{
			Input: `DstAS != SrcAS`, Output: `SrcAS != DstAS`,
			MetaIn: Meta{ReverseDirection: true}, MetaOut: Meta{ReverseDirection: true},
		},
		{Input: `SrcCountry='FR'`, Output: `SrcCountry = 'FR'`},
		{
			Input: `SrcCountry='FR'`, Output: `DstCountry = 'FR'`,
			MetaIn: Meta{ReverseDirection: true}, MetaOut: Meta{ReverseDirection: true},
		},
		{Input: `DstCountry='FR'`, Output: `DstCountry = 'FR'`},
		{
			Input: `DstCountry='FR'`, Output: `SrcCountry = 'FR'`,
			MetaIn: Meta{ReverseDirection: true}, MetaOut: Meta{ReverseDirection: true},
		},
		{Input: `InIfProvider != OutIfProvider`, Output: `InIfProvider != OutIfProvider`},
		{Input: `inifprovider!=outifprovider`, Output: `InIfProvider != OutIfProvider`},
		{
			Input: `InIfProvider != OutIfProvider`, Output: `OutIfProvider != InIfProvider`,
			MetaIn: Meta{ReverseDirection: true}, MetaOut: Meta{ReverseDirection: true},
		},
		{Input: `SrcCountry = DstCountry`, Output: `SrcCountry = DstCountry`},
		{Input: `InIfName='Gi0/0/0/1'`, Output: `InIfName = 'Gi0/0/0/1'`},
		{
			Input: `InIfName='Gi0/0/0/1'`, Output: `OutIfName = 'Gi0/0/0/1'`,
			MetaIn: Meta{ReverseDirection: true}, MetaOut: Meta{ReverseDirection: true},
		},
		{Input: `OutIfName = 'Gi0/0/0/1'`, Output: `OutIfName = 'Gi0/0/0/1'`},
		{
			Input: `OutIfName = 'Gi0/0/0/1'`, Output: `InIfName = 'Gi0/0/0/1'`,
			MetaIn: Meta{ReverseDirection: true}, MetaOut: Meta{ReverseDirection: true},
		},
		{Input: `InIfDescription='Some description'`, Output: `InIfDescription = 'Some description'`},
		{
			Input: `InIfDescription='Some description'`, Output: `OutIfDescription = 'Some description'`,
			MetaIn: Meta{ReverseDirection: true}, MetaOut: Meta{ReverseDirection: true},
		},
		{Input: `OutIfDescription='Some other description'`, Output: `OutIfDescription = 'Some other description'`},
		{
			Input: `OutIfDescription='Some other description'`, Output: `InIfDescription = 'Some other description'`,
			MetaIn: Meta{ReverseDirection: true}, MetaOut: Meta{ReverseDirection: true},
		},
		{Input: `InIfSpeed>=1000`, Output: `InIfSpeed >= 1000`},
		{
			Input: `InIfSpeed>=1000`, Output: `OutIfSpeed >= 1000`,
			MetaIn: Meta{ReverseDirection: true}, MetaOut: Meta{ReverseDirection: true},
		},
		{Input: `InIfSpeed!=1000`, Output: `InIfSpeed != 1000`},
		{Input: `InIfSpeed<1000`, Output: `InIfSpeed < 1000`},
		{Input: `OutIfSpeed!=1000`, Output: `OutIfSpeed != 1000`},
		{
			Input: `OutIfSpeed!=1000`, Output: `InIfSpeed != 1000`,
			MetaIn: Meta{ReverseDirection: true}, MetaOut: Meta{ReverseDirection: true},
		},
		{Input: `InIfConnectivity = 'pni'`, Output: `InIfConnectivity = 'pni'`},
		{
			Input: `InIfConnectivity = 'pni'`, Output: `OutIfConnectivity = 'pni'`,
			MetaIn: Meta{ReverseDirection: true}, MetaOut: Meta{ReverseDirection: true},
		},
		{Input: `OutIfConnectivity = 'ix'`, Output: `OutIfConnectivity = 'ix'`},
		{
			Input: `OutIfConnectivity = 'ix'`, Output: `InIfConnectivity = 'ix'`,
			MetaIn: Meta{ReverseDirection: true}, MetaOut: Meta{ReverseDirection: true},
		},
		{Input: `InIfProvider = 'cogent'`, Output: `InIfProvider = 'cogent'`},
		{
			Input: `InIfProvider = 'cogent'`, Output: `OutIfProvider = 'cogent'`,
			MetaIn: Meta{ReverseDirection: true}, MetaOut: Meta{ReverseDirection: true},
		},
		{Input: `OutIfProvider = 'telia'`, Output: `OutIfProvider = 'telia'`},
		{
			Input: `OutIfProvider = 'telia'`, Output: `InIfProvider = 'telia'`,
			MetaIn: Meta{ReverseDirection: true}, MetaOut: Meta{ReverseDirection: true},
		},
		{Input: `InIfBoundary = external`, Output: `InIfBoundary = 'external'`},
		{
			Input: `InIfBoundary = external`, Output: `OutIfBoundary = 'external'`,
			MetaIn: Meta{ReverseDirection: true}, MetaOut: Meta{ReverseDirection: true},
		},
		{Input: `InIfBoundary = EXTERNAL`, Output: `InIfBoundary = 'external'`},
		{
			Input: `InIfBoundary = EXTERNAL`, Output: `OutIfBoundary = 'external'`,
			MetaIn: Meta{ReverseDirection: true}, MetaOut: Meta{ReverseDirection: true},
		},
		{Input: `OutIfBoundary != internal`, Output: `OutIfBoundary != 'internal'`},
		{Input: `FlowDirection = ingress`, Output: `FlowDirection = 'ingress'`},
		{Input: `FlowDirection = EGRESS`, Output: `FlowDirection = 'egress'`},
		{Input: `flowdirection != undefined`, Output: `FlowDirection != 'undefined'`},
		{Input: `EType = ipv4`, Output: `EType = 2048`},
		{Input: `EType != ipv6`, Output: `EType != 34525`},
		{Input: `Proto = 1`, Output: `Proto = 1`},
		{Input: `Proto IN (1, 6, 17)`, Output: `Proto IN (1, 6, 17)`},
		{Input: `Proto NOTIN (1, 6)`, Output: `Proto NOT IN (1, 6)`},
		{Input: `Proto = 'gre'`, Output: `dictGetOrDefault('protocols', 'name', Proto, '???') = 'gre'`},
		{Input: `Proto IN ('tcp', 'udp')`, Output: `dictGetOrDefault('protocols', 'name', Proto, '???') IN ('tcp', 'udp')`},
		{Input: `Proto NOTIN ('tcp')`, Output: `dictGetOrDefault('protocols', 'name', Proto, '???') NOT IN ('tcp')`},
		{
			Input:  `Proto = 'gre'`,
			Output: `dictGetOrDefault('akvorado.protocols', 'name', Proto, '???') = 'gre'`,
			MetaIn: Meta{Database: "akvorado"}, MetaOut: Meta{Database: "akvorado"},
		},
		{
			Input: `SrcPort = 80`, Output: `SrcPort = 80`,
			MetaOut: Meta{MainTableRequired: true},
		},
		{
			Input: `SrcPort = 80`, Output: `DstPort = 80`,
			MetaIn:  Meta{ReverseDirection: true},
			MetaOut: Meta{ReverseDirection: true, MainTableRequired: true},
		},
		{
			Input: `DstPort > 1024`, Output: `DstPort > 1024`,
			MetaOut: Meta{MainTableRequired: true},
		},
		{Input: `ForwardingStatus >= 128`, Output: `ForwardingStatus >= 128`},
		{
			Input: `SrcPort IN (80, 443)`, Output: `SrcPort IN (80, 443)`,
			MetaOut: Meta{MainTableRequired: true},
		},
		{
			Input: `SrcPort NOTIN (80, 443)`, Output: `SrcPort NOT IN (80, 443)`,
			MetaOut: Meta{MainTableRequired: true},
		},
		{Input: `PacketSize > 1500`, Output: `PacketSize > 1500`},
		{Input: `PacketSize IN (64, 1500)`, Output: `PacketSize IN (64, 1500)`},
		{
			Input: `SrcPort < DstPort`, Output: `SrcPort < DstPort`,
			MetaOut: Meta{MainTableRequired: true},
		},
		{
			Input: `srcport<dstport`, Output: `SrcPort < DstPort`,
			MetaOut: Meta{MainTableRequired: true},
		},
		{
			Input: `SrcPort < DstPort`, Output: `DstPort < SrcPort`,
			MetaIn:  Meta{ReverseDirection: true},
			MetaOut: Meta{ReverseDirection: true, MainTableRequired: true},
		},
		{Input: `InIfSpeed >= OutIfSpeed`, Output: `InIfSpeed >= OutIfSpeed`},
		{
			Input: `InIfSpeed >= OutIfSpeed`, Output: `OutIfSpeed >= InIfSpeed`,
			MetaIn:  Meta{ReverseDirection: true},
			MetaOut: Meta{ReverseDirection: true},
		},
		{Input: `PacketSize != InIfSpeed`, Output: `PacketSize != InIfSpeed`},
		{
			Input: `DstPort > SrcPort AND ForwardingStatus = 0`, Output: `DstPort > SrcPort AND ForwardingStatus = 0`,
			MetaOut: Meta{MainTableRequired: true},
		},
		{
			Input: `DstPort > 1024 AND SrcPort < 1024`, Output: `DstPort > 1024 AND SrcPort < 1024`,
			MetaOut: Meta{MainTableRequired: true},
		},
		{
			Input: `DstPort > 1024 OR SrcPort < 1024`, Output: `DstPort > 1024 OR SrcPort < 1024`,
			MetaOut: Meta{MainTableRequired: true},
		},
		{
			Input: `NOT DstPort > 1024 AND SrcPort < 1024`, Output: `NOT (DstPort > 1024) AND SrcPort < 1024`,
			MetaOut: Meta{MainTableRequired: true},
		},
		{
			Input: `not DstPort > 1024 and SrcPort < 1024`, Output: `NOT (DstPort > 1024) AND SrcPort < 1024`,
			MetaOut: Meta{MainTableRequired: true},
		},
		{
			Input:   `DstPort > 1024 AND SrcPort < 1024 OR InIfSpeed >= 1000`,
			Output:  `DstPort > 1024 AND SrcPort < 1024 OR InIfSpeed >= 1000`,
			MetaOut: Meta{MainTableRequired: true},
		},
		{
			Input:   `DstPort > 1024 AND (SrcPort < 1024 OR InIfSpeed >= 1000)`,
			Output:  `DstPort > 1024 AND (SrcPort < 1024 OR InIfSpeed >= 1000)`,
			MetaOut: Meta{MainTableRequired: true},
		},
		{
			Input:   `  DstPort >   1024   AND   (  SrcPort   <   1024   OR   InIfSpeed   >=   1000   )  `,
			Output:  `DstPort > 1024 AND (SrcPort < 1024 OR InIfSpeed >= 1000)`,
			MetaOut: Meta{MainTableRequired: true},
		},
		{
			Input:   `DstPort > 1024 AND(SrcPort < 1024 OR InIfSpeed >= 1000)`,
			Output:  `DstPort > 1024 AND (SrcPort < 1024 OR InIfSpeed >= 1000)`,
			MetaOut: Meta{MainTableRequired: true},
		},
		{
			Input: `DstPort > 1024
                  AND (SrcPort < 1024 OR InIfSpeed >= 1000)`,
			Output:  `DstPort > 1024 AND (SrcPort < 1024 OR InIfSpeed >= 1000)`,
			MetaOut: Meta{MainTableRequired: true},
		},
		{Input: `(ExporterAddress=203.0.113.1)`, Output: `(ExporterAddress = toIPv6('203.0.113.1'))`},
		{Input: `ForwardingStatus >= 128 -- Nothing`, Output: `ForwardingStatus >= 128`},
		{
			Input: `
-- Example of commented request
-- Here we go
DstPort > 1024 -- Non-privileged port
AND SrcAS = AS12322 -- Proxad ASN`,
			Output:  `DstPort > 1024 AND SrcAS = 12322`,
			MetaOut: Meta{MainTableRequired: true},
		},
		{
			Input:  `InIfDescription = "This contains a -- comment" -- nope`,
			Output: `InIfDescription = 'This contains a -- comment'`,
		},
		{
			Input:  `InIfDescription = "This contains a /* comment"`,
			Output: `InIfDescription = 'This contains a /* comment'`,
		},
		{Input: `OutIfProvider /* That's the output provider */ = 'telia'`, Output: `OutIfProvider = 'telia'`},
		{
			Input: `OutIfProvider /* That's the
output provider */ = 'telia'`,
			Output: `OutIfProvider = 'telia'`,
		},
		{Input: `DstASPath = 65000`, Output: `has(DstASPath, 65000)`, MetaOut: Meta{MainTableRequired: true}},
		{Input: `DstASPath != 65000`, Output: `NOT has(DstASPath, 65000)`, MetaOut: Meta{MainTableRequired: true}},
		{Input: `DstCommunities = 65000:100`, Output: `has(DstCommunities, 4259840100)`, MetaOut: Meta{MainTableRequired: true}},
		{Input: `DstCommunities != 65000:100`, Output: `NOT has(DstCommunities, 4259840100)`, MetaOut: Meta{MainTableRequired: true}},
		{Input: `DstCommunities = 65000:100:200`, Output: `has(DstLargeCommunities, bitShiftLeft(65000::UInt128, 64) + bitShiftLeft(100::UInt128, 32) + 200::UInt128)`, MetaOut: Meta{MainTableRequired: true}},
		{Input: `DstCommunities != 65000:100:200`, Output: `NOT has(DstLargeCommunities, bitShiftLeft(65000::UInt128, 64) + bitShiftLeft(100::UInt128, 32) + 200::UInt128)`, MetaOut: Meta{MainTableRequired: true}},
		{Input: `DstCommunities = 215120:1:200`, Output: `has(DstLargeCommunities, bitShiftLeft(215120::UInt128, 64) + bitShiftLeft(1::UInt128, 32) + 200::UInt128)`, MetaOut: Meta{MainTableRequired: true}},
		{Input: `DstCommunities != 65000:65536:200`, Output: `NOT has(DstLargeCommunities, bitShiftLeft(65000::UInt128, 64) + bitShiftLeft(65536::UInt128, 32) + 200::UInt128)`, MetaOut: Meta{MainTableRequired: true}},
		{Input: `SrcVlan = 1000`, Output: `SrcVlan = 1000`},
		{Input: `DstVlan = 1000`, Output: `DstVlan = 1000`},
		{
			Input: `SrcAddrNAT = 203.0.113.4`, Output: `SrcAddrNAT = toIPv6('203.0.113.4')`,
			MetaOut: Meta{MainTableRequired: true},
		},
		{
			Input: `DstAddrNAT = 203.0.113.4`, Output: `DstAddrNAT = toIPv6('203.0.113.4')`,
			MetaOut: Meta{MainTableRequired: true},
		},
		{
			Input: `SrcPortNAT = 22`, Output: `SrcPortNAT = 22`,
			MetaOut: Meta{MainTableRequired: true},
		},
		{
			Input: `DstPortNAT = 22`, Output: `DstPortNAT = 22`,
			MetaOut: Meta{MainTableRequired: true},
		},
		{Input: `SrcMAC = 00:11:22:33:44:55`, Output: `SrcMAC = MACStringToNum('00:11:22:33:44:55')`},
		{Input: `DstMAC = 00:11:22:33:44:55`, Output: `DstMAC = MACStringToNum('00:11:22:33:44:55')`},
		{Input: `SrcMAC != 00:0c:fF:33:44:55`, Output: `SrcMAC != MACStringToNum('00:0c:ff:33:44:55')`},
		{Input: `SrcMAC = 0000.5e00.5301`, Output: `SrcMAC = MACStringToNum('00:00:5e:00:53:01')`},
		{Input: `SrcMAC = 00-11-22-33-44-55`, Output: `SrcMAC = MACStringToNum('00:11:22:33:44:55')`},
		{Input: `SrcMAC = 00.11.22.33.44.55`, Output: `SrcMAC = MACStringToNum('00:11:22:33:44:55')`},
		{Input: `SrcMAC = 0011-2233-4455`, Output: `SrcMAC = MACStringToNum('00:11:22:33:44:55')`},
		{Input: `SrcMAC = 001122-334455`, Output: `SrcMAC = MACStringToNum('00:11:22:33:44:55')`},
		{Input: `SrcMAC = 001122334455`, Output: `SrcMAC = MACStringToNum('00:11:22:33:44:55')`},
		{Input: `SrcMAC = 0011.2233.44AA`, Output: `SrcMAC = MACStringToNum('00:11:22:33:44:aa')`},
		{Input: `SrcMAC = 0011-2233-4455-- comment`, Output: `SrcMAC = MACStringToNum('00:11:22:33:44:55')`},
		{
			Input:  `SrcMAC IN (00-11-22-33-44-55,001122334455)`,
			Output: `SrcMAC IN (MACStringToNum('00:11:22:33:44:55'), MACStringToNum('00:11:22:33:44:55'))`,
		},
		{
			Input:  `SrcMAC IN (00:11:22:33:44:55, 00:0c:fF:33:44:55)`,
			Output: `SrcMAC IN (MACStringToNum('00:11:22:33:44:55'), MACStringToNum('00:0c:ff:33:44:55'))`,
		},
		{
			Input:  `DstMAC NOTIN (00:11:22:33:44:55, 0000.5e00.5301)`,
			Output: `DstMAC NOT IN (MACStringToNum('00:11:22:33:44:55'), MACStringToNum('00:00:5e:00:53:01'))`,
		},
		{
			Input:  `SrcMAC IN ( 00:11:22:33:44:55 )`,
			Output: `SrcMAC IN (MACStringToNum('00:11:22:33:44:55'))`,
		},
		{Input: `ipttl > 50`, Output: `IPTTL > 50`},
		{Input: `iptos = 0`, Output: `IPTos = 0`},
		{Input: `ipfragmentid != 0`, Output: `IPFragmentID != 0`},
		{Input: `ipfragmentoffset = 3`, Output: `IPFragmentOffset = 3`},
		{Input: `ipv6flowlabel = 0`, Output: `IPv6FlowLabel = 0`},
		{Input: `tcpflags = 2`, Output: `TCPFlags = 2`},
		{Input: `icmpv4type = 8 AND icmpv4code = 0`, Output: `ICMPv4Type = 8 AND ICMPv4Code = 0`},
		{Input: `icmpv6type = 8 or icmpv6code = 0`, Output: `ICMPv6Type = 8 OR ICMPv6Code = 0`},
		{Input: `icmpv6 = "echo-reply"`, Output: `ICMPv6 = 'echo-reply'`},
		{Input: `SrcAddrDimensionAttribute = "Test"`, Output: `SrcAddrDimensionAttribute = 'Test'`},
		{Input: `DstAddrDimensionAttribute = "Test"`, Output: `DstAddrDimensionAttribute = 'Test'`},
		{Input: `DstAddrRole = "Test"`, Output: `DstAddrRole = 'Test'`},
		{Input: `DstAddrPriority = 200`, Output: `DstAddrPriority = 200`},
		{Input: `DstAddrSibling = 2001:db8::1`, Output: `DstAddrSibling = toIPv6('2001:db8::1')`},
		{Input: `SrcAddrDimensionAttribute IN ("Test", "None")`, Output: `SrcAddrDimensionAttribute IN ('Test', 'None')`},
		{Input: `MPLSLabels = 76876`, Output: `has(MPLSLabels, 76876)`, MetaOut: Meta{MainTableRequired: true}},
		{Input: `MPLSLabels != 76876`, Output: `NOT has(MPLSLabels, 76876)`, MetaOut: Meta{MainTableRequired: true}},
		{Input: `MPLS1stLabel = 76876`, Output: `MPLS1stLabel = 76876`, MetaOut: Meta{MainTableRequired: true}},
		{Input: `MPLS2ndLabel > 76876`, Output: `MPLS2ndLabel > 76876`, MetaOut: Meta{MainTableRequired: true}},
		{Input: `MPLS3rdLabel < 76876`, Output: `MPLS3rdLabel < 76876`, MetaOut: Meta{MainTableRequired: true}},
	}
	config := schema.DefaultConfiguration()
	config.CustomDictionaries = make(map[string]schema.CustomDict)
	config.CustomDictionaries["test"] = schema.CustomDict{
		Keys: []schema.CustomDictKey{
			{Name: "SrcAddr"},
		},
		Attributes: []schema.CustomDictAttribute{
			{Name: "csv_col_name", Type: "String", Label: "DimensionAttribute"},
			{Name: "role", Type: "String"},
			{Name: "priority", Type: "UInt16"},
			{Name: "sibling", Type: "IPv6"},
		},
		Source:     "test.csv",
		Dimensions: []string{"SrcAddr", "DstAddr"},
	}
	s, _ := schema.New(config)
	s = s.EnableAllColumns()
	for _, tc := range cases {
		tc.MetaIn.Schema = s
		got, err := Parse("", []byte(tc.Input), GlobalStore("meta", &tc.MetaIn))
		if err != nil {
			t.Errorf("Parse(%q) error:\n%+v", tc.Input, err)
			continue
		}
		sql := got.(sb.Expr).String()
		if diff := helpers.Diff(sql, tc.Output); diff != "" {
			t.Errorf("Parse(%q) (-got, +want):\n%s", tc.Input, diff)
		}
		checkWhereParses(t, sql)
		if diff := helpers.Diff(tc.MetaIn, tc.MetaOut); diff != "" {
			t.Errorf("Parse(%q) meta (-got, +want):\n%s", tc.Input, diff)
		}
	}
}

func TestValidMaterializedFilter(t *testing.T) {
	cases := []struct {
		Input   string
		Output  string
		MetaIn  Meta
		MetaOut Meta
	}{
		{
			Input:   `DstNetPrefix = 192.168.0.128/27`,
			Output:  `DstNetPrefix = '192.168.0.128/27'`,
			MetaOut: Meta{MainTableRequired: false},
		},
		{
			Input:   `SrcNetPrefix = 192.168.0.128/27`,
			Output:  `SrcNetPrefix = '192.168.0.128/27'`,
			MetaOut: Meta{MainTableRequired: false},
		},
		{
			Input:   `SrcNetPrefix = 2001:db8::/48`,
			Output:  `SrcNetPrefix = '2001:db8::/48'`,
			MetaOut: Meta{MainTableRequired: false},
		},
		{
			Input:   `SrcNetPrefix = 192.168.0.128/27`,
			Output:  `DstNetPrefix = '192.168.0.128/27'`,
			MetaIn:  Meta{ReverseDirection: true},
			MetaOut: Meta{ReverseDirection: true},
		},
	}
	for _, tc := range cases {
		// A materialized prefix column is only worth querying directly once it
		// is also present outside the main table.
		s := schema.NewMock(t).EnableAllColumns()
		cd, _ := s.Schema.LookupColumnByKey(schema.ColumnDstNetPrefix)
		cd.ClickHouseMaterialized = true
		cd.ClickHouseMainOnly = false
		cs, _ := s.Schema.LookupColumnByKey(schema.ColumnSrcNetPrefix)
		cs.ClickHouseMaterialized = true
		cs.ClickHouseMainOnly = false

		tc.MetaIn.Schema = s
		got, err := Parse("", []byte(tc.Input), GlobalStore("meta", &tc.MetaIn))
		if err != nil {
			t.Errorf("Parse(%q) error:\n%+v", tc.Input, err)
			continue
		}
		sql := got.(sb.Expr).String()
		if diff := helpers.Diff(sql, tc.Output); diff != "" {
			t.Errorf("Parse(%q) (-got, +want):\n%s", tc.Input, diff)
		}
		checkWhereParses(t, sql)
		if diff := helpers.Diff(tc.MetaIn, tc.MetaOut); diff != "" {
			t.Errorf("Parse(%q) meta (-got, +want):\n%s", tc.Input, diff)
		}
	}
}

// TestPrefixFilterMainTableRequired checks a filter on a prefix only asks for
// the main table when one of the columns it uses lives there.
func TestPrefixFilterMainTableRequired(t *testing.T) {
	cases := []struct {
		Description  string
		Materialized bool
		MainOnly     bool
		Expected     bool
	}{
		{
			// The default schema: the address and the mask are on the main
			// table only.
			Description: "address and mask on the main table",
			MainOnly:    true,
			Expected:    true,
		}, {
			Description: "address and mask on every table",
			MainOnly:    false,
			Expected:    false,
		}, {
			Description:  "materialized prefix on the main table",
			Materialized: true,
			MainOnly:     true,
			Expected:     true,
		}, {
			Description:  "materialized prefix on every table",
			Materialized: true,
			MainOnly:     false,
			Expected:     false,
		},
	}
	for _, tc := range cases {
		t.Run(tc.Description, func(t *testing.T) {
			s := schema.NewMock(t).EnableAllColumns()
			for _, key := range []schema.ColumnKey{
				schema.ColumnSrcAddr, schema.ColumnSrcNetMask, schema.ColumnSrcNetPrefix,
			} {
				column, _ := s.Schema.LookupColumnByKey(key)
				column.ClickHouseMainOnly = tc.MainOnly
			}
			if tc.Materialized {
				column, _ := s.Schema.LookupColumnByKey(schema.ColumnSrcNetPrefix)
				column.ClickHouseMaterialized = true
			}

			meta := Meta{Schema: s}
			if _, err := Parse("", []byte(`SrcNetPrefix = 192.168.0.128/27`),
				GlobalStore("meta", &meta)); err != nil {
				t.Fatalf("Parse() error:\n%+v", err)
			}
			if diff := helpers.Diff(meta.MainTableRequired, tc.Expected); diff != "" {
				t.Errorf("Parse() MainTableRequired (-got, +want):\n%s", diff)
			}
		})
	}
}

func TestInvalidFilter(t *testing.T) {
	cases := []struct {
		Input     string
		EnableAll bool
	}{
		{Input: `ExporterName`},
		{Input: `ExporterName = `},
		{Input: `ExporterName = 'something`},
		{Input: `ExporterName='something"`},
		{Input: `ExporterNamee="something"`},
		{Input: `ExporterName>"something"`},
		{Input: `ExporterAddress=203.0.113`},
		{Input: `ExporterAddress=2001:db8`},
		{Input: `ExporterAddress="2001:db8:0::1"`},
		{Input: `SrcAS=12322a`},
		{Input: `SrcAS=785473854857857485784`},
		{Input: `DstCommunities = 65536:1`},
		{Input: `EType = ipv7`},
		{Input: `InIfBoundary = ingress`},
		{Input: `FlowDirection = external`},
		{Input: `Proto = 100 AND`},
		{Input: `AND Proto = 100`},
		{Input: `Proto = 100AND Proto = 100`},
		{Input: `Proto = 100 ANDProto = 100`},
		{Input: `Proto = 100 AND (Proto = 100`},
		{Input: `Proto = 100 /* Hello !`},
		{Input: `SrcAS IN (AS12322, 29447`},
		{Input: `SrcAS IN (AS12322 29447)`},
		{Input: `SrcAS IN (AS12322,`},
		{Input: `SrcVlan = 1000`},
		{Input: `DstVlan = 1000`},
		{Input: `SrcMAC = 00:11:22:33:44:55:66`, EnableAll: true},
		{Input: `SrcMAC = 00:11-22:33:44:55`, EnableAll: true},
		{Input: `SrcMAC = 0011.22.33.44.55`, EnableAll: true},
		{Input: `SrcMAC = 001.122.334.455`, EnableAll: true},
		{Input: `SrcMAC = 0:1:2:3:4:5`, EnableAll: true},
		{Input: `SrcMAC = 00112233445`, EnableAll: true},
		{Input: `SrcMAC = 00:11:22:33:44:5g`, EnableAll: true},
		{Input: `SrcAddrDimensionAttribute = 8`},
		{Input: `InvalidDimensionAttribute = "Test"`},
		{Input: `SrcPort < ExporterName`},
		{Input: `SrcPort < SrcAS`},
		{Input: `SrcPort < DstPortt`},
		{Input: `SrcPort IN (DstPort)`},
		{Input: `SrcAS = ExporterName`},
		{Input: `SrcAS = DstASPath`},
		{Input: `SrcAS IN (DstAS)`},
		{Input: `InIfProvider LIKE OutIfProvider`},
		{Input: `InIfProvider IN (OutIfProvider)`},
		{Input: `InIfProvider = SrcAS`},
		{Input: `InIfProvider = OutIfProviderr`},
	}
	config := schema.DefaultConfiguration()
	config.CustomDictionaries = make(map[string]schema.CustomDict)
	config.CustomDictionaries["test"] = schema.CustomDict{
		Keys: []schema.CustomDictKey{
			{Name: "SrcAddr"},
		},
		Attributes: []schema.CustomDictAttribute{
			{Name: "csv_col_name", Type: "string", Label: "DimensionAttribute"},
			{Name: "role", Type: "string"},
		},
		Source:     "test.csv",
		Dimensions: []string{"SrcAddr", "DstAddr"},
	}

	s, _ := schema.New(config)

	for _, tc := range cases {
		sch := schema.NewMock(t)
		if tc.EnableAll {
			s = s.EnableAllColumns()
		}
		out, err := Parse("", []byte(tc.Input), GlobalStore("meta", &Meta{Schema: sch}))
		if err == nil {
			t.Errorf("Parse(%q) didn't throw an error (got %s)", tc.Input, out)
		}
	}
}

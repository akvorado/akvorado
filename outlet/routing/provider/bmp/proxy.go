// SPDX-FileCopyrightText: 2026 Free Mobile
// SPDX-License-Identifier: AGPL-3.0-only

package bmp

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"strings"

	"golang.org/x/sys/unix"
)

// See https://www.haproxy.org/download/3.5/doc/proxy-protocol.txt
const (
	proxyVersionNone = "none"
	proxyVersion1    = "v1"
	proxyVersion2    = "v2"

	proxyV1Prefix    = "PROXY "
	proxyV1MaxLength = 107
	proxyV2Signature = "\r\n\r\n\x00\r\nQUIT\n"
)

var (
	errNoProxyHeader  = errors.New("no PROXY header")
	errNoProxyAddress = errors.New("no TCP source address in PROXY header")
)

// peekByte returns the next byte of a connection without consuming it.
func peekByte(conn *net.TCPConn) (byte, error) {
	rawConn, err := conn.SyscallConn()
	if err != nil {
		return 0, err
	}
	var n int
	var peekErr error
	b := make([]byte, 1)
	if err := rawConn.Read(func(fd uintptr) bool {
		for {
			n, _, peekErr = unix.Recvfrom(int(fd), b, unix.MSG_PEEK)
			if peekErr != unix.EINTR {
				return peekErr != unix.EAGAIN
			}
		}
	}); err != nil {
		return 0, err
	}
	if peekErr != nil {
		return 0, peekErr
	}
	if n == 0 {
		return 0, io.EOF
	}
	return b[0], nil
}

// readProxyHeader reads the optional PROXY header of a connection. It returns
// the address of the exporter and the version of the PROXY protocol.
func readProxyHeader(conn *net.TCPConn, remote netip.Addr, mode ProxyProtocol) (netip.Addr, string, error) {
	if mode == ProxyProtocolDisabled {
		return remote, proxyVersionNone, nil
	}
	first, err := peekByte(conn)
	if err != nil {
		// The connection is down, the next read fails too.
		return remote, proxyVersionNone, nil
	}
	var exporter netip.Addr
	var version string
	switch {
	case first == proxyV1Prefix[0]:
		version = proxyVersion1
		exporter, err = readProxyV1(conn)
	case first == proxyV2Signature[0]:
		version = proxyVersion2
		exporter, err = readProxyV2(conn)
	case mode == ProxyProtocolEnabled:
		err = errNoProxyHeader
	default:
		return remote, proxyVersionNone, nil
	}
	if errors.Is(err, errNoProxyAddress) && mode == ProxyProtocolAuto {
		exporter, err = remote, nil
	}
	if err != nil {
		return netip.Addr{}, "", err
	}
	return exporter, version, nil
}

// readProxyV1 reads a PROXY header version 1.
func readProxyV1(conn io.Reader) (netip.Addr, error) {
	// Read byte by byte to not read the start of the first BMP message.
	line := make([]byte, 0, proxyV1MaxLength)
	for !bytes.HasSuffix(line, []byte("\r\n")) {
		if len(line) == cap(line) {
			return netip.Addr{}, errors.New("PROXY header too long")
		}
		line = line[:len(line)+1]
		if _, err := io.ReadFull(conn, line[len(line)-1:]); err != nil {
			return netip.Addr{}, fmt.Errorf("cannot read PROXY header: %w", err)
		}
	}
	header, ok := strings.CutPrefix(string(line[:len(line)-2]), proxyV1Prefix)
	if !ok {
		return netip.Addr{}, errors.New("invalid PROXY header")
	}
	// PROTOCOL SRC DST SPORT DPORT
	fields := strings.Split(header, " ")
	if fields[0] == "UNKNOWN" {
		return netip.Addr{}, errNoProxyAddress
	}
	if len(fields) != 5 || (fields[0] != "TCP4" && fields[0] != "TCP6") {
		return netip.Addr{}, errors.New("invalid PROXY header")
	}
	src, err := netip.ParseAddr(fields[1])
	if err != nil {
		return netip.Addr{}, fmt.Errorf("invalid source address in PROXY header: %w", err)
	}
	if src.Is4() != (fields[0] == "TCP4") || src.Zone() != "" {
		return netip.Addr{}, errors.New("invalid source address in PROXY header")
	}
	return src, nil
}

// readProxyV2 reads a PROXY header version 2.
func readProxyV2(conn io.Reader) (netip.Addr, error) {
	// Signature, version and command, family, length
	header := make([]byte, len(proxyV2Signature)+4)
	if _, err := io.ReadFull(conn, header); err != nil {
		return netip.Addr{}, fmt.Errorf("cannot read PROXY header: %w", err)
	}
	fields, ok := bytes.CutPrefix(header, []byte(proxyV2Signature))
	if !ok || fields[0]>>4 != 2 {
		return netip.Addr{}, errors.New("invalid PROXY header")
	}
	payload := make([]byte, binary.BigEndian.Uint16(fields[2:]))
	if _, err := io.ReadFull(conn, payload); err != nil {
		return netip.Addr{}, fmt.Errorf("cannot read PROXY header: %w", err)
	}
	switch fields[0] & 0xf {
	case 0: // LOCAL, used for health checks or when the source is unknown
		return netip.Addr{}, errNoProxyAddress
	case 1: // PROXY
	default:
		return netip.Addr{}, errors.New("unknown command in PROXY header")
	}
	// The source address is first, then the destination address and the ports.
	var addrLen int
	switch fields[1] {
	case 0x11: // TCP over IPv4
		addrLen = 4
	case 0x21: // TCP over IPv6
		addrLen = 16
	default:
		return netip.Addr{}, errNoProxyAddress
	}
	if len(payload) < 2*addrLen+4 {
		return netip.Addr{}, errors.New("PROXY header too short")
	}
	src, _ := netip.AddrFromSlice(payload[:addrLen])
	return src, nil
}

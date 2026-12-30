// SPDX-FileCopyrightText: 2022 Free Mobile
// SPDX-License-Identifier: AGPL-3.0-only

// Package bmp provides a BMP server to receive BGP routes from
// various exporters.
package bmp

import (
	"context"
	"fmt"
	"net"
	"net/netip"
	"runtime/pprof"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/sys/unix"
	"gopkg.in/tomb.v2"

	"akvorado/common/helpers"
	"akvorado/common/reporter"
	"akvorado/outlet/routing/provider"
)

// providerState tells if the provider has enough routes to use the fallback.
type providerState int

const (
	stateIdle     providerState = iota // no connection yet
	stateStarting                      // waiting for complete RIBs
	stateStarted                       // all RIBs were complete once or the initial delay is over
)

// Provider represents the BMP provider.
type Provider struct {
	r           *reporter.Reporter
	d           *Dependencies
	t           tomb.Tomb
	config      Configuration
	acceptedRDs map[RD]struct{}
	acceptedRTs map[RT]struct{}
	active      atomic.Bool

	address net.Addr
	metrics metrics

	// RIB management
	ribs        atomic.Pointer[ribSet]     // RIBs used for lookups, updated with the lock held
	connections map[netip.Addr]*connection // last connection of each exporter
	state       providerState
	mu          sync.Mutex
}

// Dependencies define the dependencies of the BMP component.
type Dependencies = provider.Dependencies

var (
	_ provider.Provider      = &Provider{}
	_ provider.Configuration = Configuration{}
)

// New creates a new BMP component from its configuration.
func (configuration Configuration) New(r *reporter.Reporter, dependencies Dependencies) (provider.Provider, error) {
	p := Provider{
		r:      r,
		d:      &dependencies,
		config: configuration,

		connections: make(map[netip.Addr]*connection),
	}
	p.ribs.Store(&ribSet{
		exporters: make(map[netip.Addr]*connection),
		changed:   make(chan struct{}),
	})
	if len(p.config.RDs) > 0 {
		p.acceptedRDs = make(map[RD]struct{})
		for _, rd := range p.config.RDs {
			p.acceptedRDs[rd] = struct{}{}
		}
	}
	if len(p.config.RTs) > 0 {
		p.acceptedRTs = make(map[RT]struct{})
		for _, rt := range p.config.RTs {
			p.acceptedRTs[rt] = struct{}{}
		}
	}

	p.d.Daemon.Track(&p.t, "outlet/bmp")
	p.initMetrics()
	return &p, nil
}

// Start starts the BMP provider.
func (p *Provider) Start() error {
	p.r.Info().Msg("starting BMP provider")
	listener, err := net.Listen("tcp", p.config.Listen)
	if err != nil {
		return fmt.Errorf("unable to listen to %v: %w", p.config.Listen, err)
	}
	p.address = listener.Addr()

	// Listener
	ctx := p.t.Context(context.Background())
	errLogger := p.r.Sample(reporter.BurstSampler(time.Minute, 1))
	p.t.Go(func() error {
		labels := pprof.Labels("goroutine", "bmp-listener")
		pprof.SetGoroutineLabels(pprof.WithLabels(context.Background(), labels))
		for {
			conn, err := helpers.Accept(ctx, listener, func(err error, delay time.Duration) {
				errLogger.Err(err).
					Str("listen", p.config.Listen).
					Msgf("cannot accept new connection, retrying in %s", delay)
			})
			if err != nil {
				return nil
			}
			tcpConn := conn.(*net.TCPConn)
			remote := conn.RemoteAddr().(*net.TCPAddr)
			remoteIP, _ := netip.AddrFromSlice(remote.IP)
			if p.config.ReceiveBuffer > 0 {
				if err := tcpConn.SetReadBuffer(int(p.config.ReceiveBuffer)); err != nil {
					p.r.Warn().
						Str("error", err.Error()).
						Str("listen", p.config.Listen).
						Msgf("unable to set requested TCP receive buffer size (%d bytes)", p.config.ReceiveBuffer)
				}
			}
			// Verify the buffer size was actually set correctly
			var actualSize int
			if syscallConn, err := tcpConn.SyscallConn(); err == nil {
				syscallConn.Control(func(fd uintptr) {
					if val, err := unix.GetsockoptInt(int(fd), unix.SOL_SOCKET, unix.SO_RCVBUF); err == nil {
						actualSize = val
					}
				})
				if p.config.ReceiveBuffer > 0 && actualSize < int(p.config.ReceiveBuffer) {
					p.r.Warn().
						Str("listen", p.config.Listen).
						Int("requested", int(p.config.ReceiveBuffer)).
						Int("actual", actualSize).
						Msg("TCP receive buffer size was capped by system limits (check net.core.rmem_max)")
				}
			}
			tcpConn.SetLinger(0)
			if err := tcpConn.SetKeepAlive(true); err != nil {
				p.r.Err(err).Msg("unable to enable keepalive")
			} else if err := tcpConn.SetKeepAlivePeriod(time.Minute); err != nil {
				p.r.Err(err).Msg("unable to set keepalive period")
			}
			p.t.Go(func() error {
				stop := context.AfterFunc(ctx, func() { tcpConn.Close() })
				exporterIP, version, err := readProxyHeader(tcpConn, remoteIP, p.config.ProxyProtocol)
				stop()
				if err != nil {
					tcpConn.Close()
					if p.t.Alive() {
						remoteStr := remoteIP.Unmap().String()
						errLogger.Err(err).Str("remote", remoteStr).Msg("cannot get exporter address from proxy")
						p.metrics.errors.WithLabelValues(remoteStr, "invalid PROXY header").Inc()
					}
					return nil
				}
				c := p.newConnection(tcpConn, exporterIP)
				exporterStr := c.exporterStr
				p.metrics.proxyConnections.WithLabelValues(exporterStr, version).Inc()
				p.metrics.bufferSize.WithLabelValues(exporterStr).Set(float64(actualSize))
				labels := pprof.Labels("goroutine", fmt.Sprintf("bmp-connection-%s", exporterStr))
				pprof.SetGoroutineLabels(pprof.WithLabels(context.Background(), labels))
				return p.serveConnection(c)
			})
		}
	})
	p.t.Go(func() error {
		<-ctx.Done()
		listener.Close()
		return nil
	})
	return nil
}

// Stop stops the BMP provider.
func (p *Provider) Stop() error {
	defer p.r.Info().Msg("BMP component stopped")
	p.r.Info().Msg("stopping BMP component")
	p.t.Kill(nil)
	return p.t.Wait()
}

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
	"syscall"
	"time"

	"github.com/benbjohnson/clock"
	"gopkg.in/tomb.v2"

	"akvorado/common/helpers"
	"akvorado/common/reporter"
	"akvorado/outlet/routing/provider"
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

	// RIB management with peers
	rib               *rib
	peers             map[peerKey]*peerInfo
	lastPeerReference uint32
	staleTimer        *clock.Timer
	mu                sync.RWMutex

	// batched peer removal
	peersToRemove    map[peerKey]peerToRemove
	muPeersToRemove  sync.Mutex // lock for peersToRemove and removePeersTimer
	muRemovePeers    sync.Mutex // lock for the removePeers timer callback
	removePeersTimer *clock.Timer
}

// Dependencies define the dependencies of the BMP component.
type Dependencies = provider.Dependencies

var (
	_ provider.Provider      = &Provider{}
	_ provider.Configuration = Configuration{}
)

// New creates a new BMP component from its configuration.
func (configuration Configuration) New(r *reporter.Reporter, dependencies Dependencies) (provider.Provider, error) {
	if dependencies.Clock == nil {
		dependencies.Clock = clock.New()
	}
	p := Provider{
		r:      r,
		d:      &dependencies,
		config: configuration,

		rib:   newRIB(int(configuration.RIBShards)),
		peers: make(map[peerKey]*peerInfo),
	}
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
	p.staleTimer = p.d.Clock.AfterFunc(time.Hour, p.removeStalePeers)

	// Queue peers to remove in order to process them in batches
	p.peersToRemove = make(map[peerKey]peerToRemove)
	p.removePeersTimer = p.d.Clock.AfterFunc(10*time.Second, p.removePeers)
	p.removePeersTimer.Stop()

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
		var lastConnection uint64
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
			exporterIP, _ := netip.AddrFromSlice(remote.IP)
			exporter := netip.AddrPortFrom(exporterIP, uint16(remote.Port))
			exporterStr := exporter.Addr().Unmap().String()
			if p.config.ReceiveBuffer > 0 {
				if err := tcpConn.SetReadBuffer(int(p.config.ReceiveBuffer)); err != nil {
					p.r.Warn().
						Str("error", err.Error()).
						Str("listen", p.config.Listen).
						Msgf("unable to set requested TCP receive buffer size (%d bytes)", p.config.ReceiveBuffer)
				}
			}
			// Verify the buffer size was actually set correctly
			if syscallConn, err := tcpConn.SyscallConn(); err == nil {
				var actualSize int
				syscallConn.Control(func(fd uintptr) {
					if val, err := syscall.GetsockoptInt(int(fd), syscall.SOL_SOCKET, syscall.SO_RCVBUF); err == nil {
						actualSize = val
					}
				})
				p.metrics.bufferSize.WithLabelValues(exporterStr).Set(float64(actualSize))
				if p.config.ReceiveBuffer > 0 && actualSize < int(p.config.ReceiveBuffer) {
					p.r.Warn().
						Str("listen", p.config.Listen).
						Int("requested", int(p.config.ReceiveBuffer)).
						Int("actual", actualSize).
						Msg("TCP receive buffer size was capped by system limits (check net.core.rmem_max)")
				}
			}
			p.active.Store(true)
			lastConnection++
			connection := lastConnection
			p.t.Go(func() error {
				labels := pprof.Labels("goroutine", fmt.Sprintf("bmp-connection-%s", exporterStr))
				pprof.SetGoroutineLabels(pprof.WithLabels(context.Background(), labels))
				return p.serveConnection(tcpConn, exporter, connection, exporterStr)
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

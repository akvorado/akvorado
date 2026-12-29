// SPDX-FileCopyrightText: 2026 Free Mobile
// SPDX-License-Identifier: AGPL-3.0-only

package bmp

import (
	"context"
	"maps"
	"net"
	"net/netip"
	"sync/atomic"
	"time"
)

// readyDelay is the time to wait after the last expected End-of-RIB. Some
// exporters send the routes of a peer before announcing the next peer.
const readyDelay = 5 * time.Second

// connection is a BMP connection from an exporter, with its own RIB.
type connection struct {
	conn        net.Conn
	exporter    netip.Addr
	exporterStr string
	replaced    chan struct{} // closed when there is a newer connection
	done        chan struct{} // closed when the connection is down and cleaned up

	// Only used by the goroutine processing messages, until the connection is
	// down.
	rib               *rib
	peers             map[peerKey]*peerInfo
	lastPeerReference uint32

	ready    atomic.Bool // are the routes used for lookups? Updated with the lock held.
	deadline time.Time   // when to use the routes, even if incomplete

	// Protected by the provider lock.
	attached   bool
	dropped    bool
	hasPeers   bool // have we seen at least one peer?
	complete   bool // have we received all the expected End-of-RIB?
	readyAt    time.Time
	readyTimer *time.Timer
	keepTimer  *time.Timer
}

// ribSet is an immutable set of RIBs. Each exporter has at most one.
type ribSet struct {
	exporters    map[netip.Addr]*connection
	fallback     *connection // complete RIB with the most prefixes
	fallbackSize int         // number of prefixes when selected
	fallbackWait bool        // is it too soon to use the fallback?
	changed      chan struct{}
}

// newConnection creates a connection for an exporter.
func (p *Provider) newConnection(conn net.Conn, exporter netip.Addr) *connection {
	exporter = exporter.Unmap()
	return &connection{
		conn:        conn,
		exporter:    exporter,
		exporterStr: exporter.String(),
		replaced:    make(chan struct{}),
		done:        make(chan struct{}),
		rib:         newRIB(int(p.config.RIBShards)),
		peers:       make(map[peerKey]*peerInfo),
	}
}

// registerConnection makes a connection the only one for its exporter. It
// closes the previous one and waits for its cleanup. It returns false if the
// connection should not be used.
func (p *Provider) registerConnection(c *connection) bool {
	p.mu.Lock()
	previous := p.connections[c.exporter]
	p.connections[c.exporter] = c
	p.mu.Unlock()
	if previous == nil {
		return true
	}
	p.r.Warn().
		Str("exporter", c.exporterStr).
		Msg("new connection from the same exporter, close the previous one")
	close(previous.replaced)
	previous.conn.Close()
	select {
	case <-previous.done:
	case <-p.t.Dying():
		return false
	}
	select {
	case <-c.replaced:
		return false
	default:
		return true
	}
}

// attachConnection starts the collection of routes for a connection. The
// previous connection from the same exporter should be down.
func (p *Provider) attachConnection(c *connection) {
	p.mu.Lock()
	defer p.mu.Unlock()
	now := time.Now()
	c.attached = true
	if p.state == stateIdle {
		p.state = stateStarting
		time.AfterFunc(p.config.InitialDelay, func() {
			p.mu.Lock()
			defer p.mu.Unlock()
			p.state = stateStarted
			p.publishRIBs(p.ribs.Load().exporters)
		})
	}
	c.deadline = now.Add(p.config.InitialDelay)

	exporters := p.ribs.Load().exporters
	current := exporters[c.exporter]
	if current == nil || !current.ready.Load() {
		if current != nil {
			// Do not wait longer when an exporter reconnects in a loop.
			c.deadline = current.deadline
			p.dropConnection(current)
		}
		exporters = maps.Clone(exporters)
		exporters[c.exporter] = c
		p.publishRIBs(exporters)
	}
	p.active.Store(true)
	c.readyAt = c.deadline
	c.readyTimer = time.AfterFunc(c.readyAt.Sub(now), func() {
		p.mu.Lock()
		defer p.mu.Unlock()
		if c.dropped || c.ready.Load() || time.Now().Before(c.readyAt) {
			return
		}
		if !c.complete && c.keepTimer != nil {
			// The connection is down, we won't get the missing routes.
			p.expireConnection(c)
			return
		}
		if !c.complete && c.hasPeers {
			p.metrics.initialDelayElapsed.WithLabelValues(c.exporterStr).Inc()
		}
		p.markReady(c)
	})
}

// detachConnection handles a connection going down. Its routes are kept for
// some time if they are used for lookups.
func (p *Provider) detachConnection(c *connection) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.connections[c.exporter] == c {
		delete(p.connections, c.exporter)
	}
	if p.ribs.Load().exporters[c.exporter] != c {
		p.dropConnection(c)
		return
	}
	c.keepTimer = time.AfterFunc(p.config.Keep, func() {
		p.mu.Lock()
		defer p.mu.Unlock()
		if !c.dropped {
			p.expireConnection(c)
		}
	})
}

// expireConnection stops using the routes of a connection which is down. This
// should be called with the lock held.
func (p *Provider) expireConnection(c *connection) {
	p.dropConnection(c)
	exporters := maps.Clone(p.ribs.Load().exporters)
	delete(exporters, c.exporter)
	if next := p.connections[c.exporter]; next != nil && next.attached {
		exporters[c.exporter] = next
	}
	p.publishRIBs(exporters)
}

// dropConnection releases a connection which is down. This should be called
// with the lock held.
func (p *Provider) dropConnection(c *connection) {
	c.dropped = true
	c.readyTimer.Stop()
	if c.keepTimer != nil {
		c.keepTimer.Stop()
	}
	p.metrics.routes.WithLabelValues(c.exporterStr).Sub(float64(c.rib.countRoutes()))
	p.metrics.prefixesRemoved.WithLabelValues(c.exporterStr).Add(float64(c.rib.size()))
	if peers := len(c.peers); peers > 0 {
		p.metrics.peers.WithLabelValues(c.exporterStr).Sub(float64(peers))
		p.metrics.peerRemovalDone.WithLabelValues(c.exporterStr).Add(float64(peers))
	}
}

// markReady uses the routes of a connection for lookups. This should be called
// with the lock held.
func (p *Provider) markReady(c *connection) {
	p.r.Info().
		Str("exporter", c.exporterStr).
		Int("prefixes", c.rib.size()).
		Bool("complete", c.complete).
		Msg("routes are ready")
	c.ready.Store(true)
	c.readyTimer.Stop()
	exporters := maps.Clone(p.ribs.Load().exporters)
	if current := exporters[c.exporter]; current != nil && current != c {
		p.dropConnection(current)
	}
	exporters[c.exporter] = c
	p.publishRIBs(exporters)
}

// updateReadiness schedules when to use the routes of a connection, depending
// on the End-of-RIB still expected.
func (p *Provider) updateReadiness(c *connection) {
	if c.ready.Load() {
		return
	}
	now := time.Now()
	readyAt := now.Add(readyDelay)
	complete := true
	for _, pinfo := range c.peers {
		if len(pinfo.pendingFamilies) > 0 {
			readyAt = c.deadline
			complete = false
			break
		}
	}
	if readyAt.After(c.deadline) {
		readyAt = c.deadline
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if c.ready.Load() {
		return
	}
	c.complete = complete
	c.readyAt = readyAt
	c.readyTimer.Reset(readyAt.Sub(now))
}

// similarSizes tells if the difference between two RIB sizes is too small to
// select another fallback.
func similarSizes(a, b int) bool {
	return max(a, b)-min(a, b) <= min(a, b)/10
}

// publishRIBs publishes a new set of RIBs. This should be called with the lock
// held. The provided map should not be modified after this call.
func (p *Provider) publishRIBs(exporters map[netip.Addr]*connection) {
	previous := p.ribs.Load()
	next := &ribSet{
		exporters: exporters,
		changed:   make(chan struct{}),
	}
	loading := false
	for _, c := range exporters {
		if !c.ready.Load() {
			loading = true
			continue
		}
		if size := c.rib.size(); next.fallback == nil || size > next.fallbackSize {
			next.fallback = c
			next.fallbackSize = size
		}
	}
	// Keep the same fallback when sizes are similar.
	if c := previous.fallback; c != nil && exporters[c.exporter] == c {
		if size := c.rib.size(); similarSizes(size, next.fallbackSize) {
			next.fallback = c
			next.fallbackSize = size
		}
	}
	// On start, the first complete RIB may not be the best one.
	if len(exporters) > 0 && !loading {
		p.state = stateStarted
	}
	next.fallbackWait = loading && (p.state != stateStarted || next.fallbackSize == 0)
	p.ribs.Store(next)
	close(previous.changed)
}

// updateFallback selects a new fallback RIB if needed after an update of the
// provided connection.
func (p *Provider) updateFallback(c *connection) {
	ribs := p.ribs.Load()
	if !c.ready.Load() || ribs.exporters[c.exporter] != c {
		return
	}
	size := c.rib.size()
	if similarSizes(size, ribs.fallbackSize) {
		return
	}
	if c != ribs.fallback && size < ribs.fallbackSize {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.publishRIBs(p.ribs.Load().exporters)
}

// lookupRIB returns the RIB to use for the provided exporter. It returns nil if
// there is none. It blocks if routes are not complete and there is no fallback.
func (p *Provider) lookupRIB(ctx context.Context, exporter netip.Addr) *rib {
	exporter = exporter.Unmap()
	for {
		ribs := p.ribs.Load()
		c := ribs.exporters[exporter]
		loading := c != nil && !c.ready.Load()
		if c != nil && !loading && c.rib.size() > 0 {
			return c.rib
		}
		if p.config.ExporterFallback {
			if !ribs.fallbackWait {
				if ribs.fallback == nil {
					return nil
				}
				return ribs.fallback.rib
			}
		} else if !loading {
			return nil
		}
		select {
		case <-ribs.changed:
		case <-ctx.Done():
			return nil
		}
	}
}

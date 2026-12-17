// SPDX-FileCopyrightText: 2026 Free Mobile
// SPDX-License-Identifier: AGPL-3.0-only

// Package customdict fills the columns of the custom dictionaries in the
// outlet. The dictionaries are read from CSV files and reloaded when they
// change.
package customdict

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sync/atomic"
	"time"

	"github.com/fsnotify/fsnotify"
	"gopkg.in/tomb.v2"

	"akvorado/common/daemon"
	"akvorado/common/reporter"
	"akvorado/common/schema"
)

// Component represents the custom dictionaries component.
type Component struct {
	r *reporter.Reporter
	d *Dependencies
	t tomb.Tomb

	// names are the names of the dictionaries.
	names []string
	// dictionaries share their indexes with names.
	dictionaries atomic.Pointer[[]*dictionary]
	// lookups are the list of dictionary lookups to execute on each flow.
	lookups []lookup

	metrics metrics
}

// lookup is a lookup with the index of its dictionary.
type lookup struct {
	schema.CustomDictLookup
	dictionary int
}

// reloadDelay is the time without change before reloading a file. This
// avoids reading a file which is still being written.
var reloadDelay = 500 * time.Millisecond

// Dependencies define the dependencies of the custom dictionaries component.
type Dependencies struct {
	Daemon daemon.Component
	Schema *schema.Component
}

// New creates a new custom dictionaries component.
func New(r *reporter.Reporter, dependencies Dependencies) (*Component, error) {
	configs := dependencies.Schema.GetCustomDictConfig()
	c := Component{
		r:     r,
		d:     &dependencies,
		names: slices.Sorted(maps.Keys(configs)),
	}
	// Until loaded, dictionaries only provide default values
	dictionaries := make([]*dictionary, len(c.names))
	for i, name := range c.names {
		d, err := newDictionary(configs[name], dependencies.Schema.CustomDictKeyKinds(name))
		if err != nil {
			return nil, fmt.Errorf("custom dictionary %s: %w", name, err)
		}
		dictionaries[i] = d
	}
	c.dictionaries.Store(&dictionaries)
	for _, l := range dependencies.Schema.CustomDictLookups() {
		c.lookups = append(c.lookups, lookup{
			CustomDictLookup: l,
			dictionary:       slices.Index(c.names, l.Dictionary),
		})
	}
	dependencies.Daemon.Track(&c.t, "outlet/customdict")
	c.initMetrics()
	return &c, nil
}

// Start starts the custom dictionaries component. It fails if a dictionary
// cannot be loaded.
func (c *Component) Start() error {
	c.t.Go(func() error {
		<-c.t.Dying()
		return nil
	})
	if len(c.names) == 0 {
		return nil
	}
	c.r.Info().Msg("starting custom dictionaries component")
	for i, name := range c.names {
		if err := c.load(i); err != nil {
			return fmt.Errorf("cannot load custom dictionary %s: %w", name, err)
		}
	}

	// Watch for modifications
	watcher, err := fsnotify.NewWatcher()
	if err != nil {
		return fmt.Errorf("cannot setup watcher: %w", err)
	}
	configs := c.d.Schema.GetCustomDictConfig()
	dirs := map[string]struct{}{}
	for _, name := range c.names {
		dirs[filepath.Dir(configs[name].Source)] = struct{}{}
	}
	for dir := range dirs {
		if err := watcher.Add(dir); err != nil {
			watcher.Close()
			return fmt.Errorf("cannot watch custom dictionary directory: %w", err)
		}
	}
	c.t.Go(func() error {
		errLogger := c.r.Sample(reporter.BurstSampler(10*time.Second, 1))
		defer watcher.Close()
		pending := map[int]struct{}{}
		timer := time.NewTimer(reloadDelay)
		timer.Stop()
		defer timer.Stop()
		for {
			select {
			case <-c.t.Dying():
				return nil
			case err, ok := <-watcher.Errors:
				if !ok {
					return errors.New("file watcher died")
				}
				errLogger.Err(err).Msg("error from watcher")
			case event, ok := <-watcher.Events:
				if !ok {
					return errors.New("file watcher died")
				}
				if !event.Has(fsnotify.Write) && !event.Has(fsnotify.Create) {
					continue
				}
				path := filepath.Clean(event.Name)
				matched := false
				for i, name := range c.names {
					if filepath.Clean(configs[name].Source) == path {
						pending[i] = struct{}{}
						matched = true
					}
				}
				if matched {
					timer.Reset(reloadDelay)
				}
			case <-timer.C:
				for _, i := range slices.Sorted(maps.Keys(pending)) {
					if err := c.load(i); err != nil {
						c.r.Err(err).Str("dictionary", c.names[i]).Msg("cannot reload custom dictionary")
					}
				}
				clear(pending)
			}
		}
	})
	return nil
}

// Stop stops the custom dictionaries component.
func (c *Component) Stop() error {
	c.r.Info().Msg("stopping custom dictionaries component")
	defer c.r.Info().Msg("custom dictionaries component stopped")
	c.t.Kill(nil)
	return c.t.Wait()
}

// load loads the dictionary with the provided index from its source.
func (c *Component) load(index int) (err error) {
	name := c.names[index]
	defer func() {
		if err != nil {
			c.metrics.errors.WithLabelValues(name).Inc()
		}
	}()
	config := c.d.Schema.GetCustomDictConfig()[name]
	in, err := os.Open(config.Source)
	if err != nil {
		return err
	}
	defer in.Close()
	d, err := parseDictionary(config, c.d.Schema.CustomDictKeyKinds(name), in)
	if err != nil {
		return err
	}

	updated := slices.Clone(*c.dictionaries.Load())
	updated[index] = d
	c.dictionaries.Store(&updated)
	c.metrics.updates.WithLabelValues(name).Inc()
	c.metrics.entries.WithLabelValues(name).Set(float64(d.size))
	c.r.Info().Str("dictionary", name).Int("entries", d.size).Msg("custom dictionary loaded")
	return nil
}

// Enrich fills the columns of the custom dictionaries for the current flow.
// buf is a scratch buffer, which is returned to be reused for the next call.
func (c *Component) Enrich(bf *schema.FlowMessage, buf []byte) []byte {
	if len(c.lookups) == 0 {
		return buf
	}
	dictionaries := *c.dictionaries.Load()
	for _, l := range c.lookups {
		d := dictionaries[l.dictionary]
		var values []schema.Value
		values, buf = d.get(bf, l.Keys, buf)
		for i, v := range values {
			column := l.Attributes[i]
			switch v.Kind {
			case schema.ValueString:
				bf.AppendString(column, v.String)
			case schema.ValueIP:
				bf.AppendIPv6(column, v.IP)
			case schema.ValueUint:
				bf.AppendUint(column, v.Uint)
			}
		}
	}
	return buf
}

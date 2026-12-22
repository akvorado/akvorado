// SPDX-FileCopyrightText: 2025 Free Mobile
// SPDX-License-Identifier: AGPL-3.0-only

package kafkainput

import (
	"context"
	"errors"
	"fmt"
	"runtime/pprof"
	"strconv"
	"strings"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/twmb/franz-go/pkg/kgo"
	"github.com/twmb/franz-go/plugin/kprom"
)

// maxPollRecords bounds the work done between two polls. A rebalance waits
// until the records of the current poll are processed. The cost is small:
// records over this limit stay buffered in the client, without new requests
// to Kafka.
const maxPollRecords = 1000

// worker represents a worker
type worker struct {
	stop func()
}

// newClient returns a new Kafka client
func (c *realComponent) newClient(i int) (*kgo.Client, error) {
	logger := c.r.With().Int("worker", i).Logger()
	logger.Info().Msg("starting new client")

	kmetrics := kprom.NewMetrics("", kprom.WithStaticLabel(prometheus.Labels{"worker": strconv.Itoa(i)}))
	kafkaOpts := append(c.kafkaOpts, kgo.WithHooks(kmetrics))

	client, err := kgo.NewClient(kafkaOpts...)
	if err != nil {
		logger.Err(err).
			Int("worker", i).
			Str("brokers", strings.Join(c.config.Brokers, ",")).
			Msg("unable to create new client")
		return nil, fmt.Errorf("unable to create Kafka client: %w", err)
	}

	c.kafkaMetrics = append(c.kafkaMetrics, kmetrics)
	c.r.RegisterMetricCollector(kmetrics)
	return client, nil
}

// startOneWorker starts a new worker.
func (c *realComponent) startOneWorker() error {
	c.workerMu.Lock()
	defer c.workerMu.Unlock()
	if c.workersStopped {
		return nil
	}

	// New consumer
	i := len(c.workers)
	client, err := c.newClient(i)
	if err != nil {
		return err
	}
	callback, shutdown := c.workerBuilder(i, c.workerRequestChan)
	consumer := c.newConsumer(i, callback)

	// Goroutine for worker
	done := make(chan bool)
	ctx, cancel := context.WithCancelCause(context.Background())
	ctx = c.t.Context(ctx)
	c.t.Go(func() error {
		logger := c.r.With().
			Int("worker", i).
			Logger()
		labels := pprof.Labels("goroutine", fmt.Sprintf("kafka-worker-%d", i))
		pprof.SetGoroutineLabels(pprof.WithLabels(context.Background(), labels))
		defer func() {
			logger.Info().Msg("stopping worker")

			// Allow a small grace time to commit uncommited work.
			ctx, cancelCommit := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancelCommit()
			if err := client.CommitMarkedOffsets(ctx); err != nil {
				logger.Err(err).Msg("cannot commit marked partition offsets")
			}
			client.CloseAllowingRebalance()

			shutdown()
			close(done)
		}()

		for {
			select {
			case <-ctx.Done():
				return nil
			default:
				fetches := client.PollRecords(ctx, maxPollRecords)
				if fetches.IsClientClosed() {
					logger.Error().Msg("client is closed")
					return errors.New("client is closed")
				}
				if err := consumer.ProcessFetches(ctx, client, fetches); err != nil {
					if errors.Is(err, context.Canceled) || errors.Is(err, ErrStopProcessing) {
						return nil
					}
					logger.Err(err).Msg("cannot process fetched messages")
					return fmt.Errorf("cannot process fetched messages: %w", err)
				}
				client.AllowRebalance()
			}
		}
	})

	c.workers = append(c.workers, worker{
		stop: func() {
			cancel(ErrStopProcessing)
			<-done
		},
	})
	c.metrics.workerIncrease.Inc()
	return nil
}

// stopOneWorker stops the last worker
func (c *realComponent) stopOneWorker() {
	c.workerMu.Lock()
	defer c.workerMu.Unlock()
	if c.workersStopped {
		return
	}
	i := len(c.workers) - 1
	worker := c.workers[i]
	worker.stop()
	c.workers = c.workers[:i]

	kmetrics := c.kafkaMetrics[i]
	c.r.UnregisterMetricCollector(kmetrics)
	c.kafkaMetrics = c.kafkaMetrics[:i]

	c.metrics.workerDecrease.Inc()
}

// onPartitionsRevoked is called when partitions are revoked. We need to commit.
func (c *realComponent) onPartitionsRevoked(ctx context.Context, client *kgo.Client, revoked map[string][]int32) {
	c.metrics.revoked.Add(float64(countPartitions(revoked)))
	if err := client.CommitMarkedOffsets(ctx); err != nil {
		c.r.Err(err).Msg("cannot commit marked offsets on partition revoked")
	}
}

// onPartitionsLost is called when the worker is removed from the group, for
// example when it does not rejoin a rebalance in time. Commits would fail.
func (c *realComponent) onPartitionsLost(_ context.Context, _ *kgo.Client, lost map[string][]int32) {
	c.metrics.lost.Add(float64(countPartitions(lost)))
}

func countPartitions(partitions map[string][]int32) int {
	count := 0
	for _, p := range partitions {
		count += len(p)
	}
	return count
}

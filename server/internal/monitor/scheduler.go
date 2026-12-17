package monitor

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"time"

	"relayservice/internal/storage"
)

const noScheduledServicesSleep = 24 * time.Hour

type schedulerFailure struct {
	mu  sync.Mutex
	err error
}

func (f *schedulerFailure) record(ctx context.Context, cancel context.CancelFunc, err error) {
	if err == nil || ctx.Err() != nil && (errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)) {
		return
	}
	f.mu.Lock()
	first := f.err == nil
	if first {
		f.err = err
	}
	f.mu.Unlock()
	if first {
		cancel()
	}
}

func (f *schedulerFailure) error() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.err
}

// runPeriodic serializes maintenance work and waits the full interval after
// each successful run. Cancellation always waits for the active call to end.
func runPeriodic(ctx context.Context, interval time.Duration, run func(context.Context) error) error {
	for {
		if ctx.Err() != nil {
			return nil
		}
		if err := run(ctx); err != nil {
			if ctx.Err() != nil && (errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)) {
				return nil
			}
			return err
		}
		timer := time.NewTimer(interval)
		select {
		case <-ctx.Done():
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
			return nil
		case <-timer.C:
		}
	}
}

// Run owns the single local scheduler. The process-level database lock is held
// by the application. Persisted queued work is claimed before network I/O.
func (e *Engine) Run(parent context.Context) error {
	e.runMu.Lock()
	if e.running {
		e.runMu.Unlock()
		return ErrConflict
	}
	e.running = true
	e.runMu.Unlock()
	defer func() { e.runMu.Lock(); e.running = false; e.runMu.Unlock() }()
	if err := e.recoverInterrupted(parent); err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	failure := &schedulerFailure{}
	reportFailure := func(err error) { failure.record(ctx, cancel, err) }
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		if err := runPeriodic(ctx, 30*time.Second, e.PruneRetention); err != nil {
			reportFailure(err)
		}
	}()
	wg.Add(1)
	go func() {
		defer wg.Done()
		if err := e.RunNetwork(ctx); err != nil {
			reportFailure(err)
		}
	}()
	for _, wake := range e.workerWake {
		wg.Add(1)
		go func(wake <-chan struct{}) {
			defer wg.Done()
			if err := e.worker(ctx, wake); err != nil {
				reportFailure(err)
			}
		}(wake)
	}
	for ctx.Err() == nil {
		delay, err := e.schedule(ctx)
		if err != nil {
			reportFailure(err)
			break
		}
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
		case <-e.scheduleWake:
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
		case <-timer.C:
		}
	}
	cancel()
	wg.Wait()
	return failure.error()
}

func (e *Engine) schedule(ctx context.Context) (time.Duration, error) {
	now := e.now()
	var nextDue time.Time
	var queued bool
	err := e.store.Update(ctx, func(tx storage.Tx) error {
		after := ""
		for {
			rows, err := tx.Scan(servicesBucket, storage.Scan{After: after, Limit: 500})
			if err != nil {
				return err
			}
			for _, row := range rows {
				var rec serviceRecord
				if err := json.Unmarshal(row.Value, &rec); err != nil {
					return err
				}
				after = row.Key
				if rec.Service.Enabled && !rec.Service.Tombstone {
					if !rec.NextDue.After(now) {
						check, err := e.enqueue(tx, rec)
						if err != nil {
							return err
						}
						queued = queued || check.Status == StatusQueued
						rec.NextDue = now.Add(time.Duration(rec.Service.IntervalSeconds) * time.Second)
						if err := tx.Put(servicesBucket, row.Key, rec); err != nil {
							return err
						}
					}
					if rec.NextDue.After(now) && (nextDue.IsZero() || rec.NextDue.Before(nextDue)) {
						nextDue = rec.NextDue
					}
				}
			}
			if len(rows) < 500 {
				break
			}
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	if queued {
		e.wakeWorkers()
	}
	if nextDue.IsZero() {
		return noScheduledServicesSleep, nil
	}
	// The writer lock and scan can consume part or all of the wait.
	return max(0, nextDue.Sub(e.now())), nil
}
func (e *Engine) recoverInterrupted(ctx context.Context) error {
	return e.store.Update(ctx, func(tx storage.Tx) error {
		after := ""
		for {
			rows, err := tx.Scan(queueBucket, storage.Scan{After: after, Limit: 500})
			if err != nil {
				return err
			}
			for _, row := range rows {
				after = row.Key
				var p pending
				if err := json.Unmarshal(row.Value, &p); err != nil {
					return err
				}
				if p.Check.Status == StatusRunning {
					p.Check.Status = StatusInterrupted
					p.Check.Class = "process_interrupted"
					p.Check.Message = "Relay 重启导致检查中断。"
					p.Check.CompletedAt = e.now()
					p.Check.DurationMS = elapsedMilliseconds(p.Check.StartedAt, p.Check.CompletedAt)
					if err := e.closePending(tx, p.Check); err != nil {
						return err
					}
				}
			}
			if len(rows) < 500 {
				break
			}
		}
		return nil
	})
}
func (e *Engine) claim(ctx context.Context) (Check, serviceRecord, bool, error) {
	var c Check
	var rec serviceRecord
	found := false
	err := e.store.Update(ctx, func(tx storage.Tx) error {
		after := ""
		for {
			rows, err := tx.Scan(queueBucket, storage.Scan{After: after, Limit: 100})
			if err != nil {
				return err
			}
			for _, row := range rows {
				after = row.Key
				var p pending
				if err := json.Unmarshal(row.Value, &p); err != nil {
					return err
				}
				if p.Check.Status != StatusQueued {
					continue
				}
				var candidate serviceRecord
				err := tx.Get(servicesBucket, p.Check.ServiceID, &candidate)
				if err != nil && !errors.Is(err, storage.ErrNotFound) {
					return err
				}
				if err != nil || candidate.Service.Tombstone || !candidate.Service.Enabled || candidate.Service.Generation != p.Check.Generation {
					p.Check.Status = StatusInterrupted
					p.Check.Class = "configuration_changed"
					p.Check.Message = "执行前配置已变更，此次检查已中断。"
					p.Check.CompletedAt = e.now()
					if err := e.closePending(tx, p.Check); err != nil {
						return err
					}
					continue
				}
				rec = candidate
				c = p.Check
				c.Status = StatusRunning
				c.StartedAt = e.now()
				if err := tx.Put(queueBucket, c.Cursor, pending{Check: c}); err != nil {
					return err
				}
				if err := tx.Put(historyBucket, historyKey(c.ServiceID, c.Cursor), c); err != nil {
					return err
				}
				if err := tx.Put(activeBucket, c.ServiceID, c); err != nil {
					return err
				}
				found = true
				return nil
			}
			if len(rows) < 100 {
				break
			}
		}
		return nil
	})
	return c, rec, found, err
}
func (e *Engine) closePending(tx storage.Tx, c Check) error {
	if err := tx.Put(historyBucket, historyKey(c.ServiceID, c.Cursor), c); err != nil {
		return err
	}
	if err := tx.Delete(queueBucket, c.Cursor); err != nil {
		return err
	}
	var active Check
	if err := tx.Get(activeBucket, c.ServiceID, &active); err != nil && !errors.Is(err, storage.ErrNotFound) {
		return err
	}
	if active.ID == c.ID {
		return tx.Delete(activeBucket, c.ServiceID)
	}
	return nil
}
func (e *Engine) worker(ctx context.Context, wake <-chan struct{}) error {
	for {
		if ctx.Err() != nil {
			return nil
		}
		c, rec, found, err := e.claim(ctx)
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
		if !found {
			select {
			case <-ctx.Done():
				return nil
			case <-wake:
			}
			continue
		}
		result := e.execute(ctx, rec)
		c.CompletedAt = e.now()
		c.DurationMS = elapsedMilliseconds(c.StartedAt, c.CompletedAt)
		c.Success = result.success
		c.Status = result.status
		c.Class = result.class
		c.Message = result.message
		c.Details = result.details
		// Cancellation is an interrupted observation, never a failure attributed to the target.
		if ctx.Err() != nil {
			c.Success = false
			c.Status = StatusInterrupted
			c.Class = "process_interrupted"
			c.Message = "Relay 关闭导致检查中断。"
		}
		finishCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		err = e.finish(finishCtx, c)
		cancel()
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
	}
}

// A missing start is an unmeasured duration, and wall-clock corrections must
// never turn an observation's elapsed time negative.
func elapsedMilliseconds(start, end time.Time) int64 {
	if start.IsZero() || end.Before(start) {
		return 0
	}
	return end.Sub(start).Milliseconds()
}
func (e *Engine) finish(ctx context.Context, c Check) error {
	return e.store.Update(ctx, func(tx storage.Tx) error {
		var p pending
		if err := tx.Get(queueBucket, c.Cursor, &p); err != nil {
			if errors.Is(err, storage.ErrNotFound) {
				return nil
			}
			return err
		}
		if p.Check.ID != c.ID {
			return ErrConflict
		}
		if err := e.closePending(tx, c); err != nil {
			return err
		}
		var rec serviceRecord
		if err := tx.Get(servicesBucket, c.ServiceID, &rec); err != nil {
			return err
		}
		// Old-generation outcomes are useful history, but never current target health.
		if rec.Service.Generation != c.Generation || rec.Service.Tombstone || !rec.Service.Enabled || c.Status == StatusInterrupted {
			return nil
		}
		var st state
		if err := tx.Get(stateBucket, c.ServiceID, &st); err != nil && !errors.Is(err, storage.ErrNotFound) {
			return err
		}
		st.Current = &c
		st.LastCheckAt = &c.CompletedAt
		if c.Success {
			st.LastSuccess = &c
			st.LastSuccessAt = &c.CompletedAt
			if st.OpenIncident {
				st.RecoveryCount++
			} else {
				st.RecoveryCount = 0
			}
			st.FailureCount = 0
			if st.OpenRestriction {
				st.RestrictionCount++
				if st.RestrictionCount >= rec.Service.RecoveryThreshold {
					recoveryCount := st.RestrictionCount
					st.OpenRestriction = false
					st.RestrictionCount = 0
					incidentID := st.RestrictionID
					st.RestrictionID = ""
					if err := e.event(tx, c, "capability_recovered", "info", recoveryCount, incidentID); err != nil {
						return err
					}
				}
			} else {
				st.RestrictionCount = 0
			}
			if st.OpenIncident && st.RecoveryCount >= rec.Service.RecoveryThreshold {
				recoveryCount := st.RecoveryCount
				st.OpenIncident = false
				st.RecoveryCount = 0
				incidentID := st.IncidentID
				st.IncidentID = ""
				if err := e.event(tx, c, "recovery", "info", recoveryCount, incidentID); err != nil {
					return err
				}
			}
		} else if c.Status == StatusUnauthorized || c.Status == StatusUnsupported {
			st.FailureCount = 0
			st.RecoveryCount = 0
			st.RestrictionCount = 0
			if !st.OpenRestriction {
				st.OpenRestriction = true
				st.RestrictionID = c.ID
				if err := e.event(tx, c, "capability_restricted", "warning", 1, c.ID); err != nil {
					return err
				}
			}
		} else {
			st.FailureCount++
			st.RecoveryCount = 0
			st.RestrictionCount = 0
			if !st.OpenIncident && st.FailureCount >= rec.Service.FailureThreshold {
				st.OpenIncident = true
				st.IncidentID = c.ID
				if err := e.event(tx, c, "failure", "warning", st.FailureCount, c.ID); err != nil {
					return err
				}
			}
		}
		return tx.Put(stateBucket, c.ServiceID, st)
	})
}
func (e *Engine) event(tx storage.Tx, c Check, kind, severity string, count int, incidentID string) error {
	n, err := tx.Next("monitor.alert")
	if err != nil {
		return err
	}
	a := Alert{Cursor: n, ID: sequenceKey(n), ServiceID: c.ServiceID, CheckID: c.ID, Generation: c.Generation, IncidentID: incidentID, Kind: kind, Severity: severity, Message: c.Message, StartedAt: c.CompletedAt, Count: count}
	if kind == "recovery" || kind == "capability_recovered" {
		a.ResolvedAt = &c.CompletedAt
	}
	return tx.Put(alertsBucket, sequenceKey(n), a)
}

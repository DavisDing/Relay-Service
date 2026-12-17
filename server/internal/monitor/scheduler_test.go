package monitor

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"relayservice/internal/storage"
)

func TestRunPeriodicWaitsForActiveMaintenanceOnCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	started := make(chan struct{})
	finished := make(chan error, 1)
	go func() {
		finished <- runPeriodic(ctx, time.Hour, func(ctx context.Context) error {
			close(started)
			<-ctx.Done()
			return ctx.Err()
		})
	}()
	<-started
	cancel()
	select {
	case err := <-finished:
		if err != nil {
			t.Fatalf("runPeriodic returned %v on cancellation", err)
		}
	case <-time.After(time.Second):
		t.Fatal("runPeriodic did not wait for the active maintenance call to stop")
	}
}

func TestSchedulerFailurePreservesFirstOperationalError(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	failure := &schedulerFailure{}
	want := errors.New("maintenance database failure")

	failure.record(ctx, cancel, want)
	failure.record(ctx, cancel, context.Canceled)
	if !errors.Is(failure.error(), want) {
		t.Fatalf("failure=%v, want first operational error %v", failure.error(), want)
	}
}

func TestScheduleWakesWorkersAtNextDueTime(t *testing.T) {
	e, _ := testEngine(t)
	ctx := context.Background()
	now := e.now()
	delay, err := e.schedule(ctx)
	if err != nil || delay != time.Minute {
		t.Fatalf("initial schedule delay=%v err=%v, want one minute", delay, err)
	}

	e.now = func() time.Time { return now.Add(time.Minute) }
	delay, err = e.schedule(ctx)
	if err != nil || delay != time.Minute {
		t.Fatalf("due schedule delay=%v err=%v, want one minute", delay, err)
	}
	for i, wake := range e.workerWake {
		if len(wake) != 1 {
			t.Fatalf("worker %d wake signals=%d, want one", i, len(wake))
		}
	}
	if _, _, found, err := e.claim(ctx); err != nil || !found {
		t.Fatalf("scheduled check found=%v err=%v", found, err)
	}
}

func TestScheduleDeductsTransactionTime(t *testing.T) {
	for _, elapsed := range []time.Duration{20 * time.Second, 65 * time.Second} {
		e, _ := testEngine(t)
		start := e.now()
		now := start
		e.now = func() time.Time {
			at := now
			now = start.Add(elapsed)
			return at
		}
		delay, err := e.schedule(context.Background())
		if err != nil || delay != max(0, time.Minute-elapsed) {
			t.Fatalf("scan took %v, wait=%v err=%v", elapsed, delay, err)
		}
	}
}

func TestClaimDoesNotReuseServiceRecordAcrossQueueEntries(t *testing.T) {
	e, _ := testEngine(t)
	ctx := context.Background()
	first := Check{ID: "check-a", Cursor: sequenceKey(1), ServiceID: "service-a", Generation: 2, Status: StatusQueued}
	second := Check{ID: "check-b", Cursor: sequenceKey(2), ServiceID: "service-b", Generation: 1, Status: StatusQueued}
	err := e.store.Update(ctx, func(tx storage.Tx) error {
		if err := tx.Put(servicesBucket, "service-a", serviceRecord{Service: Service{ID: "service-a", Enabled: true, Generation: 1}}); err != nil {
			return err
		}
		// Missing fields must decode into a fresh zero value for this candidate.
		if err := tx.Put(servicesBucket, "service-b", json.RawMessage(`{"service":{"enabled":true}}`)); err != nil {
			return err
		}
		if err := tx.Put(queueBucket, first.Cursor, pending{Check: first}); err != nil {
			return err
		}
		return tx.Put(queueBucket, second.Cursor, pending{Check: second})
	})
	if err != nil {
		t.Fatal(err)
	}

	_, _, found, err := e.claim(ctx)
	if err != nil || found {
		t.Fatalf("claim found=%v err=%v, want both stale entries interrupted", found, err)
	}
	for _, check := range []Check{first, second} {
		var got Check
		err := e.store.View(ctx, func(tx storage.Tx) error {
			return tx.Get(historyBucket, historyKey(check.ServiceID, check.Cursor), &got)
		})
		if err != nil || got.Status != StatusInterrupted {
			t.Fatalf("check %s status=%q err=%v, want interrupted", check.ID, got.Status, err)
		}
	}
}

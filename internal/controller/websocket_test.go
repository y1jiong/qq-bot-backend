package controller

import (
	"sync"
	"sync/atomic"
	"testing"
)

func TestConnectionRegistrationRejectsLateJoin(t *testing.T) {
	var r connectionRegistration
	r.close()
	if r.join(func() func() {
		t.Fatal("disconnected connection was registered")
		return nil
	}) {
		t.Fatal("join succeeded after disconnect")
	}
}

func TestConnectionRegistrationDisconnectDuringJoin(t *testing.T) {
	var r connectionRegistration
	started := make(chan struct{})
	release := make(chan struct{})
	joined := make(chan struct{})
	closed := make(chan struct{})
	var cleanups atomic.Int32
	go func() {
		defer close(joined)
		r.join(func() func() {
			close(started)
			<-release
			return func() { cleanups.Add(1) }
		})
	}()
	<-started
	go func() {
		r.close()
		close(closed)
	}()
	close(release)
	<-joined
	<-closed
	r.close()
	if got := cleanups.Load(); got != 1 {
		t.Fatalf("cleanup called %d times, want 1", got)
	}
}

func TestConnectionRegistrationConcurrentCloseAndJoin(t *testing.T) {
	for range 100 {
		var r connectionRegistration
		var joins, cleanups atomic.Int32
		var wg sync.WaitGroup
		wg.Go(func() {
			r.join(func() func() {
				joins.Add(1)
				return func() { cleanups.Add(1) }
			})
		})
		wg.Go(r.close)
		wg.Wait()
		if joins.Load() != cleanups.Load() {
			t.Fatal("disconnect leaked a concurrent registration")
		}
	}
}

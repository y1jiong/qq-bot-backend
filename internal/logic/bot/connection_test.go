package bot

import (
	"context"
	"sync"
	"testing"
)

func TestConnectionCleanupOnlyRemovesOwnRegistration(t *testing.T) {
	s := New()
	const id int64 = -101
	oldCtx, cancelOld := context.WithCancel(context.Background())
	defer cancelOld()
	newCtx, cancelNew := context.WithCancel(context.Background())
	defer cancelNew()
	leaveOld := s.JoinConnection(oldCtx, id)
	leaveNew := s.JoinConnection(newCtx, id)
	defer leaveNew()

	leaveOld()
	if got := s.LoadConnection(id); got != newCtx {
		t.Fatal("old connection cleanup removed the replacement")
	}
	leaveNew()
	if got := s.LoadConnection(id); got != nil {
		t.Fatal("current connection was not removed")
	}
	leaveOld()
	leaveNew() // cleanup must be idempotent
}

func TestConnectionRegistrationsHaveDistinctIdentity(t *testing.T) {
	s := New()
	const id int64 = -102
	ctx := context.Background()
	leaveOld := s.JoinConnection(ctx, id)
	leaveNew := s.JoinConnection(ctx, id)
	defer leaveNew()
	leaveOld()
	if s.LoadConnection(id) == nil {
		t.Fatal("registrations sharing a context must still have distinct identities")
	}
}

func TestConcurrentConnectionReplacement(t *testing.T) {
	s := New()
	const id int64 = -103
	var wg sync.WaitGroup
	for range 100 {
		wg.Go(func() {
			leave := s.JoinConnection(context.Background(), id)
			_ = s.LoadConnection(id)
			leave()
		})
	}
	wg.Wait()
	if s.LoadConnection(id) != nil {
		t.Fatal("connection registration leaked")
	}
}

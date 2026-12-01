package bot

import (
	"context"
	"sync"
)

var (
	connection = sync.Map{}
)

type connectionEntry struct {
	ctx context.Context
}

// JoinConnection returns a cleanup function scoped to this registration. An old
// connection must not remove a newer registration, even if they share a context.
func (s *sBot) JoinConnection(ctx context.Context, key int64) (leave func()) {
	entry := &connectionEntry{ctx: ctx}
	connection.Store(key, entry)
	return func() {
		connection.CompareAndDelete(key, entry)
	}
}

func (s *sBot) LoadConnection(key int64) context.Context {
	if v, ok := connection.Load(key); ok {
		return v.(*connectionEntry).ctx
	}
	return nil
}

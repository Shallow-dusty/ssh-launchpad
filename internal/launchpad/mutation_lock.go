package launchpad

import (
	"context"
	"errors"
	"sync/atomic"
)

type mutationLockKey struct{}

var processMutationActive atomic.Bool

// The lock spans the authoritative re-plan and all mutations/recovery. Helpers
// acquire it themselves; callers never hold it while waiting for elevation.
func mutationContext(ctx context.Context) (context.Context, func(), error) {
	if ctx.Value(mutationLockKey{}) != nil {
		return ctx, func() {}, nil
	}
	if !processMutationActive.CompareAndSwap(false, true) {
		return ctx, nil, errors.New("another SSH Launchpad mutation is running")
	}
	release, err := acquireMutationLock()
	if err != nil {
		processMutationActive.Store(false)
		return ctx, nil, err
	}
	return context.WithValue(ctx, mutationLockKey{}, true), func() {
		release()
		processMutationActive.Store(false)
	}, nil
}

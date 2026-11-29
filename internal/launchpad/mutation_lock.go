package launchpad

import (
	"context"
	"errors"
	"sync/atomic"
)

type mutationLockKey struct{}

var (
	processMutationActive atomic.Bool
	errMutationBusy       = errors.New("another SSH Launchpad mutation is running")
	errMutationNeedsRoot  = errors.New("system mutations require root to acquire the SSH Launchpad mutation lock")
	acquireMutationLock   = acquireSystemMutationLock
)

// The lock spans the authoritative re-plan and all mutations/recovery. Helpers
// acquire it themselves; callers never hold it while waiting for elevation.
func (e Executor) mutationContext(ctx context.Context) (context.Context, func(), error) {
	if ctx.Value(mutationLockKey{}) != nil {
		return ctx, func() {}, nil
	}
	if !processMutationActive.CompareAndSwap(false, true) {
		return ctx, nil, errMutationBusy
	}
	acquire := e.MutationLock
	if acquire == nil {
		acquire = acquireMutationLock
	}
	release, err := acquire()
	if err != nil {
		processMutationActive.Store(false)
		return ctx, nil, err
	}
	return context.WithValue(ctx, mutationLockKey{}, true), func() {
		release()
		processMutationActive.Store(false)
	}, nil
}

func mutationFailure(report Report, err error, nonInteractive bool) (Report, error) {
	switch {
	case errors.Is(err, errMutationBusy):
		report.ReasonCode = ReasonMutationBusy
		return finishReportError(report, ExitConfirmationRequired, err)
	case errors.Is(err, errMutationNeedsRoot):
		if nonInteractive {
			return humanActionReport(report, makeHumanAction(detectPlatform(), UnixSudoRequired, report.SessionID))
		}
		return finishReportError(report, ExitNeedsElevation, err)
	default:
		report.ReasonCode = ReasonExecutionFailed
		return finishReportError(report, ExitPartialFailure, err)
	}
}

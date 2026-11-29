package launchpad

import (
	"context"
	"errors"
	"testing"
)

func TestMutationLockBlocksConcurrentMutation(t *testing.T) {
	executor := Executor{}
	ctx, release, err := executor.mutationContext(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	_, nested, err := executor.mutationContext(ctx)
	if err != nil {
		t.Fatal(err)
	}
	nested()
	// A Windows mutex is thread-affine and reentrant on its owning thread.
	// Exercise a competing execution thread, not recursive OS acquisition.
	result := make(chan error, 1)
	go func() {
		unlock, err := acquireMutationLock()
		if err == nil {
			unlock()
		}
		result <- err
	}()
	if err := <-result; !errors.Is(err, errMutationBusy) {
		t.Fatalf("expected contention, got %v", err)
	}
}

func TestMutationLockFailureClassification(t *testing.T) {
	for _, tc := range []struct {
		err    error
		code   int
		reason FailureReason
	}{
		{errMutationBusy, ExitConfirmationRequired, ReasonMutationBusy},
		{errMutationNeedsRoot, ExitNeedsElevation, ReasonElevationRequired},
		{errors.New("unsafe lock fixture"), ExitPartialFailure, ReasonExecutionFailed},
	} {
		report, err := mutationFailure(Report{Stage: StageApply}, tc.err, false)
		if err == nil || report.ExitCode != tc.code || report.ReasonCode != tc.reason || report.Error != tc.err.Error() {
			t.Fatalf("misclassified %v: %+v %v", tc.err, report, err)
		}
	}
}

func TestMutationLockCanBeReacquired(t *testing.T) {
	for i := 0; i < 2; i++ {
		release, err := acquireMutationLock()
		if err != nil {
			t.Fatal(err)
		}
		release()
	}
}

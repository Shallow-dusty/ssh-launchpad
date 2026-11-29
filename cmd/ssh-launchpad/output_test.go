package main

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/Shallow-dusty/ssh-launchpad/internal/launchpad"
)

func TestReadOnlySummaryDoesNotClaimReady(t *testing.T) {
	var b bytes.Buffer
	writeSimpleCheck(&b, launchpad.Report{Success: true, Snapshot: &launchpad.Snapshot{
		SSHServer: launchpad.Capability{Installed: true}, SSHService: launchpad.ServiceState{Running: true},
	}})
	if s := b.String(); strings.Contains(s, tr("ready")) || !strings.Contains(s, tr("unverified")) || !strings.Contains(s, tr("checkComplete")) {
		t.Fatalf("misleading inventory: %q", s)
	}
}

func TestBlockedPlanHasLocalizedReasonAndNoActionHeading(t *testing.T) {
	previous := currentLanguage
	currentLanguage = langZH
	defer func() { currentLanguage = previous }()
	issue := "external AuthorizedKeysCommand in /fixture/sshd_config can grant access outside the managed key file; review with the host administrator before using this profile"
	var b bytes.Buffer
	writePlainPlan(&b, &launchpad.Plan{Blockers: []string{issue}})
	if !strings.Contains(b.String(), tr("blockedPlan")) || !strings.Contains(b.String(), tr("externalKeys", "/fixture/sshd_config")) || strings.Contains(b.String(), tr("willChange")) {
		t.Fatal(b.String())
	}
}

func TestCLIUsesReasonMetadataRatherThanErrorWords(t *testing.T) {
	previous := currentLanguage
	currentLanguage = langZH
	defer func() { currentLanguage = previous }()
	cause := errors.New("unrelated checksum and network words")
	for reason, message := range map[launchpad.FailureReason]string{
		launchpad.ReasonConfirmationRequired: tr("confirmationRequired"),
		launchpad.ReasonPlanChanged:          tr("planChanged"),
		launchpad.ReasonMutationBusy:         tr("alreadyRunning"),
		launchpad.ReasonDownloadFailed:       tr("checksumFailed"),
	} {
		err := &reportError{report: launchpad.Report{ReasonCode: reason, Error: cause.Error()}, cause: cause}
		if got := friendlyError(err); got != message {
			t.Fatalf("%s: got %q, want %q", reason, got, message)
		}
	}
	if got := friendlyError(cause); got != cause.Error() {
		t.Fatalf("untyped error was guessed from prose: %q", got)
	}
	wrapped := &reportError{report: launchpad.Report{Error: "cancelled"}, cause: context.Canceled}
	if !errors.Is(wrapped, context.Canceled) {
		t.Fatal("report wrapper lost the original error identity")
	}
}

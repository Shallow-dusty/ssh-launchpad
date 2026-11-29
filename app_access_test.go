package main

import (
	"testing"

	"github.com/Shallow-dusty/ssh-launchpad/internal/assist"
	"github.com/Shallow-dusty/ssh-launchpad/internal/launchpad"
)

func TestAccessBridgeRequiresConsentAndAnExistingReview(t *testing.T) {
	app := NewApp()
	report, err := app.RunAccessSession(DesktopJoinRequest{Token: "fixture", Selection: []string{"openssh"}})
	if err != nil || report.ReasonCode != launchpad.ReasonConfirmationRequired {
		t.Fatalf("unconfirmed review started: %+v %v", report, err)
	}
	report, err = app.RunAccessSession(DesktopJoinRequest{Token: "fixture", Confirmed: true, Selection: []string{"openssh"}})
	if err != nil || report.ReasonCode != launchpad.ReasonInvalidProfile {
		t.Fatalf("unknown review token started: %+v %v", report, err)
	}
	preview, err := app.storePrepared(assist.PreparedJoin{})
	if err != nil || preview.Token == "" {
		t.Fatalf("review capability was not generated: %v", err)
	}
	app.DiscardAccessCode(preview.Token)
	if _, ok := app.accessCodes[preview.Token]; ok {
		t.Fatal("discarding review left a live capability")
	}
}

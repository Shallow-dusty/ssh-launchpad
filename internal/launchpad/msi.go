package launchpad

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Shallow-dusty/ssh-launchpad/internal/components"
)

const (
	msiPublisherOpenSSH   = components.MicrosoftPublisher
	msiPublisherTailscale = components.TailscalePublisher
)

func isMSIAction(platform Platform, command []string, action Action) bool {
	return platform == PlatformWindows && len(command) > 0 &&
		(action.Params["artifactPath"] != "" || action.Params["provider"] == components.MSIOfficial) &&
		strings.EqualFold(filepath.Ext(command[0]), ".msi")
}

func msiSignatureCommand(path, publisher string) []string {
	return psCommand(`$ErrorActionPreference='Stop'; $s=Get-AuthenticodeSignature -LiteralPath ` + powershellLiteral(path) +
		`; if($s.Status -ne 'Valid' -or !$s.SignerCertificate){throw 'MSI Authenticode signature did not validate'}; $org=@($s.SignerCertificate.SubjectName.Decode([Security.Cryptography.X509Certificates.X500DistinguishedNameFlags]::UseNewLines) -split '\r?\n' | ForEach-Object {$_.Trim()}); if($org -cnotcontains ` +
		powershellLiteral("O="+publisher) + `){throw 'MSI signer is not the official publisher'}`)
}

func verifyStagedMSI(ctx context.Context, runner CommandRunner, file, publisher string) error {
	if publisher != msiPublisherTailscale && publisher != msiPublisherOpenSSH {
		return &artifactVerificationError{cause: errors.New("MSI requires a pinned official publisher")}
	}
	verifyCtx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	if err := runner.Run(verifyCtx, msiSignatureCommand(file, publisher), io.Discard); err != nil {
		return &artifactVerificationError{cause: fmt.Errorf("MSI Authenticode publisher verification failed: %w", err)}
	}
	return nil
}

func verifyInstaller(ctx context.Context, runner CommandRunner, platform Platform, action Action, command []string, msi bool) error {
	if msi {
		return verifyStagedMSI(ctx, runner, command[0], action.Params["msiPublisher"])
	}
	if action.Params["provider"] != components.PKGOfficial {
		return nil
	}
	if platform != PlatformMacOS || len(command) != 5 || command[0] != "/usr/sbin/installer" {
		return &artifactVerificationError{cause: errors.New("invalid pinned macOS installer invocation")}
	}
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	var details safeBuffer
	err := runner.Run(ctx, []string{"/usr/bin/env", "LC_ALL=C", "/usr/sbin/pkgutil", "--check-signature", command[2]}, &details)
	status := details.String()
	if err != nil || !strings.Contains(status, "Notarization: trusted by the Apple notary service") ||
		!strings.Contains(status, "1. "+components.TailscaleDeveloper+"\n") {
		return &artifactVerificationError{cause: errors.New("PKG notarization or pinned developer identity did not validate")}
	}
	return nil
}

func (e Executor) runWindowsMSI(ctx context.Context, runner CommandRunner, staged []string, out io.Writer) (bool, error) {
	root := os.Getenv("SystemRoot")
	if root == "" {
		root = `C:\Windows`
	}
	command := []string{filepath.Join(root, "System32", "msiexec.exe"), "/i", staged[0], "/qn", "/norestart"}
	// Planned options (e.g. OpenSSH repair features) follow the fixed install
	// arguments. The artifact path is never executed as a shell command.
	command = append(command, staged[1:]...)
	delay := e.Delay
	if delay == nil {
		delay = waitRiskDelay
	}
	for i := 0; i < 3; i++ {
		if err := ctx.Err(); err != nil {
			return false, err
		}
		attempt, cancel := context.WithTimeout(ctx, 10*time.Minute)
		err := runner.Run(attempt, command, out)
		cancel()
		if err == nil {
			return false, nil
		}
		var code interface{ ExitCode() int }
		if !errors.As(err, &code) {
			return false, err
		}
		switch code.ExitCode() {
		case 1641, 3010:
			return true, nil
		case 1618:
			if i == 2 {
				return false, fmt.Errorf("installer is still busy after three attempts (Windows Installer 1618); wait for the other installation to finish")
			}
			if err := delay(ctx, (2*time.Second)<<i); err != nil {
				return false, err
			}
		default:
			return false, err
		}
	}
	return false, errors.New("MSI retries exhausted")
}

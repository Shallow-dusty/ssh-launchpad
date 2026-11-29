package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"runtime"

	elevationprotocol "github.com/Shallow-dusty/ssh-launchpad/internal/elevation"
	"github.com/Shallow-dusty/ssh-launchpad/internal/launchpad"
)

type globalOptions struct {
	lang           language
	interactive    bool
	nonInteractive bool
	jsonOnly       bool
}

func main() {
	os.Exit(runWithTerminal(os.Args[1:]))
}

func runWithTerminal(args []string) int {
	restore := configureTerminal()
	defer restore()
	return run(args)
}

func run(args []string) int {
	if len(args) > 0 && args[0] == "__elevated-apply" {
		return runElevatedApply(args[1:])
	}
	options, args, err := parseGlobalOptions(args)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return launchpad.ExitInvalidProfile
	}
	currentLanguage = resolveLanguage(options.lang)
	// Reading a plan/catalog with an explicit language never updates the
	// user's stored preferences.
	if (options.lang == langZH || options.lang == langEN) && (len(args) == 0 || args[0] == "apply") {
		_ = persistLanguage(options.lang)
	}
	if len(args) == 0 {
		if options.nonInteractive || (!options.interactive && !isInteractiveTerminal()) {
			printUsage(os.Stderr)
			return launchpad.ExitInvalidProfile
		}
		return runWizard(options)
	}
	if args[0] == "version" || args[0] == "--version" {
		fmt.Printf("SSH Launchpad %s\n", launchpad.Version)
		return launchpad.ExitOK
	}
	if args[0] == "help" || args[0] == "--help" || args[0] == "-h" {
		printUsage(os.Stdout)
		return launchpad.ExitOK
	}
	if args[0] == "update" {
		info, err := launchpad.CheckForUpdate(context.Background())
		if err != nil {
			fmt.Fprintln(os.Stderr, friendlyError(err))
			return launchpad.ExitDownloadFailure
		}
		if options.jsonOnly {
			data, _ := json.MarshalIndent(info, "", "  ")
			fmt.Println(string(data))
		} else if info.Available {
			fmt.Printf("%s %s\n%s\n", tr("updateAvailable"), info.LatestVersion, info.URL)
		} else {
			fmt.Println(tr("upToDate"))
		}
		return launchpad.ExitOK
	}
	if args[0] == "host" || args[0] == "join" || args[0] == "revoke" || args[0] == "mcp" {
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
		defer stop()
		if args[0] == "mcp" {
			if len(args) != 1 {
				fmt.Fprintln(os.Stderr, "mcp takes no arguments")
				return launchpad.ExitInvalidProfile
			}
			if err := runMCP(ctx, os.Stdin, os.Stdout); err != nil {
				fmt.Fprintln(os.Stderr, err)
				return launchpad.ExitPartialFailure
			}
			return launchpad.ExitOK
		}
		interactive := isInteractiveTerminal() && !options.nonInteractive && !options.jsonOnly
		return runAssist(ctx, args, assistIO{in: os.Stdin, out: os.Stdout, errOut: os.Stderr, json: options.jsonOnly,
			interactive: interactive, nonInteractive: !interactive})
	}
	if args[0] == "components" {
		return runComponents(context.Background(), args[1:], options.jsonOnly, os.Stdout, os.Stderr)
	}
	if args[0] == "rollback" {
		return runRollback(args[1:], options)
	}
	stage := launchpad.Stage(args[0])
	switch stage {
	case launchpad.StageCheck, launchpad.StagePlan, launchpad.StageApply, launchpad.StageVerify:
	default:
		fmt.Fprintln(os.Stderr, tr("unknownCommand", args[0]))
		printUsage(os.Stderr)
		return launchpad.ExitInvalidProfile
	}
	return runStage(stage, args[1:], options)
}

func parseGlobalOptions(args []string) (globalOptions, []string, error) {
	options := globalOptions{lang: langAuto}
	filtered := make([]string, 0, len(args))
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--lang":
			if i+1 >= len(args) {
				return options, nil, errors.New("--lang requires auto, zh-CN, or en")
			}
			i++
			options.lang = language(args[i])
		case "--interactive":
			options.interactive = true
		case "--non-interactive":
			options.nonInteractive = true
		case "--json":
			options.jsonOnly = true
		default:
			filtered = append(filtered, args[i])
		}
	}
	if options.lang != langAuto && options.lang != langZH && options.lang != langEN {
		return options, nil, fmt.Errorf("unsupported language %q", options.lang)
	}
	if options.interactive && options.nonInteractive {
		return options, nil, errors.New("--interactive and --non-interactive cannot be used together")
	}
	return options, filtered, nil
}

func runStage(stage launchpad.Stage, args []string, options globalOptions) int {
	flags := flag.NewFlagSet(string(stage), flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	profilePath := flags.String("profile", "", tr("profileHelp"))
	outputPath := flags.String("output", "-", tr("outputHelp"))
	confirmed := flags.Bool("yes", false, tr("confirmHelp"))
	planDigest := flags.String("plan-digest", "", tr("planDigestHelp"))
	allowSelfCut := flags.Bool("allow-self-cut", false, tr("selfCutHelp"))
	scheduleRisky := flags.Bool("schedule-risky", false, tr("scheduleHelp"))
	journalDir := flags.String("journal-dir", "", tr("journalHelp"))
	externalVerify := flags.String("external-verify-target", "", tr("externalHelp"))
	waitHuman := flags.Duration("wait-human", 0, "wait for a macOS permission action")
	offlineDir := flags.String("offline-dir", "", "use a verified component cache")
	if err := flags.Parse(args); err != nil {
		fmt.Fprintln(os.Stderr, friendlyError(err))
		return launchpad.ExitInvalidProfile
	}
	profile, err := launchpad.LoadProfile(*profilePath)
	if err != nil {
		fmt.Fprintln(os.Stderr, friendlyError(err))
		return launchpad.ExitInvalidProfile
	}
	if *offlineDir != "" {
		profile.Download.OfflineDir = *offlineDir
	}
	if err := profile.Validate(); err != nil || *waitHuman < 0 || *waitHuman > launchpad.MaxHumanWait {
		if err == nil {
			err = errors.New("--wait-human must be between zero and 30 minutes")
		}
		fmt.Fprintln(os.Stderr, friendlyError(err))
		return launchpad.ExitInvalidProfile
	}
	applyOptions := launchpad.ApplyOptions{
		Confirmed:          *confirmed,
		ExpectedPlanDigest: *planDigest,
		AllowSelfCut:       *allowSelfCut,
		ScheduleRisky:      *scheduleRisky,
		AutoRollback:       profile.Safety.AutoRollback,
		JournalDir:         *journalDir,
		ExternalVerify:     *externalVerify,
		NonInteractive:     options.nonInteractive,
		WaitHuman:          *waitHuman,
	}
	interactiveApply := stage == launchpad.StageApply && *confirmed && !options.nonInteractive && !options.jsonOnly && isInteractiveTerminal()
	var report launchpad.Report
	if interactiveApply && *planDigest == "" {
		report, err = executeStage(launchpad.StagePlan, profile, launchpad.ApplyOptions{}, false)
		if err == nil && report.Plan != nil {
			plan := report.Plan
			elevate := plan.RequiresPrivilegedReview
			for _, a := range plan.Actions {
				if !plan.ReviewedWithElevation && len(plan.Blockers) == 0 && a.RequiresElevation {
					elevate = true
				}
			}
			if elevate {
				report, err = executeElevatedReport(context.Background(), profile, applyOptions, os.Stdin, os.Stderr, runtime.GOOS == "windows")
			} else if report, err = confirmDisplayedPlan(report, os.Stdin, os.Stderr); err == nil {
				applyOptions.ExpectedPlanDigest = plan.Digest
				report, err = executeStage(stage, profile, applyOptions, false)
			}
		}
	} else {
		report, err = executeStage(stage, profile, applyOptions, *outputPath != "-" && !options.jsonOnly)
		if interactiveApply && report.ExitCode == launchpad.ExitNeedsElevation {
			report, err = executeElevatedReport(context.Background(), profile, applyOptions, os.Stdin, os.Stderr, runtime.GOOS == "windows")
		}
	}
	explicitOutput := false
	flags.Visit(func(f *flag.Flag) {
		if f.Name == "output" {
			explicitOutput = true
		}
	})
	if stage == launchpad.StageCheck && !explicitOutput && !options.jsonOnly && !options.nonInteractive && isInteractiveTerminal() {
		printSimpleCheck(report)
		if err != nil {
			fmt.Fprintln(os.Stderr, friendlyError(err))
		}
		return report.ExitCode
	}
	if writeErr := writeReport(*outputPath, report); writeErr != nil {
		fmt.Fprintln(os.Stderr, friendlyError(writeErr))
		return launchpad.ExitVerificationFailed
	}
	if err != nil && *outputPath != "-" {
		fmt.Fprintln(os.Stderr, friendlyError(err))
	}
	return report.ExitCode
}

func executeStage(stage launchpad.Stage, profile launchpad.Profile, options launchpad.ApplyOptions, showEvents bool) (launchpad.Report, error) {
	return executeStageWithContext(context.Background(), stage, profile, options, showEvents)
}

func executeStageWithContext(ctx context.Context, stage launchpad.Stage, profile launchpad.Profile, options launchpad.ApplyOptions, showEvents bool) (launchpad.Report, error) {
	engine := launchpad.NewEngine(func(event launchpad.Event) {
		if showEvents {
			fmt.Fprintf(os.Stderr, "%s %s\n", glyph("*", "•"), localEvent(event))
		}
	})
	var report launchpad.Report
	var stageErr error
	switch stage {
	case launchpad.StageCheck:
		report, stageErr = engine.Check(ctx, profile)
	case launchpad.StagePlan:
		report, stageErr = engine.Plan(ctx, profile)
	case launchpad.StageApply:
		report, stageErr = engine.Apply(ctx, profile, options)
	case launchpad.StageVerify:
		report, stageErr = engine.Verify(ctx, profile)
	default:
		return launchpad.Report{}, errors.New("unsupported stage")
	}
	if stageErr != nil && report.Error != "" {
		stageErr = &reportError{report: report, cause: stageErr}
	}
	return report, stageErr
}

func runElevatedApply(args []string) int {
	requestPath, digest, err := elevationprotocol.ParseArguments(args)
	if err != nil {
		return launchpad.ExitInvalidProfile
	}
	request, err := elevationprotocol.ConsumeRequest(requestPath, digest)
	if err != nil {
		return launchpad.ExitInvalidProfile
	}
	currentLanguage = resolveLanguage(language(request.Language))
	if currentLanguage == langAuto {
		currentLanguage = langEN
	}
	var report launchpad.Report
	var runErr error
	ctx := launchpad.WithWindowsTarget(context.Background(), request.WindowsTarget)
	engine := launchpad.NewEngine(nil)
	switch request.Operation {
	case launchpad.StagePlan:
		report, runErr = elevationprotocol.Review(ctx, engine, request)
	case launchpad.StageRollback:
		report, runErr = engine.Executor.RollbackVerified(ctx, request.JournalPath, request.JournalDigest)
	case launchpad.StageRevoke:
		report, runErr = engine.Executor.Revoke(ctx, request.SessionID, *request.Revoke)
	case launchpad.StageJoin:
		report, runErr = engine.ApplySession(ctx, request.Profile, request.Options)
	default:
		report, runErr = executeStageWithContext(ctx, launchpad.StageApply, request.Profile, request.Options, false)
	}
	response := elevationprotocol.Response{Report: report}
	if runErr != nil {
		response.Error = runErr.Error()
	}
	if err := elevationprotocol.WriteResponse(request.ResponsePath, response); err != nil {
		return launchpad.ExitVerificationFailed
	}
	if runErr != nil {
		return report.ExitCode
	}
	return report.ExitCode
}

func runRollback(args []string, options globalOptions) int {
	flags := flag.NewFlagSet("rollback", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	journal := flags.String("journal", "", tr("journalHelp"))
	output := flags.String("output", "-", tr("outputHelp"))
	if err := flags.Parse(args); err != nil || *journal == "" {
		fmt.Fprintln(os.Stderr, tr("rollbackRequiresJournal"))
		return launchpad.ExitInvalidProfile
	}
	engine := launchpad.NewEngine(nil)
	report, err := engine.Executor.Rollback(context.Background(), *journal)
	if writeErr := writeReport(*output, report); writeErr != nil {
		fmt.Fprintln(os.Stderr, friendlyError(writeErr))
		return launchpad.ExitVerificationFailed
	}
	if err != nil && !options.jsonOnly {
		fmt.Fprintln(os.Stderr, friendlyError(err))
	}
	return report.ExitCode
}

func isInteractiveTerminal() bool {
	in, inErr := os.Stdin.Stat()
	out, outErr := os.Stdout.Stat()
	return inErr == nil && outErr == nil && in.Mode()&os.ModeCharDevice != 0 && out.Mode()&os.ModeCharDevice != 0 && os.Getenv("CI") == ""
}

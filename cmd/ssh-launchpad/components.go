package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"runtime"
	"strings"

	"github.com/Shallow-dusty/ssh-launchpad/internal/components"
	"github.com/Shallow-dusty/ssh-launchpad/internal/launchpad"
)

func nativeComponentPlatform() string {
	goos := runtime.GOOS
	if goos == "darwin" {
		goos = "macos"
	} else if goos == "linux" && os.Getenv("WSL_INTEROP") != "" {
		goos = "wsl"
	}
	return goos + "/" + runtime.GOARCH
}

func runComponents(ctx context.Context, args []string, jsonOnly bool, stdout, stderr io.Writer) int {
	fail := func(code int, err error) int {
		if jsonOnly {
			_ = json.NewEncoder(stdout).Encode(struct {
				SchemaVersion int    `json:"schemaVersion"`
				Success       bool   `json:"success"`
				ExitCode      int    `json:"exitCode"`
				Error         string `json:"error"`
			}{1, false, code, err.Error()})
		} else {
			fmt.Fprintln(stderr, err)
		}
		return code
	}
	if len(args) == 0 || (args[0] != "list" && args[0] != "cache") {
		return fail(launchpad.ExitInvalidProfile, errors.New("expected components list or components cache"))
	}
	flags := flag.NewFlagSet(args[0], flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	platform := flags.String("platform", nativeComponentPlatform(), "OS/architecture")
	var ids, dir *string
	if args[0] == "cache" {
		ids = flags.String("components", "", "comma-separated component IDs")
		dir = flags.String("dir", "", "offline cache directory")
	}
	if err := flags.Parse(args[1:]); err != nil || flags.NArg() != 0 {
		return fail(launchpad.ExitInvalidProfile, errors.New("invalid components arguments"))
	}
	catalog, err := components.Embedded()
	if err != nil {
		return fail(launchpad.ExitUnsupported, err)
	}
	listed, err := catalog.List(*platform)
	if err != nil {
		return fail(launchpad.ExitInvalidProfile, err)
	}
	if args[0] == "list" {
		if jsonOnly {
			if err := json.NewEncoder(stdout).Encode(components.Catalog{SchemaVersion: 1, Components: listed}); err != nil {
				return launchpad.ExitPartialFailure
			}
		} else {
			for _, item := range listed {
				var variants []string
				for _, v := range item.Variants {
					if v.Version == "" {
						variants = append(variants, v.Provider)
					} else {
						variants = append(variants, v.Provider+" "+v.Version)
					}
				}
				fmt.Fprintf(stdout, "%-14s %s (%s)\n", item.ID, item.Title, strings.Join(variants, ", "))
			}
		}
		return launchpad.ExitOK
	}
	if *ids == "" || *dir == "" {
		return fail(launchpad.ExitInvalidProfile, errors.New("components cache requires --components and --dir"))
	}
	selection := strings.Split(*ids, ",")
	for i := range selection {
		selection[i] = strings.TrimSpace(selection[i])
	}
	if err := components.ValidateSelection(selection); err != nil {
		return fail(launchpad.ExitInvalidProfile, err)
	}
	var assets []components.Artifact
	for _, id := range selection {
		variant, ok := catalog.OfficialAsset(id, *platform)
		if !ok {
			return fail(launchpad.ExitUnsupported, fmt.Errorf("%s has no downloadable catalog artifact on %s", id, *platform))
		}
		assets = append(assets, *variant.Artifact)
	}
	cache := make([]components.Acquired, 0, len(assets))
	for _, asset := range assets {
		result, err := components.Cache(ctx, asset, *dir, nil)
		if err != nil {
			return fail(launchpad.ExitDownloadFailure, err)
		}
		cache = append(cache, result)
	}
	if jsonOnly {
		err := json.NewEncoder(stdout).Encode(map[string]any{"schemaVersion": 1, "success": true, "files": cache})
		if err != nil {
			return launchpad.ExitPartialFailure
		}
	} else {
		for _, result := range cache {
			fmt.Fprintf(stdout, "Verified: %s\n", result.Path)
		}
	}
	return launchpad.ExitOK
}

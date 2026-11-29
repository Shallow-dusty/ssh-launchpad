package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"

	"github.com/Shallow-dusty/ssh-launchpad/internal/launchpad"
	"github.com/Shallow-dusty/ssh-launchpad/internal/mcp"
)

type mcpArgument struct {
	kind        string
	description string
	flag        string
	required    bool
}

type mcpTool struct {
	name        string
	description string
	argv        []string
	params      map[string]mcpArgument
}

func mcpSpecs() []mcpTool {
	text := func(description, flag string, required bool) mcpArgument {
		return mcpArgument{"string", description, flag, required}
	}
	boolean := func(description, flag string, required bool) mcpArgument {
		return mcpArgument{"boolean", description, flag, required}
	}
	session := text("Session ID returned by SSH Launchpad", "session", true)
	timeout := text("Maximum wait duration, for example 5m", "timeout", false)
	return []mcpTool{
		{"host_create", "Create a one-use assist code. Share its value only with the intended device owner.", []string{"host", "create"},
			map[string]mcpArgument{"config": text("Private controller host.json", "config", false), "privateHub": text("Private HTTPS Hub origin", "private-hub", false),
				"publicHub": text("Public HTTPS origin for ticket redemption", "public-hub", false), "expectedTailnet": text("Expected Tailnet", "expected-tailnet", false),
				"publicKeyFile": text("Controller public SSH key path", "public-key-file", false), "authKeyFile": text("Private one-use auth-key file path", "auth-key-file", false),
				"oauth": boolean("Issue an ephemeral key through the configured OAuth client", "ts-oauth", false), "ttl": text("Ticket duration", "ttl", false)}},
		{"host_wait", "Wait for the specified assist session's progress or final connection artifact.", []string{"host", "wait"},
			map[string]mcpArgument{"session": session, "timeout": timeout}},
		{"host_verify", "Check an authorized session with the pinned SSH host key and supplied controller identity.", []string{"host", "verify"},
			map[string]mcpArgument{"session": session, "timeout": timeout, "identityFile": text("Controller private identity path, never the key itself", "identity-file", true)}},
		{"host_close", "Close the ticket and optionally delete only the matched OAuth-enrolled node.", []string{"host", "close"},
			map[string]mcpArgument{"session": session, "deleteDevice": boolean("Explicitly delete the recorded OAuth device", "delete-tailscale-device", false)}},
		{"join", "Redeem the provided code after the local device owner confirms. Reports OS permission walls without prompting.", []string{"join"},
			map[string]mcpArgument{"ticket": text("Transient access code from the authorized controller", "", true), "confirmed": boolean("Device owner explicitly approved the proposed SSH changes", "yes", true),
				"hub": text("HTTPS public Hub for short code", "hub", false), "offlineDir": text("Verified offline component directory", "offline-dir", false), "waitHuman": text("Bounded OS approval wait", "wait-human", false)}},
		{"revoke", "Remove only the selected local assist session's changes after operator confirmation.", []string{"revoke"},
			map[string]mcpArgument{"session": session, "confirmed": boolean("Device owner explicitly approved removal", "yes", true), "logoutTailscale": boolean("Log out only if joined by this session", "logout-tailscale", false)}},
	}
}

func runMCP(ctx context.Context, input io.Reader, output io.Writer) error {
	specs := mcpSpecs()
	tools := make([]mcp.Tool, 0, len(specs))
	for _, spec := range specs {
		props := map[string]any{}
		required := []string{}
		for name, property := range spec.params {
			props[name] = map[string]string{"type": property.kind, "description": property.description}
			if property.required {
				required = append(required, name)
			}
		}
		tools = append(tools, mcp.Tool{Name: spec.name, Description: spec.description,
			InputSchema: map[string]any{"type": "object", "properties": props, "required": required, "additionalProperties": false}})
	}
	return mcp.Serve(ctx, input, output, launchpad.Version, tools, func(ctx context.Context, name string, raw json.RawMessage) (any, error) {
		for _, spec := range specs {
			if spec.name != name {
				continue
			}
			argv, err := mcpArgv(spec, raw)
			if err != nil {
				return nil, err
			}
			var output bytes.Buffer
			exit := runAssist(ctx, argv, assistIO{in: strings.NewReader(""), out: &output, errOut: io.Discard, json: true, nonInteractive: true})
			var result any
			if json.Unmarshal(output.Bytes(), &result) != nil {
				return map[string]int{"exitCode": exit}, mcp.ErrToolFailed
			}
			if exit != launchpad.ExitOK {
				return result, mcp.ErrToolFailed
			}
			return result, nil
		}
		return nil, errors.New("unknown tool")
	})
}

func mcpArgv(spec mcpTool, raw json.RawMessage) ([]string, error) {
	var args map[string]json.RawMessage
	if len(raw) != 0 && json.Unmarshal(raw, &args) != nil {
		return nil, errors.New("tool arguments must be an object")
	}
	for name := range args {
		if _, ok := spec.params[name]; !ok {
			return nil, errors.New("unknown tool argument")
		}
	}
	argv := append([]string(nil), spec.argv...)
	positional := ""
	for name, rule := range spec.params {
		input, given := args[name]
		if !given {
			if rule.required {
				return nil, errors.New("missing required tool argument")
			}
			continue
		}
		if rule.kind == "boolean" {
			if string(input) != "true" && string(input) != "false" {
				return nil, errors.New("invalid boolean tool argument")
			}
			if rule.required && string(input) != "true" {
				return nil, errors.New("local operator confirmation is required")
			}
			argv = append(argv, "--"+rule.flag+"="+string(input))
		} else {
			var value string
			if json.Unmarshal(input, &value) != nil || value == "" || len(value) > 4096 || strings.ContainsAny(value, "\r\n\x00") {
				return nil, errors.New("invalid string tool argument")
			}
			if rule.flag == "" {
				positional = value
			} else {
				argv = append(argv, "--"+rule.flag+"="+value)
			}
		}
	}
	if positional != "" {
		argv = append(argv, "--", positional)
	}
	return argv, nil
}

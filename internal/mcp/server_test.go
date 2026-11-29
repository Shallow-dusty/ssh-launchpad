package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"
)

func TestStdioInitializationToolsAndNotifications(t *testing.T) {
	messages := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18"}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":"list","method":"tools/list"}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"check","arguments":{"profile":"fixture"}}}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"unknown"}}`,
		`{"jsonrpc":"2.0","method":"tools/call","params":{"name":"check"}}`,
		`{"broken json`,
	}, "\n")
	calls := 0
	var result bytes.Buffer
	err := Serve(context.Background(), strings.NewReader(messages), &result, "1.2.3", []Tool{
		{Name: "check", InputSchema: map[string]any{"type": "object"}},
	}, func(_ context.Context, name string, input json.RawMessage) (any, error) {
		calls++
		if name != "check" || string(input) != `{"profile":"fixture"}` {
			t.Error("MCP forwarded wrong tool arguments")
		}
		return map[string]any{"success": true, "exitCode": 0}, nil
	})
	if err != nil || calls != 1 {
		t.Fatalf("incorrect stdio dispatch: %d %v", calls, err)
	}
	lines := strings.Split(strings.TrimSpace(result.String()), "\n")
	if len(lines) != 5 || !strings.Contains(lines[0], `"version":"1.2.3"`) || !strings.Contains(lines[0], "2025-06-18") || !strings.Contains(lines[1], `"id":"list"`) ||
		!strings.Contains(lines[2], "structuredContent") || !strings.Contains(lines[3], "-32602") || !strings.Contains(lines[4], "-32700") {
		t.Fatalf("invalid MCP protocol framing: %s", result.String())
	}
}

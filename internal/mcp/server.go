// Package mcp implements a small, newline-delimited stdio MCP server.
package mcp

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
)

type Tool struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
}

type Handler func(context.Context, string, json.RawMessage) (any, error)

type server struct {
	version string
	tools   []Tool
	handler Handler
	ready   bool
}

type request struct {
	Version string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params"`
}

type response struct {
	Version string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func Serve(ctx context.Context, reader io.Reader, writer io.Writer, version string, tools []Tool, handler Handler) error {
	scanner := bufio.NewScanner(reader)
	scanner.Buffer(make([]byte, 8192), 1<<20)
	encoder := json.NewEncoder(writer)
	s := server{version: version, tools: tools, handler: handler}
	for scanner.Scan() {
		if err := ctx.Err(); err != nil {
			return err
		}
		var req request
		if err := json.Unmarshal(scanner.Bytes(), &req); err != nil {
			if err = encoder.Encode(response{Version: "2.0", Error: &rpcError{-32700, "invalid JSON"}}); err != nil {
				return err
			}
			continue
		}
		if res := s.dispatch(ctx, req); res != nil {
			if err := encoder.Encode(res); err != nil {
				return err
			}
		}
	}
	return scanner.Err()
}

func (s *server) dispatch(ctx context.Context, req request) *response {
	reply := &response{Version: "2.0", ID: req.ID}
	fail := func(code int, message string) *response { reply.Error = &rpcError{code, message}; return reply }
	if req.Version != "2.0" || req.Method == "" || !validID(req.ID) {
		reply.ID = nil
		return fail(-32600, "invalid request")
	}
	notification := len(req.ID) == 0
	if notification {
		if req.Method == "notifications/initialized" {
			s.ready = true
		}
		return nil
	}
	switch req.Method {
	case "initialize":
		var params struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		if json.Unmarshal(req.Params, &params) != nil || params.ProtocolVersion == "" {
			return fail(-32602, "initialize requires a protocol version")
		}
		version := params.ProtocolVersion
		if version != "2024-11-05" && version != "2025-03-26" && version != "2025-06-18" && version != "2025-11-25" {
			version = "2025-11-25"
		}
		reply.Result = map[string]any{"protocolVersion": version, "capabilities": map[string]any{"tools": map[string]any{}},
			"serverInfo": map[string]string{"name": "ssh-launchpad", "version": s.version}}
	case "ping":
		reply.Result = map[string]any{}
	case "tools/list":
		if !s.ready {
			return fail(-32002, "server is not initialized")
		}
		reply.Result = map[string]any{"tools": s.tools}
	case "tools/call":
		if !s.ready {
			return fail(-32002, "server is not initialized")
		}
		var params struct {
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
		}
		if json.Unmarshal(req.Params, &params) != nil || !s.hasTool(params.Name) {
			return fail(-32602, "invalid SSH Launchpad tool request")
		}
		value, err := s.handler(ctx, params.Name, params.Arguments)
		isError := err != nil
		if err != nil && value == nil {
			value = map[string]string{"error": err.Error()}
		}
		raw, err := json.Marshal(value)
		if err != nil {
			return fail(-32603, "cannot serialize tool result")
		}
		reply.Result = map[string]any{
			"content":           []map[string]string{{"type": "text", "text": string(raw)}},
			"structuredContent": map[string]any{"result": value}, "isError": isError,
		}
	default:
		return fail(-32601, "method not found")
	}
	return reply
}

func (s *server) hasTool(name string) bool {
	for _, tool := range s.tools {
		if tool.Name == name {
			return true
		}
	}
	return false
}

func validID(raw json.RawMessage) bool {
	if len(raw) == 0 || raw[0] == '"' {
		return true
	}
	var value any
	if json.Unmarshal(raw, &value) != nil {
		return false
	}
	_, ok := value.(float64)
	return ok
}

var ErrToolFailed = errors.New("SSH Launchpad command did not complete")

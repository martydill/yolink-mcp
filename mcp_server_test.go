package main

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type stubAPI struct{}

func (stubAPI) GetDevices(context.Context) ([]Device, error) {
	return []Device{{DeviceID: "d1", Name: "Door", Type: "DoorSensor"}}, nil
}

func (stubAPI) GetDeviceStatus(_ context.Context, id string) (map[string]any, error) {
	if id != "d1" {
		return nil, ErrDeviceNotFound
	}
	return map[string]any{"state": "open"}, nil
}

func connect(t *testing.T) *mcp.ClientSession {
	t.Helper()
	ctx := context.Background()
	st, ct := mcp.NewInMemoryTransports()
	if _, err := NewMCPServer(stubAPI{}).Connect(ctx, st, nil); err != nil {
		t.Fatal(err)
	}
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test"}, nil).Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cs.Close() })
	return cs
}

func TestListTools(t *testing.T) {
	cs := connect(t)
	res, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{}
	for _, tool := range res.Tools {
		names[tool.Name] = true
		if tool.Annotations == nil || !tool.Annotations.ReadOnlyHint {
			t.Errorf("tool %s should be annotated read-only", tool.Name)
		}
	}
	if !names["enumerate_devices"] || !names["get_device_status"] {
		t.Fatalf("missing tools: %v", names)
	}
}

func TestCallTools(t *testing.T) {
	cs := connect(t)
	ctx := context.Background()

	res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "enumerate_devices"})
	if err != nil || res.IsError {
		t.Fatalf("enumerate_devices: err=%v res=%+v", err, res)
	}
	b, _ := json.Marshal(res.StructuredContent)
	if !strings.Contains(string(b), `"count":1`) {
		t.Fatalf("unexpected output: %s", b)
	}

	res, err = cs.CallTool(ctx, &mcp.CallToolParams{Name: "get_device_status", Arguments: map[string]any{"device_id": "d1"}})
	if err != nil || res.IsError {
		t.Fatalf("get_device_status: err=%v res=%+v", err, res)
	}

	res, err = cs.CallTool(ctx, &mcp.CallToolParams{Name: "get_device_status", Arguments: map[string]any{"device_id": "nope"}})
	if err != nil {
		t.Fatal(err)
	}
	if !res.IsError {
		t.Fatal("expected tool error for unknown device")
	}

	res, err = cs.CallTool(ctx, &mcp.CallToolParams{Name: "get_device_status", Arguments: map[string]any{"device_id": strings.Repeat("a", 500)}})
	if err == nil && !res.IsError {
		t.Fatal("expected error for oversized device_id")
	}
}

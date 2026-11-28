package main

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const serverName = "yolink-mcp-server"

// version is set at build time with -ldflags "-X main.version=...".
var version = "dev"

// yolinkAPI is the subset of the YoLink client used by the MCP tools.
type yolinkAPI interface {
	GetDevices(ctx context.Context) ([]Device, error)
	GetDeviceStatus(ctx context.Context, deviceID string) (map[string]any, error)
}

type enumerateDevicesInput struct{}

type enumerateDevicesOutput struct {
	Count   int      `json:"count" jsonschema:"number of devices"`
	Devices []Device `json:"devices" jsonschema:"devices in the account"`
}

type getDeviceStatusInput struct {
	DeviceID string `json:"device_id" jsonschema:"the ID of the device to get status for (from enumerate_devices)"`
}

type getDeviceStatusOutput struct {
	DeviceID string         `json:"device_id"`
	State    map[string]any `json:"state" jsonschema:"device state as reported by YoLink"`
}

// maxDeviceIDLen bounds the device_id argument; real IDs are 16 hex chars.
const maxDeviceIDLen = 128

// NewMCPServer builds an MCP server exposing YoLink tools.
func NewMCPServer(api yolinkAPI) *mcp.Server {
	server := mcp.NewServer(&mcp.Implementation{Name: serverName, Version: version}, nil)

	readOnly := &mcp.ToolAnnotations{ReadOnlyHint: true, IdempotentHint: true}

	mcp.AddTool(server, &mcp.Tool{
		Name:        "enumerate_devices",
		Description: "List all YoLink devices in the account",
		Annotations: readOnly,
	}, func(ctx context.Context, _ *mcp.CallToolRequest, _ enumerateDevicesInput) (*mcp.CallToolResult, enumerateDevicesOutput, error) {
		devices, err := api.GetDevices(ctx)
		if err != nil {
			return nil, enumerateDevicesOutput{}, fmt.Errorf("failed to enumerate devices: %w", err)
		}
		return nil, enumerateDevicesOutput{Count: len(devices), Devices: devices}, nil
	})

	mcp.AddTool(server, &mcp.Tool{
		Name:        "get_device_status",
		Description: "Get the current status of a specific YoLink device",
		Annotations: readOnly,
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in getDeviceStatusInput) (*mcp.CallToolResult, getDeviceStatusOutput, error) {
		id := strings.TrimSpace(in.DeviceID)
		if id == "" {
			return nil, getDeviceStatusOutput{}, errors.New("device_id is required")
		}
		if len(id) > maxDeviceIDLen {
			return nil, getDeviceStatusOutput{}, errors.New("device_id is too long")
		}
		state, err := api.GetDeviceStatus(ctx, id)
		if err != nil {
			return nil, getDeviceStatusOutput{}, fmt.Errorf("failed to get device status: %w", err)
		}
		return nil, getDeviceStatusOutput{DeviceID: id, State: state}, nil
	})

	return server
}

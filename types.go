package main

import "encoding/json"

// apiSuccessCode is the code the YoLink API returns for a successful call.
const apiSuccessCode = "000000"

// authResponse is the YoLink OAuth token endpoint response.
type authResponse struct {
	AccessToken string `json:"access_token"`
	TokenType   string `json:"token_type"`
	ExpiresIn   int    `json:"expires_in"`
}

// apiDevice is a device as returned by the YoLink API. It includes the
// per-device access token, which must never be exposed to MCP clients.
type apiDevice struct {
	DeviceID       string          `json:"deviceId"`
	DeviceUDID     string          `json:"deviceUDID"`
	Name           string          `json:"name"`
	Token          string          `json:"token"`
	Type           string          `json:"type"`
	ParentDeviceID json.RawMessage `json:"parentDeviceId,omitempty"`
	ModelName      string          `json:"modelName"`
	ServiceZone    string          `json:"serviceZone"`
}

// Device is the public view of a YoLink device returned to MCP clients.
// It intentionally omits the device token.
type Device struct {
	DeviceID       string `json:"deviceId" jsonschema:"unique device identifier"`
	DeviceUDID     string `json:"deviceUDID,omitempty"`
	Name           string `json:"name" jsonschema:"user-assigned device name"`
	Type           string `json:"type" jsonschema:"device type, e.g. THSensor or DoorSensor"`
	ParentDeviceID string `json:"parentDeviceId,omitempty"`
	ModelName      string `json:"modelName,omitempty"`
	ServiceZone    string `json:"serviceZone,omitempty"`
}

func (d apiDevice) public() Device {
	var parent string
	// parentDeviceId may be null, a string, or absent.
	_ = json.Unmarshal(d.ParentDeviceID, &parent)
	return Device{
		DeviceID:       d.DeviceID,
		DeviceUDID:     d.DeviceUDID,
		Name:           d.Name,
		Type:           d.Type,
		ParentDeviceID: parent,
		ModelName:      d.ModelName,
		ServiceZone:    d.ServiceZone,
	}
}

// apiResponse is the common envelope for YoLink API responses.
type apiResponse[T any] struct {
	Code   string `json:"code"`
	Time   int64  `json:"time"`
	MsgID  int64  `json:"msgid"`
	Method string `json:"method"`
	Desc   string `json:"desc"`
	Data   T      `json:"data"`
}

type deviceListData struct {
	Devices []apiDevice `json:"devices"`
}

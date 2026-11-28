package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"regexp"
	"sync"
	"time"
)

const (
	defaultAPIURL   = "https://api.yosmart.com/open/yolink/v2/api"
	defaultTokenURL = "https://api.yosmart.com/open/yolink/token"

	// maxResponseBytes caps how much of an API response is read into memory.
	maxResponseBytes = 8 << 20
	// maxErrorBodyBytes caps how much of an error body is echoed in errors/logs.
	maxErrorBodyBytes = 512
	// tokenExpiryMargin refreshes the token slightly before it actually expires.
	tokenExpiryMargin = 60 * time.Second
)

// deviceTypePattern restricts device types (which are interpolated into API
// method names) to plain identifiers.
var deviceTypePattern = regexp.MustCompile(`^[A-Za-z0-9_]+$`)

// ErrDeviceNotFound is returned when a device ID is not in the account.
var ErrDeviceNotFound = errors.New("device not found")

// Client is a YoLink cloud API client. It is safe for concurrent use.
type Client struct {
	clientID     string
	clientSecret string
	apiURL       string
	tokenURL     string
	httpClient   *http.Client
	logger       *slog.Logger

	mu          sync.Mutex
	accessToken string
	tokenExpiry time.Time
}

// NewClient returns a client using the given UAC credentials.
func NewClient(clientID, clientSecret string, logger *slog.Logger) (*Client, error) {
	if clientID == "" || clientSecret == "" {
		return nil, errors.New("client ID and client secret are required")
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &Client{
		clientID:     clientID,
		clientSecret: clientSecret,
		apiURL:       defaultAPIURL,
		tokenURL:     defaultTokenURL,
		httpClient:   &http.Client{Timeout: 30 * time.Second},
		logger:       logger,
	}, nil
}

// token returns a valid access token, authenticating if necessary.
func (c *Client) token(ctx context.Context) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.accessToken != "" && time.Now().Before(c.tokenExpiry) {
		return c.accessToken, nil
	}

	c.logger.Info("authenticating with YoLink API")

	body, err := json.Marshal(map[string]string{
		"grant_type":    "client_credentials",
		"client_id":     c.clientID,
		"client_secret": c.clientSecret,
	})
	if err != nil {
		return "", fmt.Errorf("marshal auth payload: %w", err)
	}

	var auth authResponse
	if err := c.post(ctx, c.tokenURL, "", body, &auth); err != nil {
		return "", fmt.Errorf("authenticate: %w", err)
	}
	if auth.AccessToken == "" {
		return "", errors.New("authenticate: response contained no access token")
	}

	lifetime := time.Duration(auth.ExpiresIn)*time.Second - tokenExpiryMargin
	if lifetime < 0 {
		lifetime = 0
	}
	c.accessToken = auth.AccessToken
	c.tokenExpiry = time.Now().Add(lifetime)

	c.logger.Info("authenticated with YoLink API")
	return c.accessToken, nil
}

// post sends a JSON POST request and decodes a JSON response into out.
func (c *Client) post(ctx context.Context, endpoint, bearer string, body []byte, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("create request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("request failed: %w", err)
	}
	defer resp.Body.Close()

	limited := io.LimitReader(resp.Body, maxResponseBytes)
	if resp.StatusCode != http.StatusOK {
		snippet, _ := io.ReadAll(io.LimitReader(limited, maxErrorBodyBytes))
		c.logger.Error("YoLink API request failed",
			"status", resp.StatusCode, "body", string(snippet))
		return fmt.Errorf("unexpected HTTP status %d", resp.StatusCode)
	}

	if err := json.NewDecoder(limited).Decode(out); err != nil {
		return fmt.Errorf("decode response: %w", err)
	}
	return nil
}

// call invokes a YoLink API method and decodes the response envelope.
func call[T any](ctx context.Context, c *Client, payload map[string]any) (*apiResponse[T], error) {
	tok, err := c.token(ctx)
	if err != nil {
		return nil, err
	}
	payload["time"] = time.Now().UnixMilli()

	body, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("marshal request: %w", err)
	}

	var resp apiResponse[T]
	if err := c.post(ctx, c.apiURL, tok, body, &resp); err != nil {
		return nil, err
	}
	if resp.Code != apiSuccessCode {
		return nil, fmt.Errorf("YoLink API error %s: %s", resp.Code, resp.Desc)
	}
	return &resp, nil
}

func (c *Client) listDevices(ctx context.Context) ([]apiDevice, error) {
	resp, err := call[deviceListData](ctx, c, map[string]any{"method": "Home.getDeviceList"})
	if err != nil {
		return nil, fmt.Errorf("Home.getDeviceList: %w", err)
	}
	return resp.Data.Devices, nil
}

// GetDevices returns all devices in the account (without device tokens).
func (c *Client) GetDevices(ctx context.Context) ([]Device, error) {
	devices, err := c.listDevices(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]Device, 0, len(devices))
	for _, d := range devices {
		out = append(out, d.public())
	}
	c.logger.Info("fetched device list", "count", len(out))
	return out, nil
}

// GetDeviceStatus returns the current state of the given device.
func (c *Client) GetDeviceStatus(ctx context.Context, deviceID string) (map[string]any, error) {
	devices, err := c.listDevices(ctx)
	if err != nil {
		return nil, err
	}

	var device *apiDevice
	for i := range devices {
		if devices[i].DeviceID == deviceID {
			device = &devices[i]
			break
		}
	}
	if device == nil || device.Token == "" {
		return nil, ErrDeviceNotFound
	}
	if !deviceTypePattern.MatchString(device.Type) {
		return nil, fmt.Errorf("unsupported device type %q", device.Type)
	}

	method := device.Type + ".getState"
	resp, err := call[map[string]any](ctx, c, map[string]any{
		"method":       method,
		"targetDevice": device.DeviceID,
		"token":        device.Token,
	})
	if err != nil {
		return nil, fmt.Errorf("%s: %w", method, err)
	}
	c.logger.Info("fetched device status", "device_id", deviceID)
	return resp.Data, nil
}

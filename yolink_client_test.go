package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

type fakeYoLink struct {
	authCalls atomic.Int32
	srv       *httptest.Server
}

func newFakeYoLink(t *testing.T) *fakeYoLink {
	t.Helper()
	f := &fakeYoLink{}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /token", func(w http.ResponseWriter, r *http.Request) {
		f.authCalls.Add(1)
		var body map[string]string
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body["client_id"] != "id" || body["client_secret"] != "secret" {
			http.Error(w, "bad creds", http.StatusUnauthorized)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "tok", "expires_in": 7200})
	})
	mux.HandleFunc("POST /api", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer tok" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		switch body["method"] {
		case "Home.getDeviceList":
			_, _ = io.WriteString(w, `{"code":"000000","data":{"devices":[
				{"deviceId":"d1","name":"Door","token":"secret-dev-token","type":"DoorSensor","parentDeviceId":null},
				{"deviceId":"d2","name":"Bad","token":"t2","type":"Bad.Type"}]}}`)
		case "DoorSensor.getState":
			if body["token"] != "secret-dev-token" || body["targetDevice"] != "d1" {
				_, _ = io.WriteString(w, `{"code":"000201","desc":"bad token"}`)
				return
			}
			_, _ = io.WriteString(w, `{"code":"000000","data":{"state":"closed","online":true}}`)
		default:
			_, _ = io.WriteString(w, `{"code":"999999","desc":"unknown method"}`)
		}
	})
	f.srv = httptest.NewServer(mux)
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeYoLink) client(t *testing.T, id, secret string) *Client {
	t.Helper()
	c, err := NewClient(id, secret, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	c.apiURL = f.srv.URL + "/api"
	c.tokenURL = f.srv.URL + "/token"
	return c
}

func TestNewClientRequiresCredentials(t *testing.T) {
	if _, err := NewClient("", "x", nil); err == nil {
		t.Fatal("expected error for missing client ID")
	}
}

func TestGetDevicesOmitsToken(t *testing.T) {
	f := newFakeYoLink(t)
	c := f.client(t, "id", "secret")

	devices, err := c.GetDevices(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(devices) != 2 || devices[0].DeviceID != "d1" {
		t.Fatalf("unexpected devices: %+v", devices)
	}
	b, _ := json.Marshal(devices)
	if strings.Contains(string(b), "secret-dev-token") {
		t.Fatalf("device token leaked in public output: %s", b)
	}
}

func TestTokenIsCached(t *testing.T) {
	f := newFakeYoLink(t)
	c := f.client(t, "id", "secret")
	for range 3 {
		if _, err := c.GetDevices(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	if n := f.authCalls.Load(); n != 1 {
		t.Fatalf("expected 1 auth call, got %d", n)
	}
}

func TestGetDeviceStatus(t *testing.T) {
	f := newFakeYoLink(t)
	c := f.client(t, "id", "secret")
	ctx := context.Background()

	state, err := c.GetDeviceStatus(ctx, "d1")
	if err != nil {
		t.Fatal(err)
	}
	if state["state"] != "closed" {
		t.Fatalf("unexpected state: %v", state)
	}

	if _, err := c.GetDeviceStatus(ctx, "missing"); !errors.Is(err, ErrDeviceNotFound) {
		t.Fatalf("expected ErrDeviceNotFound, got %v", err)
	}
	if _, err := c.GetDeviceStatus(ctx, "d2"); err == nil || !strings.Contains(err.Error(), "unsupported device type") {
		t.Fatalf("expected unsupported device type error, got %v", err)
	}
}

func TestAuthFailureDoesNotLeakSecret(t *testing.T) {
	f := newFakeYoLink(t)
	c := f.client(t, "id", "wrong-secret")
	_, err := c.GetDevices(context.Background())
	if err == nil {
		t.Fatal("expected auth error")
	}
	if strings.Contains(err.Error(), "wrong-secret") {
		t.Fatalf("error leaks secret: %v", err)
	}
}

package api_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"path/filepath"
	"testing"
	"time"

	"approute/internal/api"
	"approute/internal/applog"
	"approute/internal/config"
	"approute/internal/engine"
	"approute/internal/model"
)

func newTestServer(t *testing.T) (*api.Server, string, *applog.Logger) {
	t.Helper()
	dir := t.TempDir()
	log, err := applog.New(filepath.Join(dir, "daemon.log"))
	if err != nil {
		t.Fatal(err)
	}
	paths := config.Paths{
		ConfigDir:  dir,
		ConfigPath: filepath.Join(dir, "config.json"),
		StatePath:  filepath.Join(dir, "state.json"),
		LogPath:    filepath.Join(dir, "daemon.log"),
		TokenPath:  filepath.Join(dir, "token"),
	}
	svc, err := engine.NewService(paths, log, "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv, err := api.NewServer(svc, "127.0.0.1:0", paths.TokenPath, log)
	if err != nil {
		t.Fatal(err)
	}
	if err := srv.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = srv.Shutdown(ctx)
		log.Close()
	})
	tokenBytes, err := api.LoadOrCreateToken(paths.TokenPath)
	if err != nil {
		t.Fatal(err)
	}
	return srv, tokenBytes, log
}

func doRequest(t *testing.T, method, url, token string, body []byte, headers map[string]string) (*http.Response, []byte) {
	t.Helper()
	var reader io.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	}
	req, err := http.NewRequest(method, url, reader)
	if err != nil {
		t.Fatal(err)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for key, value := range headers {
		if key == "Host" {
			req.Host = value
		} else {
			req.Header.Set(key, value)
		}
	}
	client := &http.Client{
		Timeout: 5 * time.Second,
		Transport: &http.Transport{
			Proxy: nil,
		},
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp, data
}

func TestServerRejectsMissingTokenWrongHostAndOrigin(t *testing.T) {
	srv, token, _ := newTestServer(t)
	base := "http://" + srv.Addr()

	resp, _ := doRequest(t, http.MethodGet, base+"/api/status", "", nil, nil)
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("no token status=%d, want 401", resp.StatusCode)
	}

	resp, _ = doRequest(t, http.MethodGet, base+"/api/status", token, nil, map[string]string{"Host": "evil.example"})
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("wrong host status=%d, want 403", resp.StatusCode)
	}

	resp, _ = doRequest(t, http.MethodGet, base+"/api/status", token, nil, map[string]string{"Origin": "https://evil.example"})
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("wrong origin status=%d, want 403", resp.StatusCode)
	}

	resp, data := doRequest(t, http.MethodGet, base+"/api/status", token, nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("good token status=%d body=%s", resp.StatusCode, data)
	}
	var status model.Status
	if err := json.Unmarshal(data, &status); err != nil {
		t.Fatal(err)
	}
	if status.Running || status.DefaultInterface != "en9" {
		t.Fatalf("unexpected status: %+v", status)
	}
}

func TestServerConfigValidationAndRoundTrip(t *testing.T) {
	srv, token, _ := newTestServer(t)
	base := "http://" + srv.Addr()

	invalid := config.Default()
	invalid.DNS.Upstream = "not-a-dns"
	body, err := json.Marshal(invalid)
	if err != nil {
		t.Fatal(err)
	}
	resp, data := doRequest(t, http.MethodPut, base+"/api/config", token, body, nil)
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("invalid config status=%d body=%s", resp.StatusCode, data)
	}
	if !bytes.Contains(data, []byte("not-a-dns")) {
		t.Fatalf("error body should include invalid value: %s", data)
	}

	valid := config.Default()
	valid.FallbackInterface = "en0"
	valid.AutoStart = true
	valid.Rules = append(valid.Rules, model.Rule{App: "/Applications/Example.app", Interface: "en0", Enabled: true})
	body, err = json.Marshal(valid)
	if err != nil {
		t.Fatal(err)
	}
	resp, data = doRequest(t, http.MethodPut, base+"/api/config", token, body, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("valid config status=%d body=%s", resp.StatusCode, data)
	}
	var saved model.Config
	if err := json.Unmarshal(data, &saved); err != nil {
		t.Fatal(err)
	}
	if !saved.AutoStart || len(saved.Rules) != 2 {
		t.Fatalf("unexpected saved config: %+v", saved)
	}
}

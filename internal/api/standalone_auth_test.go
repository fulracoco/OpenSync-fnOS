package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/chenbin3625/OpenSync-fnOS/internal/config"
	"github.com/chenbin3625/OpenSync-fnOS/internal/fnos"
	"github.com/chenbin3625/OpenSync-fnOS/internal/store"
)

func setupStandaloneTestServer(t *testing.T) (*Server, *httptest.Server) {
	t.Helper()
	dir := t.TempDir()
	cipher, err := config.LoadOrCreateCipher(filepath.Join(dir, "master.key"))
	if err != nil {
		t.Fatalf("load cipher: %v", err)
	}
	st, err := store.Open(context.Background(), filepath.Join(dir, "state.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	srv := NewServer(false, "/app/opensync", st, cipher, fnos.NewManager(true, []string{dir}))
	srv.SetStandaloneMode(true)
	t.Cleanup(srv.Close)

	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)
	return srv, ts
}

func TestStandaloneAuthFlow(t *testing.T) {
	srv, ts := setupStandaloneTestServer(t)

	// 1. Initial status requires setup.
	resp, err := http.Get(ts.URL + "/api/v1/auth/status")
	if err != nil {
		t.Fatalf("GET auth/status: %v", err)
	}
	var statusEnv struct {
		Data struct {
			Standalone    bool   `json:"standalone"`
			Authenticated bool   `json:"authenticated"`
			NeedsSetup    bool   `json:"needs_setup"`
			Username      string `json:"username"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&statusEnv); err != nil {
		t.Fatalf("decode status: %v", err)
	}
	resp.Body.Close()
	if !statusEnv.Data.Standalone || statusEnv.Data.Authenticated || !statusEnv.Data.NeedsSetup {
		t.Fatalf("unexpected initial auth status: %+v", statusEnv.Data)
	}

	// 2. Protected API returns 401 before login, while /healthz returns 200.
	resp, err = http.Get(ts.URL + "/api/v1/system/info")
	if err != nil {
		t.Fatalf("GET system/info: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 before login, got %d", resp.StatusCode)
	}
	resp, err = http.Get(ts.URL + "/healthz")
	if err != nil {
		t.Fatalf("GET healthz: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on /healthz, got %d", resp.StatusCode)
	}

	// 3. Setup administrator password and receive session cookie.
	setupBody := []byte(`{"username":"admin","password":"strong-password-123"}`)
	resp, err = http.Post(ts.URL+"/api/v1/auth/setup", "application/json", bytes.NewReader(setupBody))
	if err != nil {
		t.Fatalf("POST auth/setup: %v", err)
	}
	cookies := resp.Cookies()
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on setup, got %d", resp.StatusCode)
	}
	if len(cookies) == 0 {
		t.Fatalf("expected session cookie after setup")
	}
	sessionCookie := cookies[0]

	// 4. Authenticated request succeeds.
	req, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/v1/system/info", nil)
	req.AddCookie(sessionCookie)
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("GET system/info authed: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 with session cookie, got %d", resp.StatusCode)
	}

	// 5. High-privilege endpoint (config export) validates standalone admin password.
	badExport := []byte(`{"passphrase":"backup-passphrase-123","admin_password":"wrong-password"}`)
	req, _ = http.NewRequest(http.MethodPost, ts.URL+"/api/v1/system/config/export", bytes.NewReader(badExport))
	req.Header.Set("Content-Type", "application/json")
	req.AddCookie(sessionCookie)
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("POST config/export bad pass: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for wrong admin password, got %d", resp.StatusCode)
	}

	goodExport := []byte(`{"passphrase":"backup-passphrase-123","admin_password":"strong-password-123"}`)
	req, _ = http.NewRequest(http.MethodPost, ts.URL+"/api/v1/system/config/export", bytes.NewReader(goodExport))
	req.Header.Set("Content-Type", "application/json")
	req.AddCookie(sessionCookie)
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("POST config/export good pass: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 for valid admin password, got %d", resp.StatusCode)
	}

	// 6. Changing password invalidates old session cookie and issues a fresh one.
	changeBody := []byte(`{"current_password":"strong-password-123","new_password":"new-strong-password-456"}`)
	req, _ = http.NewRequest(http.MethodPost, ts.URL+"/api/v1/auth/change-password", bytes.NewReader(changeBody))
	req.Header.Set("Content-Type", "application/json")
	req.AddCookie(sessionCookie)
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("POST auth/change-password: %v", err)
	}
	newCookies := resp.Cookies()
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || len(newCookies) == 0 {
		t.Fatalf("expected 200 and new cookie on change-password, got %d", resp.StatusCode)
	}

	req, _ = http.NewRequest(http.MethodGet, ts.URL+"/api/v1/system/info", nil)
	req.AddCookie(sessionCookie)
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("GET system/info old cookie: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected old cookie to be invalidated (401), got %d", resp.StatusCode)
	}

	req, _ = http.NewRequest(http.MethodGet, ts.URL+"/api/v1/system/info", nil)
	req.AddCookie(newCookies[0])
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("GET system/info new cookie: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected new cookie to succeed (200), got %d", resp.StatusCode)
	}

	// 7. BootstrapStandaloneAuth updates password when env password changes.
	if err := srv.store.BootstrapStandaloneAuth(context.Background(), "admin", "env-reset-password-789"); err != nil {
		t.Fatalf("BootstrapStandaloneAuth: %v", err)
	}
	loginBody := []byte(`{"username":"admin","password":"env-reset-password-789"}`)
	resp, err = http.Post(ts.URL+"/api/v1/auth/login", "application/json", bytes.NewReader(loginBody))
	if err != nil {
		t.Fatalf("POST auth/login: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 logging in with env-bootstrapped password, got %d", resp.StatusCode)
	}
}

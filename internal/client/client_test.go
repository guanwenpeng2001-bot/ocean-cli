package client

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/guanwenpeng2001-bot/ocean-cli/internal/config"
)

func TestDoJSONRetryReadOnlyAndPreserve64BitID(t *testing.T) {
	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := atomic.AddInt32(&calls, 1)
		if n == 1 {
			// Simulate transient QPS limit code 40100 on GET
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"code":40100,"message":"qps limit","request_id":"req_1"}`))
			return
		}
		w.WriteHeader(http.StatusOK)
		// 64-bit integer > 2^53 - 1 (9007199254740993)
		_, _ = w.Write([]byte(`{"code":0,"message":"OK","request_id":"req_2","data":{"project_id":9007199254740993}}`))
	}))
	defer srv.Close()

	c := New(srv.URL, "tok_test", 100)
	resp, err := c.DoJSON(context.Background(), http.MethodGet, "/open_api/v3.0/project/list/", map[string]any{"advertiser_id": "123"}, nil)
	if err != nil {
		t.Fatalf("DoJSON failed: %v", err)
	}
	if resp.Code != 0 || atomic.LoadInt32(&calls) != 2 {
		t.Fatalf("expected 1 retry and code=0, got calls=%d code=%d", calls, resp.Code)
	}
	dm := resp.Data.(map[string]any)
	num, ok := dm["project_id"].(json.Number)
	if !ok || num.String() != "9007199254740993" {
		t.Fatalf("64-bit integer precision lost! got %T %v", dm["project_id"], dm["project_id"])
	}
}

func TestExtractPartialFailures(t *testing.T) {
	data := map[string]any{
		"project_ids": []any{json.Number("101"), json.Number("102")},
		"errors": []any{
			map[string]any{"project_id": json.Number("103"), "error_message": "budget too low"},
		},
	}
	p := ExtractPartialFailures(data)
	if !p.HasPartialErrors || len(p.Succeeded) != 2 || len(p.Failed) != 1 {
		t.Fatalf("unexpected partial result: %+v", p)
	}
}

func TestRefreshTokenLockedSingleUseSafety(t *testing.T) {
	tmpDir := t.TempDir()
	t.Setenv("OCEAN_CLI_HOME", tmpDir)
	t.Setenv("OCEAN_CLI_TEST_FILE_SECRETS", "1")

	var refreshCalls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&refreshCalls, 1)
		_, _ = w.Write([]byte(`{"code":0,"message":"OK","request_id":"req_ref","data":{"access_token":"new_at","expires_in":86400,"refresh_token":"new_rt","refresh_token_expires_in":2592000}}`))
	}))
	defer srv.Close()

	prof := config.Profile{
		Name:                 "testprof",
		AppID:                12345,
		BaseURL:              srv.URL,
		AppSecret:            config.SecretKey("testprof", "app_secret"),
		AccessToken:          config.SecretKey("testprof", "access_token"),
		RefreshToken:         config.SecretKey("testprof", "refresh_token"),
		AccessTokenExpiresAt: time.Now().Add(-1 * time.Hour).Format(time.RFC3339), // expired
		Guardrails:           config.DefaultGuardrails(),
	}
	_ = config.SetSecret(prof.AppSecret.ID, "sec_123")
	_ = config.SetSecret(prof.AccessToken.ID, "old_at")
	_ = config.SetSecret(prof.RefreshToken.ID, "old_rt")
	if err := config.Save(&config.Config{ActiveProfile: "testprof", Profiles: []config.Profile{prof}}); err != nil {
		t.Fatal(err)
	}

	// First call refreshes via server
	tok1, _, err := RefreshTokenLocked(context.Background(), "testprof", false)
	if err != nil || tok1.AccessToken != "new_at" {
		t.Fatalf("first refresh failed: tok=%+v err=%v", tok1, err)
	}
	// Second non-forced call sees updated expiry inside lock and skips hitting server!
	tok2, _, err := RefreshTokenLocked(context.Background(), "testprof", false)
	if err != nil || tok2.AccessToken != "new_at" {
		t.Fatalf("second refresh failed: tok=%+v err=%v", tok2, err)
	}
	if atomic.LoadInt32(&refreshCalls) != 1 {
		t.Fatalf("expected exactly 1 server refresh call, got %d", refreshCalls)
	}
}

func TestFileMD5(t *testing.T) {
	tmp := filepath.Join(t.TempDir(), "sample.bin")
	if err := os.WriteFile(tmp, []byte("hello ocean"), 0o600); err != nil {
		t.Fatal(err)
	}
	sum, n, err := FileMD5(tmp)
	if err != nil || n != 11 || len(sum) != 32 {
		t.Fatalf("unexpected MD5 result: sum=%s n=%d err=%v", sum, n, err)
	}
}

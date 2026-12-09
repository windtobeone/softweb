package handler

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"softweb/internal/config"
)

func TestConfigHandler_PublicAndAdminPortalPlatforms(t *testing.T) {
	tmpDir := t.TempDir()
	cfgPath := filepath.Join(tmpDir, "config.yaml")
	cfg := config.DefaultConfig()
	cfg.ConfigPath = cfgPath

	h := NewConfigHandler(cfgPath, cfg, nil)

	// 1. Default public config returns Windows & macOS
	req := httptest.NewRequest(http.MethodGet, "/api/v1/portal/config", nil)
	rec := httptest.NewRecorder()
	h.GetPublicConfig(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}

	var resp struct {
		Code int `json:"code"`
		Data struct {
			VisiblePlatforms     []string `json:"visible_platforms"`
			DisplayVersionsLimit int      `json:"display_versions_limit"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal public config failed: %v", err)
	}
	if len(resp.Data.VisiblePlatforms) != 2 || resp.Data.VisiblePlatforms[0] != "Windows" || resp.Data.VisiblePlatforms[1] != "macOS" {
		t.Fatalf("expected [Windows macOS], got %v", resp.Data.VisiblePlatforms)
	}
	if resp.Data.DisplayVersionsLimit != 3 {
		t.Fatalf("expected default display_versions_limit=3, got %d", resp.Data.DisplayVersionsLimit)
	}

	// 2. Admin updates visible_platforms to Windows + Linux and display_versions_limit to 5, keep_versions_default to 10
	updateBody := `{"sync":{"cron":"0 2 * * *","concurrency":3,"keep_versions_default":10},"sources":{"soft360":{"enabled":true},"qq_soft":{"enabled":true},"winget":{"enabled":true},"brew_cask":{"enabled":true},"custom":{"enabled":true}},"portal":{"visible_platforms":["linux","win"],"display_versions_limit":5},"notify":{}}`
	putReq := httptest.NewRequest(http.MethodPut, "/api/v1/admin/config", bytes.NewBufferString(updateBody))
	putRec := httptest.NewRecorder()
	h.UpdateConfig(putRec, putReq)
	if putRec.Code != http.StatusOK {
		t.Fatalf("UpdateConfig failed: %d %s", putRec.Code, putRec.Body.String())
	}

	// 3. Public endpoint immediately reflects normalized [Windows, Linux]
	req2 := httptest.NewRequest(http.MethodGet, "/api/v1/portal/config", nil)
	rec2 := httptest.NewRecorder()
	h.GetPublicConfig(rec2, req2)
	if err := json.Unmarshal(rec2.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal updated public config failed: %v", err)
	}
	if len(resp.Data.VisiblePlatforms) != 2 || resp.Data.VisiblePlatforms[0] != "Windows" || resp.Data.VisiblePlatforms[1] != "Linux" {
		t.Fatalf("expected [Windows Linux], got %v", resp.Data.VisiblePlatforms)
	}
	if resp.Data.DisplayVersionsLimit != 5 {
		t.Fatalf("expected updated display_versions_limit=5, got %d", resp.Data.DisplayVersionsLimit)
	}

	// 4. Reloaded config from disk persists visible_platforms, display_versions_limit, and keep_versions_default
	reloaded, err := config.LoadConfig(cfgPath)
	if err != nil {
		t.Fatalf("LoadConfig failed: %v", err)
	}
	if len(reloaded.Portal.VisiblePlatforms) != 2 || reloaded.Portal.VisiblePlatforms[1] != "Linux" {
		t.Fatalf("expected persisted [Windows Linux], got %v", reloaded.Portal.VisiblePlatforms)
	}
	if reloaded.Portal.DisplayVersionsLimit != 5 || reloaded.Sync.KeepVersionsDefault != 10 {
		t.Fatalf("expected persisted display_versions_limit=5 & keep_versions_default=10, got %d & %d",
			reloaded.Portal.DisplayVersionsLimit, reloaded.Sync.KeepVersionsDefault)
	}
}


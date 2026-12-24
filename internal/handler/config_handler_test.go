package handler

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"softweb/internal/config"
	"softweb/internal/middleware"
)

func TestConfigHandler_PublicAndAdminPortalPlatforms(t *testing.T) {
	tmpDir := t.TempDir()
	cfgPath := filepath.Join(tmpDir, "config.yaml")
	cfg := config.DefaultConfig()
	cfg.ConfigPath = cfgPath
	cfg.Storage.RootDir = filepath.Join(tmpDir, "files")
	cfg.Storage.IncomingDir = filepath.Join(tmpDir, "incoming")
	cfg.Storage.IconsDir = filepath.Join(tmpDir, "icons")
	cfg.Storage.DBPath = filepath.Join(tmpDir, "db", "soft.db")
	cfg.Sources.Winget.CacheDir = filepath.Join(tmpDir, "cache", "winget")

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
	updateBody := `{"sync":{"cron":"0 2 * * *","concurrency":3,"keep_versions_default":10},"sources":{"soft360":{"enabled":true},"qq_soft":{"enabled":true},"winget":{"enabled":true},"brew_cask":{"enabled":true}},"portal":{"visible_platforms":["linux","win"],"display_versions_limit":5},"notify":{}}`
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

	// 5. Reject SSRF private IP in winget.api_url
	ssrfBody := `{"sync":{"cron":"0 2 * * *","concurrency":3,"keep_versions_default":3},"sources":{"winget":{"enabled":true,"api_url":"http://127.0.0.1:8080/winget.json.gz"}},"portal":{"visible_platforms":["Windows"],"display_versions_limit":3},"notify":{}}`
	ssrfReq := httptest.NewRequest(http.MethodPut, "/api/v1/admin/config", bytes.NewBufferString(ssrfBody))
	ssrfRec := httptest.NewRecorder()
	h.UpdateConfig(ssrfRec, ssrfReq)
	if ssrfRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for loopback winget.api_url, got %d: %s", ssrfRec.Code, ssrfRec.Body.String())
	}

	// 6. Accept valid public winget.api_url and brew_cask.arch_policy, persist and return via GetConfig
	validBody := `{"sync":{"cron":"0 2 * * *","concurrency":3,"keep_versions_default":3},"sources":{"winget":{"enabled":true,"api_url":"https://1.1.1.1/winget.json.gz"},"brew_cask":{"enabled":true,"arch_policy":"arm64"}},"portal":{"visible_platforms":["Windows"],"display_versions_limit":3},"notify":{}}`
	validReq := httptest.NewRequest(http.MethodPut, "/api/v1/admin/config", bytes.NewBufferString(validBody))
	validRec := httptest.NewRecorder()
	h.UpdateConfig(validRec, validReq)
	if validRec.Code != http.StatusOK {
		t.Fatalf("expected 200 for valid winget.api_url, got %d: %s", validRec.Code, validRec.Body.String())
	}

	getReq := httptest.NewRequest(http.MethodGet, "/api/v1/admin/config", nil)
	getRec := httptest.NewRecorder()
	h.GetConfig(getRec, getReq)
	if getRec.Code != http.StatusOK {
		t.Fatalf("GetConfig failed: %d", getRec.Code)
	}
	var adminResp struct {
		Data ConfigDTO `json:"data"`
	}
	if err := json.Unmarshal(getRec.Body.Bytes(), &adminResp); err != nil {
		t.Fatalf("unmarshal admin config failed: %v", err)
	}
	if adminResp.Data.Sources.Winget.APIURL != "https://1.1.1.1/winget.json.gz" {
		t.Fatalf("expected winget.api_url to round-trip, got %q", adminResp.Data.Sources.Winget.APIURL)
	}
	if adminResp.Data.Sources.BrewCask.ArchPolicy != "arm64" {
		t.Fatalf("expected brew_cask.arch_policy=arm64 to round-trip, got %q", adminResp.Data.Sources.BrewCask.ArchPolicy)
	}
}

func TestShouldCountDownload_RangeAndMethodFiltering(t *testing.T) {
	reqFull := httptest.NewRequest(http.MethodGet, "/api/v1/package/local-download?package_id=1", nil)
	if !shouldCountDownload(reqFull) {
		t.Fatalf("expected plain GET to count")
	}
	reqRange0 := httptest.NewRequest(http.MethodGet, "/api/v1/package/local-download?package_id=1", nil)
	reqRange0.Header.Set("Range", "bytes=0-1048575")
	if !shouldCountDownload(reqRange0) {
		t.Fatalf("expected Range bytes=0- to count")
	}
	reqRangeMid := httptest.NewRequest(http.MethodGet, "/api/v1/package/local-download?package_id=1", nil)
	reqRangeMid.Header.Set("Range", "bytes=1048576-2097151")
	if shouldCountDownload(reqRangeMid) {
		t.Fatalf("expected non-zero Range chunk NOT to count")
	}
	reqHead := httptest.NewRequest(http.MethodHead, "/api/v1/package/local-download?package_id=1", nil)
	if shouldCountDownload(reqHead) {
		t.Fatalf("expected HEAD request NOT to count")
	}
}

func TestAuthHandler_ChangePasswordInvalidatesAllSessions(t *testing.T) {
	tmpDir := t.TempDir()
	cfg := config.DefaultConfig()
	cfg.ConfigPath = filepath.Join(tmpDir, "config.yaml")
	cfg.Auth.AdminUser = "admin"
	cfg.Auth.AdminPass = "oldpass123"
	cfg.Auth.SessionSecret = "test-session-secret-0123456789abcdef"

	sessions := middleware.NewSessionStore(cfg)
	h := NewAuthHandler(cfg, sessions)

	otherDeviceToken := sessions.GenerateSessionToken("admin")
	if !sessions.ValidateToken(otherDeviceToken) {
		t.Fatalf("expected freshly issued token to be valid")
	}

	body := `{"old_password":"oldpass123","new_password":"newpass456"}`
	req := httptest.NewRequest(http.MethodPost, "/api/v1/admin/change-password", bytes.NewBufferString(body))
	rec := httptest.NewRecorder()
	h.ChangePassword(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("ChangePassword failed: %d %s", rec.Code, rec.Body.String())
	}

	if sessions.ValidateToken(otherDeviceToken) {
		t.Fatalf("expected old session token from another device to be invalidated immediately after password change")
	}

	newToken := sessions.GenerateSessionToken("admin")
	if !sessions.ValidateToken(newToken) {
		t.Fatalf("expected token issued after password change to be valid")
	}
}


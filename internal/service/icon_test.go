package service

import (
	"bytes"
	"context"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"softweb/internal/config"
	"softweb/internal/model"
	"softweb/internal/netutil"
)

var validSamplePNG = []byte{
	0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A,
	0x00, 0x00, 0x00, 0x0D, 0x49, 0x48, 0x44, 0x52,
	0x00, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00, 0x01,
	0x08, 0x06, 0x00, 0x00, 0x00, 0x1F, 0x15, 0xC4,
	0x89, 0x00, 0x00, 0x00, 0x0A, 0x49, 0x44, 0x41,
	0x54, 0x78, 0x9C, 0x63, 0x00, 0x01, 0x00, 0x00,
	0x05, 0x00, 0x01, 0x0D, 0x0A, 0x2D, 0xB4, 0x00,
	0x00, 0x00, 0x00, 0x49, 0x45, 0x4E, 0x44, 0xAE,
	0x42, 0x60, 0x82,
}

func makeMultipartFileHeader(t *testing.T, fieldName, fileName string, content []byte) *multipart.FileHeader {
	t.Helper()
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	part, err := writer.CreateFormFile(fieldName, fileName)
	if err != nil {
		t.Fatalf("CreateFormFile failed: %v", err)
	}
	if _, err := part.Write(content); err != nil {
		t.Fatalf("Write part failed: %v", err)
	}
	_ = writer.Close()

	req := httptest.NewRequest(http.MethodPost, "/", &body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	if err := req.ParseMultipartForm(4 << 20); err != nil {
		t.Fatalf("ParseMultipartForm failed: %v", err)
	}
	_, header, err := req.FormFile(fieldName)
	if err != nil {
		t.Fatalf("FormFile failed: %v", err)
	}
	return header
}

func TestDetectValidImageExt(t *testing.T) {
	if ext, ok := DetectValidImageExt(validSamplePNG, ".png"); !ok || ext != ".png" {
		t.Fatalf("expected valid .png, got (%q, %v)", ext, ok)
	}
	if ext, ok := DetectValidImageExt([]byte{0xFF, 0xD8, 0xFF, 0xE0, 0x00}, ""); !ok || ext != ".jpg" {
		t.Fatalf("expected valid .jpg, got (%q, %v)", ext, ok)
	}
	if ext, ok := DetectValidImageExt([]byte("RIFF\x00\x00\x00\x00WEBPxxxx"), ""); !ok || ext != ".webp" {
		t.Fatalf("expected valid .webp, got (%q, %v)", ext, ok)
	}
	if ext, ok := DetectValidImageExt([]byte{0x00, 0x00, 0x01, 0x00, 0x01, 0x00}, ""); !ok || ext != ".ico" {
		t.Fatalf("expected valid .ico, got (%q, %v)", ext, ok)
	}
	if ext, ok := DetectValidImageExt([]byte(`<svg xmlns="http://www.w3.org/2000/svg"><circle r="5"/></svg>`), ""); !ok || ext != ".svg" {
		t.Fatalf("expected valid safe .svg, got (%q, %v)", ext, ok)
	}
	if _, ok := DetectValidImageExt([]byte(`<svg><script>alert(1)</script></svg>`), ""); ok {
		t.Fatalf("expected unsafe script svg to be rejected")
	}
	if _, ok := DetectValidImageExt([]byte("<!DOCTYPE html><html><body>403 Forbidden</body></html>"), ""); ok {
		t.Fatalf("expected HTML error page to be rejected")
	}
}

func TestStorageService_SaveUploadedIconValidation(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.Storage.IconsDir = filepath.Join(t.TempDir(), "icons")
	storageSvc := NewStorageService(cfg)

	badHeader := makeMultipartFileHeader(t, "icon", "fake.png", []byte("<html>not an image</html>"))
	if _, err := storageSvc.SaveUploadedIcon(badHeader); err == nil {
		t.Fatalf("expected disguised HTML icon upload to be rejected")
	}

	goodHeader := makeMultipartFileHeader(t, "icon", "logo.png", validSamplePNG)
	urlPath, err := storageSvc.SaveUploadedIcon(goodHeader)
	if err != nil {
		t.Fatalf("expected valid PNG icon upload to succeed, got: %v", err)
	}
	if !strings.HasPrefix(urlPath, IconRoutePrefix) || !strings.HasSuffix(urlPath, ".png") {
		t.Fatalf("unexpected icon route path: %q", urlPath)
	}
	savedFile := filepath.Join(cfg.Storage.IconsDir, strings.TrimPrefix(urlPath, IconRoutePrefix))
	if _, err := os.Stat(savedFile); err != nil {
		t.Fatalf("expected icon file on disk at %s: %v", savedFile, err)
	}
}

func TestStorageService_CacheRemoteIcon_DedupAndHTMLReject(t *testing.T) {
	netutil.SetAllowPrivateForTest(t, true)
	var pngHits int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/logo.png":
			atomic.AddInt32(&pngHits, 1)
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(validSamplePNG)
		case "/blocked.png":
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte("<html><body>Hotlink denied</body></html>"))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	cfg := config.DefaultConfig()
	cfg.Storage.IconsDir = filepath.Join(t.TempDir(), "icons")
	storageSvc := NewStorageService(cfg)

	// 1. First fetch downloads & caches locally
	cached1 := storageSvc.CacheRemoteIcon(context.Background(), srv.URL+"/logo.png")
	if !strings.HasPrefix(cached1, IconRoutePrefix+"remote_") || !strings.HasSuffix(cached1, ".png") {
		t.Fatalf("expected local cached icon path, got %q", cached1)
	}
	// 2. Second fetch hits local disk cache in 0ms without another HTTP request
	cached2 := storageSvc.CacheRemoteIcon(context.Background(), srv.URL+"/logo.png")
	if cached2 != cached1 {
		t.Fatalf("expected identical cached path, got %q vs %q", cached2, cached1)
	}
	if atomic.LoadInt32(&pngHits) != 1 {
		t.Fatalf("expected exactly 1 HTTP request due to local dedup cache, got %d", pngHits)
	}

	// 3. HTML response disguised as .png is rejected cleanly
	if bad := storageSvc.CacheRemoteIcon(context.Background(), srv.URL+"/blocked.png"); bad != "" {
		t.Fatalf("expected HTML response to return empty string, got %q", bad)
	}
}

func TestIconResolver_MultiStagePipeline(t *testing.T) {
	netutil.SetAllowPrivateForTest(t, true)
	db, cleanup := setupTestDB(t)
	defer cleanup()

	var srvURL string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/qq_vscode.png", "/png/obsidian.png", "/itunes_raycast.png", "/assets/apple-touch-icon.png":
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(validSamplePNG)
		case "/metadata.json":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"obsidian":{"aliases":["obsidian-md"],"base":"svg"}}`))
		case "/itunes":
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprintf(w, `{"resultCount":1,"results":[{"trackName":"Raycast","artworkUrl512":"%s/itunes_raycast.png"}]}`, srvURL)
		case "/homepage":
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte(`<html><head><link rel="icon" sizes="32x32" href="/favicon.ico"><link rel="apple-touch-icon" sizes="180x180" href="/assets/apple-touch-icon.png"></head><body>Hi</body></html>`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	srvURL = srv.URL

	cfg := config.DefaultConfig()
	cfg.Storage.IconsDir = filepath.Join(t.TempDir(), "icons")
	storageSvc := NewStorageService(cfg)

	resolver := NewIconResolver(db, storageSvc, cfg)
	resolver.dashboardMetaURL = srv.URL + "/metadata.json"
	resolver.dashboardPNGBaseURL = srv.URL + "/png"
	resolver.itunesSearchURL = srv.URL + "/itunes"

	// Seed qq_soft catalog icon for VSCode
	_, err := db.Exec(`
		INSERT INTO tool_sync_catalog (id, name, publisher, latest_version, os, source, icon_url)
		VALUES ('qqsoft.101', 'VSCode', 'Microsoft', '1.90.0', 'Windows', 'qq_soft', ?)
	`, srv.URL+"/qq_vscode.png")
	if err != nil {
		t.Fatalf("seed catalog failed: %v", err)
	}

	// Tier 1: Winget Visual Studio Code matches QQSoft "VSCode" via alias
	res1 := resolver.ResolveAndCacheIcon(context.Background(), IconLookupInput{
		SoftwareName:     "Visual Studio Code",
		Source:           "winget",
		SourceSoftwareID: "Microsoft.VisualStudioCode",
		OS:               "Windows",
	})
	if !strings.HasPrefix(res1, IconRoutePrefix) {
		t.Fatalf("Tier 1 alias match failed, got %q", res1)
	}

	// Tier 2: dashboard-icons lookup for Obsidian
	res2 := resolver.ResolveAndCacheIcon(context.Background(), IconLookupInput{
		SoftwareName:     "Obsidian",
		Source:           "winget",
		SourceSoftwareID: "Obsidian.Obsidian",
		OS:               "Windows",
	})
	if !strings.HasPrefix(res2, IconRoutePrefix) {
		t.Fatalf("Tier 2 dashboard-icons match failed, got %q", res2)
	}

	// Tier 3: Apple iTunes lookup for macOS Raycast
	res3 := resolver.ResolveAndCacheIcon(context.Background(), IconLookupInput{
		SoftwareName:     "Raycast",
		Source:           "brew_cask",
		SourceSoftwareID: "raycast",
		OS:               "macOS",
	})
	if !strings.HasPrefix(res3, IconRoutePrefix) {
		t.Fatalf("Tier 3 iTunes match failed, got %q", res3)
	}

	// Tier 4: Homepage apple-touch-icon extraction
	res4 := resolver.ResolveAndCacheIcon(context.Background(), IconLookupInput{
		SoftwareName: "UnknownCustomTool",
		OS:           "Windows",
		Homepage:     srv.URL + "/homepage",
	})
	if !strings.HasPrefix(res4, IconRoutePrefix) {
		t.Fatalf("Tier 4 homepage icon extraction failed, got %q", res4)
	}
}

func TestSoftwareService_IconCleanupOnUpdateAndDelete(t *testing.T) {
	db, cleanup := setupTestDB(t)
	defer cleanup()

	cfg := config.DefaultConfig()
	cfg.Storage.IconsDir = filepath.Join(t.TempDir(), "icons")
	_ = os.MkdirAll(cfg.Storage.IconsDir, 0755)
	storageSvc := NewStorageService(cfg)
	softwareSvc := NewSoftwareService(db, storageSvc, cfg)

	_, _ = db.Exec(`INSERT INTO tool_category (id, name, sort, status) VALUES (1, '工具', 1, 1)`)

	sharedFile := filepath.Join(cfg.Storage.IconsDir, "shared.png")
	uniqueFile := filepath.Join(cfg.Storage.IconsDir, "unique.png")
	_ = os.WriteFile(sharedFile, validSamplePNG, 0644)
	_ = os.WriteFile(uniqueFile, validSamplePNG, 0644)

	swA, err := softwareSvc.Create(&model.Software{CategoryID: 1, Name: "AppA", Icon: IconRoutePrefix + "shared.png", Status: 1})
	if err != nil {
		t.Fatalf("create AppA failed: %v", err)
	}
	swB, err := softwareSvc.Create(&model.Software{CategoryID: 1, Name: "AppB", Icon: IconRoutePrefix + "shared.png", Status: 1})
	if err != nil {
		t.Fatalf("create AppB failed: %v", err)
	}

	// Updating AppA to unique.png must NOT delete shared.png (still referenced by AppB)
	swA.Icon = IconRoutePrefix + "unique.png"
	if err := softwareSvc.Update(swA); err != nil {
		t.Fatalf("update AppA failed: %v", err)
	}
	if _, err := os.Stat(sharedFile); err != nil {
		t.Fatalf("shared.png should remain while AppB references it")
	}

	// Deleting AppA removes unreferenced unique.png
	if err := softwareSvc.Delete(swA.ID, false); err != nil {
		t.Fatalf("delete AppA failed: %v", err)
	}
	if _, err := os.Stat(uniqueFile); !os.IsNotExist(err) {
		t.Fatalf("expected unreferenced unique.png to be deleted")
	}

	// Deleting AppB removes now-unreferenced shared.png
	if err := softwareSvc.Delete(swB.ID, false); err != nil {
		t.Fatalf("delete AppB failed: %v", err)
	}
	if _, err := os.Stat(sharedFile); !os.IsNotExist(err) {
		t.Fatalf("expected unreferenced shared.png to be deleted")
	}
}


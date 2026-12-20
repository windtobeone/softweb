package parser

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode"

	"softweb/internal/config"
	"softweb/internal/database"
	"softweb/internal/netutil"
)

// Parser 数据解析器接口
type Parser interface {
	Name() string
}

type versionCheckParams struct {
	SourceSoftwareID string
	SoftwareName     string
	Version          string
	OS               string
	Arch             string
	SHA256           string
	DownloadURL      string
	RootDir          string
	Cfg              *config.Config
}

func resolveRootDir(cfg *config.Config, explicit string) string {
	if strings.TrimSpace(explicit) != "" {
		return explicit
	}
	if cfg != nil {
		cfg.RLock()
		dir := strings.TrimSpace(cfg.Storage.RootDir)
		cfg.RUnlock()
		if dir != "" {
			return dir
		}
	}
	return "./storage/local-software-files"
}

func hasLeadingDigit(v string) bool {
	cleaned := CleanVersion(v)
	if cleaned == "" {
		return false
	}
	return unicode.IsDigit(rune(cleaned[0]))
}

func isPlaceholderVersion(v string) bool {
	lower := strings.ToLower(strings.TrimSpace(v))
	return lower == "" || lower == "latest" || lower == "最新版"
}

var (
	headClientMu    sync.Mutex
	headClientByCfg = make(map[*config.Config]*http.Client)
)

func getSharedHeadClient(cfg *config.Config) *http.Client {
	headClientMu.Lock()
	defer headClientMu.Unlock()
	if c, ok := headClientByCfg[cfg]; ok {
		return c
	}
	c := netutil.NewSafeHTTPClient(5*time.Second, config.DynamicProxyFunc(cfg))
	if len(headClientByCfg) > 16 {
		headClientByCfg = make(map[*config.Config]*http.Client)
	}
	headClientByCfg[cfg] = c
	return c
}

func remoteContentLengthMatches(cfg *config.Config, downloadURL string, expectedSize int64) bool {
	if downloadURL == "" || expectedSize <= 0 {
		return true
	}
	client := getSharedHeadClient(cfg)
	req, err := http.NewRequest(http.MethodHead, downloadURL, nil)
	if err != nil {
		return true
	}
	req.Header.Set("User-Agent", "SoftWeb-Sync/2.0")
	resp, err := client.Do(req)
	if err != nil {
		return true
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 200 && resp.StatusCode < 400 && resp.ContentLength > 0 {
		return resp.ContentLength == expectedSize
	}
	return true
}

// checkPackageUpToDate determines whether an upstream package should be skipped because
// it already exists healthy on disk, represents a version downgrade, or is an unchanged
// non-numeric placeholder version.
func checkPackageUpToDate(db *database.DB, p versionCheckParams) (bool, string) {
	if db == nil {
		return false, ""
	}

	rootDir := resolveRootDir(p.Cfg, p.RootDir)

	// Find candidate software IDs matching source_software_id or exact/case-insensitive name.
	var swID int64
	if strings.TrimSpace(p.SourceSoftwareID) != "" {
		_ = db.QueryRow(`
			SELECT id FROM tool_software
			WHERE source_software_id = ?
			   OR name = ?
			   OR LOWER(name) = LOWER(?)
			LIMIT 1
		`, p.SourceSoftwareID, p.SoftwareName, p.SoftwareName).Scan(&swID)
	}
	if swID == 0 && strings.TrimSpace(p.SoftwareName) != "" {
		cleanName := strings.TrimSpace(p.SoftwareName)
		_ = db.QueryRow(`
			SELECT id FROM tool_software
			WHERE name = ? OR LOWER(name) = LOWER(?)
			LIMIT 1
		`, p.SoftwareName, cleanName).Scan(&swID)
	}
	if swID == 0 {
		return false, ""
	}

	// Fetch existing active packages for this software.
	rows, err := db.Query(`
		SELECT version, os, arch, sha256, size_bytes, local_file_path
		FROM tool_package
		WHERE software_id = ? AND file_status = 1 AND tag_type != 3
		ORDER BY id DESC
	`, swID)
	if err != nil {
		return false, ""
	}
	defer rows.Close()

	var localMaxVer string
	expectedSHA := strings.ToLower(strings.TrimSpace(p.SHA256))
	targetArch := strings.ToLower(strings.TrimSpace(p.Arch))

	for rows.Next() {
		var ver, osVal, archVal, shaVal, filePath string
		var sizeBytes int64
		if err := rows.Scan(&ver, &osVal, &archVal, &shaVal, &sizeBytes, &filePath); err != nil {
			continue
		}

		if hasLeadingDigit(ver) && (localMaxVer == "" || CompareVersions(ver, localMaxVer) > 0) {
			localMaxVer = ver
		}

		if strings.TrimSpace(ver) != strings.TrimSpace(p.Version) {
			continue
		}

		dbArch := strings.ToLower(strings.TrimSpace(archVal))
		if targetArch != "" && dbArch != "" && dbArch != targetArch && dbArch != "all" && targetArch != "all" {
			continue
		}

		if expectedSHA != "" && expectedSHA != "no_check" {
			dbSHA := strings.ToLower(strings.TrimSpace(shaVal))
			if dbSHA != "" && dbSHA != "no_check" && dbSHA != expectedSHA {
				continue
			}
		}

		// Verify physical file exists on disk.
		normPath := filepath.FromSlash(strings.ReplaceAll(filePath, "\\", "/"))
		absPath := normPath
		if !filepath.IsAbs(absPath) {
			absPath = filepath.Join(rootDir, normPath)
		}
		fi, statErr := os.Stat(absPath)
		if statErr != nil || fi.IsDir() || fi.Size() <= 0 {
			continue
		}

		// For placeholder versions like "最新版" or "latest", verify remote Content-Length if available.
		if isPlaceholderVersion(p.Version) && p.DownloadURL != "" && !remoteContentLengthMatches(p.Cfg, p.DownloadURL, sizeBytes) {
			return false, "placeholder_size_changed"
		}

		return true, "already_exists"
	}

	// Anti-downgrade guard: do not trigger downloads for versions strictly older than localMaxVer.
	if hasLeadingDigit(p.Version) && localMaxVer != "" && CompareVersions(p.Version, localMaxVer) < 0 {
		return true, "downgrade_skipped"
	}

	return false, ""
}

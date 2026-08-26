package storage

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"softweb/internal/bus"
	"softweb/internal/config"
	"softweb/internal/database"
	"softweb/internal/parser"
	"softweb/internal/service"
)

type StorageArchiver struct {
	eb  bus.EventBus
	cfg *config.Config
	db  *database.DB
}

type Manifest struct {
	SoftwareID   string    `json:"software_id"`
	SoftwareName string    `json:"software_name"`
	Version      string    `json:"version"`
	OS           string    `json:"os"`
	Arch         string    `json:"arch"`
	SHA256       string    `json:"sha256"`
	SizeBytes    int64     `json:"size_bytes"`
	FileName     string    `json:"file_name"`
	RelativePath string    `json:"relative_path"`
	SyncTime     time.Time `json:"sync_time"`
}

func NewStorageArchiver(eb bus.EventBus, cfg *config.Config, db *database.DB) *StorageArchiver {
	sa := &StorageArchiver{
		eb:  eb,
		cfg: cfg,
		db:  db,
	}

	if eb != nil {
		eb.Subscribe(bus.EventDownloadSucceed, sa.handleDownloadSucceed)
		eb.Subscribe(bus.EventDownloadFailed, sa.handleDownloadFailed)
	}

	return sa
}

func (sa *StorageArchiver) handleDownloadFailed(ctx context.Context, event bus.Event) error {
	payload, ok := event.Payload.(*bus.DownloadFailedPayload)
	if !ok || payload == nil || payload.SoftwareID == "" {
		return nil
	}

	if sa.db != nil {
		swID := payload.SoftwareID
		version := payload.Version
		osName := payload.OS
		arch := payload.Arch

		// 若失败发生在早期抓取或分析阶段，缺失元数据，则从大盘表反查补齐
		if version == "" || osName == "" || arch == "" {
			_ = sa.db.QueryRow(`
				SELECT latest_version, os, arch 
				FROM tool_sync_catalog 
				WHERE id = ? LIMIT 1
			`, swID).Scan(&version, &osName, &arch)
		}
		if version == "" {
			version = "latest"
		}
		if osName == "" {
			if strings.HasPrefix(swID, "qqsoft.") || strings.HasPrefix(swID, "360soft.") || (!strings.HasPrefix(swID, "mac.") && strings.Contains(swID, ".")) {
				osName = "Windows"
			} else {
				osName = "macOS"
			}
		}
		if arch == "" {
			arch = "x64"
		}
		errMsg := payload.ErrorMsg
		if errMsg == "" {
			errMsg = "下载或同步处理失败"
		}
		formattedError := errMsg
		if payload.Stage != "" {
			formattedError = fmt.Sprintf("[%s] %s", payload.Stage, errMsg)
		}

		// 1. 自动写入持久化审计日志流水表 tool_sync_state
		_, err := sa.db.Exec(`
			INSERT INTO tool_sync_state (software_id, version, os, arch, sha256, status, error_message, synced_at)
			VALUES (?, ?, ?, ?, '', 'FAILED', ?, CURRENT_TIMESTAMP)
		`, swID, version, osName, arch, formattedError)
		if err != nil {
			log.Printf("[StorageArchiver] Failed to record failure into tool_sync_state for [%s]: %v", swID, err)
		}

		// 2. 同步更新 tool_sync_subscription 订阅状态表
		_, _ = sa.db.Exec(`
			UPDATE tool_sync_subscription SET
				last_sync_time = CURRENT_TIMESTAMP,
				last_sync_status = 'FAILED',
				error_msg = ?
			WHERE software_id = ?
		`, formattedError, swID)
	}

	return nil
}

func (sa *StorageArchiver) handleDownloadSucceed(ctx context.Context, event bus.Event) error {
	payload, ok := event.Payload.(*bus.DownloadSuccessPayload)
	if !ok || payload == nil {
		return fmt.Errorf("invalid DownloadSuccessPayload")
	}

	// 1. 规范化路径计算
	osFolder := strings.ToLower(service.NormalizeOS(payload.OS))
	if osFolder == "win" {
		osFolder = "windows"
	}
	softFolder := service.SanitizeFolderName(payload.SoftwareName)
	if softFolder == "" || softFolder == "software" {
		parts := strings.Split(payload.SoftwareID, ".")
		if len(parts) > 1 {
			softFolder = service.SanitizeFolderName(parts[len(parts)-1])
		}
	}

	destDir := filepath.Join(sa.cfg.Storage.RootDir, osFolder, softFolder, payload.Version)
	if err := os.MkdirAll(destDir, 0755); err != nil {
		log.Printf("[StorageArchiver] Failed to create dest dir %s: %v", destDir, err)
		return err
	}

	destFilePath := filepath.Join(destDir, payload.LocalFileName)

	// 2. 移动/重命名临时文件至正式目录
	if err := os.Rename(payload.LocalFilePath, destFilePath); err != nil {
		// 如果跨卷移动失败，则执行复制+删除
		if copyErr := copyAndRemove(payload.LocalFilePath, destFilePath); copyErr != nil {
			log.Printf("[StorageArchiver] Failed to move file to %s: %v", destFilePath, copyErr)
			return copyErr
		}
	}

	// 计算相对路径
	relPath, _ := filepath.Rel(sa.cfg.Storage.RootDir, destFilePath)
	relPath = filepath.ToSlash(relPath)
	payload.LocalFilePath = relPath

	// 3. 生成 manifest.json
	manifest := Manifest{
		SoftwareID:   payload.SoftwareID,
		SoftwareName: payload.SoftwareName,
		Version:      payload.Version,
		OS:           payload.OS,
		Arch:         payload.Arch,
		SHA256:       payload.SHA256,
		SizeBytes:    payload.SizeBytes,
		FileName:     payload.LocalFileName,
		RelativePath: relPath,
		SyncTime:     time.Now(),
	}

	manifestData, _ := json.MarshalIndent(manifest, "", "  ")
	_ = os.WriteFile(filepath.Join(destDir, "manifest.json"), manifestData, 0644)

	log.Printf("[StorageArchiver] File successfully archived to: %s", destFilePath)

	// 4. 清理旧版本 (KeepVersions 策略)
	keepCount := sa.cfg.Sync.KeepVersionsDefault
	if keepCount <= 0 {
		keepCount = 2
	}
	sa.cleanOldVersions(filepath.Join(sa.cfg.Storage.RootDir, osFolder, softFolder), keepCount)

	// 5. 记录状态到 SQLite 状态数据库
	if sa.db != nil {
		osName := payload.OS
		if osName == "" {
			osName = "Windows"
		}
		arch := payload.Arch
		if arch == "" {
			arch = "x64"
		}
		ver := payload.Version
		if ver == "" {
			ver = "latest"
		}

		_, err := sa.db.Exec(`
			INSERT INTO tool_sync_state (software_id, version, os, arch, sha256, status, error_message, synced_at)
			VALUES (?, ?, ?, ?, ?, 'SUCCESS', '', CURRENT_TIMESTAMP)
		`, payload.SoftwareID, ver, osName, arch, payload.SHA256)
		if err != nil {
			log.Printf("[StorageArchiver] Failed to record success into tool_sync_state for [%s]: %v", payload.SoftwareID, err)
		}

		_, _ = sa.db.Exec(`
			UPDATE tool_sync_subscription SET
				last_sync_time = CURRENT_TIMESTAMP,
				last_sync_status = 'SUCCESS',
				error_msg = ''
			WHERE software_id = ?
		`, payload.SoftwareID)
	}

	return nil
}

// cleanOldVersions 清理超过保留数量的老版本物理目录
func (sa *StorageArchiver) cleanOldVersions(appDir string, keepCount int) {
	entries, err := os.ReadDir(appDir)
	if err != nil || len(entries) <= keepCount {
		return
	}

	var versionDirs []string
	for _, entry := range entries {
		if entry.IsDir() {
			versionDirs = append(versionDirs, entry.Name())
		}
	}

	if len(versionDirs) <= keepCount {
		return
	}

	// 按照 SemVer 从大到小排序 (最新版本排在前面)
	sort.Slice(versionDirs, func(i, j int) bool {
		return parser.CompareVersions(versionDirs[i], versionDirs[j]) > 0
	})

	// 清理超出 keepCount 的老版本目录
	for i := keepCount; i < len(versionDirs); i++ {
		oldDir := filepath.Join(appDir, versionDirs[i])
		log.Printf("[StorageArchiver] Retention cleanup: removing old version directory: %s", oldDir)
		_ = os.RemoveAll(oldDir)
	}
}

func copyAndRemove(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()

	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	defer out.Close()

	if _, err = out.ReadFrom(in); err != nil {
		return err
	}

	_ = in.Close()
	_ = os.Remove(src)
	return nil
}

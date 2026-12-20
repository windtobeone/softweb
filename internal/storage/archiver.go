package storage

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"

	"softweb/internal/bus"
	"softweb/internal/config"
	"softweb/internal/database"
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

		// 若失败发生在早期抓取或分析阶段，缺失元数据，则从大盘表反查补齐（tool_sync_catalog 无 arch 列）
		if version == "" || osName == "" {
			var dbVer, dbOS string
			if err := sa.db.QueryRow(`
				SELECT COALESCE(latest_version, ''), COALESCE(os, '')
				FROM tool_sync_catalog
				WHERE id = ? LIMIT 1
			`, swID).Scan(&dbVer, &dbOS); err == nil {
				if version == "" {
					version = dbVer
				}
				if osName == "" {
					osName = dbOS
				}
			}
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
	if !ok || payload == nil || payload.LocalFilePath == "" {
		return nil
	}

	// 1. 规范化路径计算（严格清洗版本与文件名，防止路径穿越）
	if !config.IsPathWithinBase(payload.LocalFilePath, sa.cfg.Storage.IncomingDir) &&
		!config.IsPathWithinBase(payload.LocalFilePath, sa.cfg.Storage.RootDir) {
		return fmt.Errorf("安全限制：待归档源文件路径越出允许目录边界")
	}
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

	safeVer := config.SanitizePathSegment(payload.Version, "latest")
	safeFileName := config.SanitizePathSegment(filepath.Base(strings.ReplaceAll(payload.LocalFileName, "\\", "/")), "installer.bin")

	destDir := filepath.Join(sa.cfg.Storage.RootDir, osFolder, softFolder, safeVer)
	destFilePath := filepath.Join(destDir, safeFileName)
	if !config.IsPathWithinBase(destFilePath, sa.cfg.Storage.RootDir) {
		return fmt.Errorf("安全限制：目标归档路径越出存储根目录边界")
	}
	if err := os.MkdirAll(destDir, 0755); err != nil {
		log.Printf("[StorageArchiver] Failed to create dest dir %s: %v", destDir, err)
		return err
	}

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

	// 4. 历史版本淘汰统一由 SoftwareService.PruneSupersededPackages 在入库后协同磁盘与数据库清理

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

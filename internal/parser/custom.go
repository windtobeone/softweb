package parser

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
	"softweb/internal/downloader"
	"softweb/internal/model"
)

type CustomParser struct {
	eb  bus.EventBus
	db  *database.DB
	cfg *config.Config
}

func NewCustomParser(eb bus.EventBus, db *database.DB, cfgs ...*config.Config) *CustomParser {
	var cfg *config.Config
	if len(cfgs) > 0 {
		cfg = cfgs[0]
	}
	p := &CustomParser{
		eb:  eb,
		db:  db,
		cfg: cfg,
	}

	if eb != nil {
		eb.Subscribe(bus.EventRawMetaReady, p.handleRawMetaReady)
	}

	return p
}

func (p *CustomParser) Name() string {
	return "custom_parser"
}

func (p *CustomParser) handleRawMetaReady(ctx context.Context, event bus.Event) error {
	payload, ok := event.Payload.(*bus.RawMetaPayload)
	if !ok || payload == nil || payload.Source != "custom" {
		return nil
	}

	task, err := p.ParseCustomMeta(payload)
	if err != nil {
		log.Printf("[CustomParser] Failed to parse custom meta for [%s]: %v", payload.SoftwareID, err)
		p.eb.Publish(ctx, bus.NewEvent(bus.EventDownloadFailed, &bus.DownloadFailedPayload{
			BatchID:      payload.BatchID,
			SoftwareID:   payload.SoftwareID,
			SoftwareName: payload.SoftwareName,
			Stage:        "parse",
			ErrorMsg:     err.Error(),
			FailedAt:     time.Now(),
		}))
		return err
	}

	// 幂等性判断：如果数据库已存在该版本且物理文件真实存在
	if p.isAlreadyDownloaded(task.SoftwareName, task.Version, task.Arch) {
		log.Printf("[CustomParser] Idempotency: [%s %s %s] already exists on disk and in database, skipping download.",
			task.SoftwareName, task.Version, task.Arch)
		downloader.GlobalProgress.Update(task.SoftwareID, &downloader.TaskProgress{
			SoftwareID:   task.SoftwareID,
			SoftwareName: task.SoftwareName,
			Stage:        "success",
			Percent:      100,
		})
		return nil
	}

	// 🛡️ 核心修复：如果在解析后准备派发前已被用户取消，直接丢弃
	if downloader.IsTaskCanceled(task.SoftwareID) {
		log.Printf("[CustomParser] 🛑 软件 [%s] 已被用户取消，跳过派发下载任务", task.SoftwareID)
		downloader.GlobalProgress.Clear(task.SoftwareID)
		return nil
	}

	p.eb.Publish(ctx, bus.NewEvent(bus.EventDownloadTaskReady, task))
	return nil
}

func (p *CustomParser) ParseCustomMeta(raw *bus.RawMetaPayload) (*bus.DownloadTaskPayload, error) {
	var meta model.CustomAppMeta
	if err := json.Unmarshal(raw.RawBytes, &meta); err != nil {
		return nil, fmt.Errorf("invalid custom meta json: %w", err)
	}

	if meta.DownloadURL == "" {
		return nil, fmt.Errorf("custom app [%s] has empty download url", meta.AppName)
	}

	arch := meta.Arch
	if arch == "" {
		arch = "x64"
	}
	osName := meta.OS
	if osName == "" {
		osName = "Windows"
	}

	return &bus.DownloadTaskPayload{
		BatchID:      raw.BatchID,
		TaskID:       fmt.Sprintf("%s-%s-%s-%d", meta.AppID, meta.Version, arch, time.Now().UnixNano()),
		SoftwareID:   meta.AppID,
		SoftwareName: meta.AppName,
		Version:      meta.Version,
		OS:           osName,
		Arch:         arch,
		Source:       "custom",
		DownloadURL:  meta.DownloadURL,
		SHA256:       strings.ToLower(meta.SHA256),
		Changelog:    meta.Description,
		KeepVersions: 2,
	}, nil
}

func (p *CustomParser) isAlreadyDownloaded(softwareName, version, arch string) bool {
	if p.db == nil {
		return false
	}

	var localFilePath string
	var fileStatus int
	err := p.db.QueryRow(`
		SELECT p.local_file_path, p.file_status FROM tool_package p
		JOIN tool_software s ON p.software_id = s.id
		WHERE s.name = ? AND p.version = ? AND p.file_status = 1
		LIMIT 1
	`, softwareName, version).Scan(&localFilePath, &fileStatus)

	if err != nil || fileStatus != 1 || localFilePath == "" {
		return false
	}

	absPath := localFilePath
	if !filepath.IsAbs(absPath) {
		absPath = filepath.Join(resolveRootDir(p.cfg, ""), localFilePath)
	}
	fi, err := os.Stat(absPath)
	return err == nil && !fi.IsDir() && fi.Size() > 0
}

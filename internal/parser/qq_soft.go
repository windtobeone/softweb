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
	"softweb/internal/database"
	"softweb/internal/downloader"
)

type QQSoftMetaPayload struct {
	ID          string `json:"id"`
	PureID      string `json:"pure_id"`
	Name        string `json:"name"`
	Version     string `json:"version"`
	DownloadURL string `json:"download_url"`
	IconURL     string `json:"icon_url"`
	Desc        string `json:"desc"`
}

type QQSoftParser struct {
	eb bus.EventBus
	db *database.DB
}

func NewQQSoftParser(eb bus.EventBus, db *database.DB) *QQSoftParser {
	p := &QQSoftParser{
		eb: eb,
		db: db,
	}

	if eb != nil {
		eb.Subscribe(bus.EventRawMetaReady, p.handleRawMetaReady)
	}

	return p
}

func (p *QQSoftParser) Name() string {
	return "qq_soft_parser"
}

func (p *QQSoftParser) handleRawMetaReady(ctx context.Context, event bus.Event) error {
	payload, ok := event.Payload.(*bus.RawMetaPayload)
	if !ok || payload == nil || payload.Source != "qq_soft" {
		return nil
	}

	task, err := p.ParseQQSoftMeta(payload)
	if err != nil {
		log.Printf("[QQSoftParser] Failed to parse QQSoft meta for [%s]: %v", payload.SoftwareID, err)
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

	// 幂等性判断：如果数据库已存在该版本且物理文件真实存在，更新内存进度并跳过下载
	if p.isAlreadyDownloaded(task.SoftwareName, task.Version, task.Arch) {
		log.Printf("[QQSoftParser] Idempotency: [%s %s %s] already exists on disk and in database, skipping download.",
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
		log.Printf("[QQSoftParser] 🛑 软件 [%s] 已被用户取消，跳过派发下载任务", task.SoftwareID)
		downloader.GlobalProgress.Clear(task.SoftwareID)
		return nil
	}

	p.eb.Publish(ctx, bus.NewEvent(bus.EventDownloadTaskReady, task))
	return nil
}

func (p *QQSoftParser) ParseQQSoftMeta(raw *bus.RawMetaPayload) (*bus.DownloadTaskPayload, error) {
	var meta QQSoftMetaPayload
	if err := json.Unmarshal(raw.RawBytes, &meta); err != nil {
		return nil, fmt.Errorf("invalid qqsoft meta json: %w", err)
	}

	if meta.DownloadURL == "" {
		return nil, fmt.Errorf("qqsoft app [%s] has empty download url", meta.Name)
	}

	version := meta.Version
	if version == "" {
		version = raw.MetaVersion
	}
	if version == "" {
		version = "latest"
	}

	swName := strings.TrimSpace(meta.Name)
	if swName == "" {
		swName = strings.TrimSpace(raw.SoftwareName)
	}
	if swName == "" {
		swName = "QQ软件 " + strings.TrimPrefix(meta.ID, "qqsoft.")
	}

	// 查找分类
	catID, catName := p.findBestCategory(swName)

	task := &bus.DownloadTaskPayload{
		BatchID:      raw.BatchID,
		TaskID:       fmt.Sprintf("%s-%s-%d", meta.ID, version, time.Now().UnixNano()),
		SoftwareID:   meta.ID,
		SoftwareName: swName,
		CategoryID:   catID,
		CategoryName: catName,
		Version:      version,
		OS:           "windows",
		Arch:         "x64",
		Source:       "qq_soft",
		DownloadURL:  meta.DownloadURL,
		SHA256:       "", // 腾讯直链无预计算哈希，下载完成后流式计算并写入
		IconURL:      meta.IconURL,
		Changelog:    meta.Desc,
		KeepVersions: 2,
	}

	return task, nil
}

func (p *QQSoftParser) isAlreadyDownloaded(softwareName, version, arch string) bool {
	if p.db == nil {
		return false
	}
	var localFilePath string
	var fileStatus int
	cleanName := strings.TrimSpace(softwareName)
	err := p.db.QueryRow(`
		SELECT tp.local_file_path, tp.file_status FROM tool_package tp
		JOIN tool_software ts ON tp.software_id = ts.id
		WHERE (ts.name = ? OR ts.name = ? OR LOWER(ts.name) = LOWER(?)) 
		  AND tp.version = ? AND tp.arch = ? AND tp.file_status = 1
		LIMIT 1
	`, softwareName, cleanName, cleanName, version, arch).Scan(&localFilePath, &fileStatus)
	if err != nil || fileStatus != 1 || localFilePath == "" {
		return false
	}

	absPath := localFilePath
	if !filepath.IsAbs(absPath) {
		absPath = filepath.Join("./storage/local-software-files", localFilePath)
	}
	fi, err := os.Stat(absPath)
	return err == nil && !fi.IsDir() && fi.Size() > 0
}

func (p *QQSoftParser) findBestCategory(softwareName string) (int64, string) {
	if p.db == nil {
		return 1, "常用工具"
	}

	var catID int64
	var catName string

	// 1. 尝试匹配已存在的同名软件分类
	err := p.db.QueryRow(`
		SELECT ts.category_id, tc.name 
		FROM tool_software ts 
		JOIN tool_category tc ON ts.category_id = tc.id 
		WHERE ts.name = ? LIMIT 1
	`, softwareName).Scan(&catID, &catName)
	if err == nil && catID > 0 {
		return catID, catName
	}

	// 2. 默认分类
	err = p.db.QueryRow("SELECT id, name FROM tool_category WHERE status = 1 ORDER BY sort_order ASC, id ASC LIMIT 1").Scan(&catID, &catName)
	if err == nil && catID > 0 {
		return catID, catName
	}

	return 1, "常用工具"
}

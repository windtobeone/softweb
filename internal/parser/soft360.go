package parser

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"strings"
	"time"

	"softweb/internal/bus"
	"softweb/internal/database"
	"softweb/internal/downloader"
)

type Soft360MetaPayload struct {
	ID          string `json:"id"`
	PureID      string `json:"pure_id"`
	Name        string `json:"name"`
	Version     string `json:"version"`
	Platform    string `json:"platform"`
	DownloadURL string `json:"download_url"`
	IconURL     string `json:"icon_url"`
	Desc        string `json:"desc"`
}

type Soft360Parser struct {
	eb bus.EventBus
	db *database.DB
}

func NewSoft360Parser(eb bus.EventBus, db *database.DB) *Soft360Parser {
	p := &Soft360Parser{
		eb: eb,
		db: db,
	}

	if eb != nil {
		eb.Subscribe(bus.EventRawMetaReady, p.handleRawMetaReady)
	}

	return p
}

func (p *Soft360Parser) Name() string {
	return "360_soft_parser"
}

func (p *Soft360Parser) handleRawMetaReady(ctx context.Context, event bus.Event) error {
	payload, ok := event.Payload.(*bus.RawMetaPayload)
	if !ok || payload == nil || payload.Source != "360_soft" {
		return nil
	}

	task, err := p.ParseSoft360Meta(payload)
	if err != nil {
		log.Printf("[Soft360Parser] Failed to parse 360Soft meta for [%s]: %v", payload.SoftwareID, err)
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

	// 幂等性判断：如果数据库已存在该版本且文件正常可用，立即向大盘更新为 success 并派发成功事件
	if p.isAlreadyDownloaded(task.SoftwareName, task.Version, task.Arch) {
		log.Printf("[Soft360Parser] Idempotency: [%s %s %s] already exists and active, setting status to success.",
			task.SoftwareName, task.Version, task.Arch)
		p.eb.Publish(ctx, bus.NewEvent(bus.EventDownloadSucceed, &bus.DownloadSuccessPayload{
			BatchID:      payload.BatchID,
			TaskID:       task.TaskID,
			SoftwareID:   task.SoftwareID,
			SoftwareName: task.SoftwareName,
			Version:      task.Version,
			Arch:         task.Arch,
		}))
		return nil
	}

	// 🛡️ 核心修复：如果在解析后准备派发前已被用户取消，直接丢弃
	if downloader.IsTaskCanceled(task.SoftwareID) {
		log.Printf("[Soft360Parser] 🛑 软件 [%s] 已被用户取消，跳过派发下载任务", task.SoftwareID)
		downloader.GlobalProgress.Clear(task.SoftwareID)
		return nil
	}

	p.eb.Publish(ctx, bus.NewEvent(bus.EventDownloadTaskReady, task))
	return nil
}

func (p *Soft360Parser) ParseSoft360Meta(raw *bus.RawMetaPayload) (*bus.DownloadTaskPayload, error) {
	var meta Soft360MetaPayload
	if err := json.Unmarshal(raw.RawBytes, &meta); err != nil {
		return nil, fmt.Errorf("invalid 360soft meta json: %w", err)
	}

	if meta.DownloadURL == "" {
		return nil, fmt.Errorf("360soft app [%s] has empty download url", meta.Name)
	}

	version := meta.Version
	if version == "" {
		version = raw.MetaVersion
	}
	if version == "" {
		version = "最新版"
	}

	// 解析架构体系
	arch := "x64"
	lowerName := strings.ToLower(meta.Name)
	lowerPlat := strings.ToLower(meta.Platform)
	if strings.Contains(lowerName, "32位") || strings.Contains(lowerName, "x86") || strings.Contains(lowerPlat, "32") {
		arch = "x86"
	} else if strings.Contains(lowerName, "arm64") {
		arch = "arm64"
	}

	taskID := fmt.Sprintf("task-360-%s-%d", strings.ReplaceAll(meta.ID, ".", "_"), time.Now().UnixNano())

	return &bus.DownloadTaskPayload{
		BatchID:      raw.BatchID,
		TaskID:       taskID,
		SoftwareID:   meta.ID,
		SoftwareName: meta.Name,
		CategoryName: "未分类",
		Version:      version,
		OS:           "windows",
		Arch:         arch,
		Source:       "360_soft",
		DownloadURL:  meta.DownloadURL,
		SHA256:       "", // 360 源走流式哈希计算
		IconURL:      meta.IconURL,
		Changelog:    meta.Desc,
		KeepVersions: 2,
	}, nil
}

func (p *Soft360Parser) isAlreadyDownloaded(softwareName, version, arch string) bool {
	var count int
	err := p.db.QueryRow(`
		SELECT COUNT(1) 
		FROM tool_package p
		JOIN tool_software s ON p.software_id = s.id
		WHERE s.name = ? AND p.version = ? AND p.arch = ? AND p.file_status = 1
	`, softwareName, version, arch).Scan(&count)

	return err == nil && count > 0
}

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
)

type BrewCaskParser struct {
	eb bus.EventBus
	db *database.DB
}

type caskItemModel struct {
	Token      string                   `json:"token"`
	Name       []string                 `json:"name"`
	Desc       string                   `json:"desc"`
	Homepage   string                   `json:"homepage"`
	Version    string                   `json:"version"`
	URL        string                   `json:"url"`
	SHA256     string                   `json:"sha256"`
	Variations map[string]caskVariation `json:"variations,omitempty"`
}

type caskVariation struct {
	URL    string `json:"url"`
	SHA256 string `json:"sha256"`
}

func NewBrewCaskParser(eb bus.EventBus, db *database.DB) *BrewCaskParser {
	p := &BrewCaskParser{
		eb: eb,
		db: db,
	}

	if eb != nil {
		eb.Subscribe(bus.EventRawMetaReady, p.handleRawMetaReady)
	}

	return p
}

func (p *BrewCaskParser) Name() string {
	return "brew_cask_parser"
}

func (p *BrewCaskParser) handleRawMetaReady(ctx context.Context, event bus.Event) error {
	payload, ok := event.Payload.(*bus.RawMetaPayload)
	if !ok || payload == nil || payload.Source != "brew_cask" {
		return nil
	}

	tasks, err := p.ParseCaskJSON(payload)
	if err != nil {
		log.Printf("[BrewCaskParser] Failed to parse cask JSON for [%s]: %v", payload.SoftwareID, err)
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

	for _, task := range tasks {
		if p.isAlreadyDownloaded(task.SoftwareID, task.Version, task.Arch, task.SHA256) {
			log.Printf("[BrewCaskParser] Idempotency: [%s %s %s] already exists with matching SHA256, skipping download.",
				task.SoftwareName, task.Version, task.Arch)
			continue
		}

		p.eb.Publish(ctx, bus.NewEvent(bus.EventDownloadTaskReady, task))
	}

	return nil
}

func (p *BrewCaskParser) ParseCaskJSON(raw *bus.RawMetaPayload) ([]*bus.DownloadTaskPayload, error) {
	var item caskItemModel
	if err := json.Unmarshal(raw.RawBytes, &item); err != nil {
		return nil, fmt.Errorf("invalid cask json: %w", err)
	}

	displayName := item.Token
	if len(item.Name) > 0 && item.Name[0] != "" {
		displayName = item.Name[0]
	}

	var tasks []*bus.DownloadTaskPayload

	// 检查是否有 arm64 / intel 多架构变体
	hasArm64 := false
	var arm64URL, arm64SHA string
	var intelURL, intelSHA string

	for k, v := range item.Variations {
		if strings.Contains(k, "arm64") && v.URL != "" {
			hasArm64 = true
			arm64URL = v.URL
			arm64SHA = v.SHA256
		} else if v.URL != "" && intelURL == "" {
			intelURL = v.URL
			intelSHA = v.SHA256
		}
	}

	if hasArm64 && arm64URL != "" {
		// 生成 Apple Silicon arm64 任务
		tasks = append(tasks, &bus.DownloadTaskPayload{
			BatchID:      raw.BatchID,
			TaskID:       fmt.Sprintf("%s-%s-arm64-%d", item.Token, item.Version, time.Now().UnixNano()),
			SoftwareID:   item.Token,
			SoftwareName: displayName,
			Version:      item.Version,
			OS:           "macOS",
			Arch:         "arm64",
			DownloadURL:  arm64URL,
			SHA256:       strings.ToLower(arm64SHA),
			Changelog:    item.Desc,
			KeepVersions: 2,
		})
	}

	// 默认/通用/Intel 任务
	defaultURL := item.URL
	defaultSHA := item.SHA256
	if defaultURL == "" && intelURL != "" {
		defaultURL = intelURL
		defaultSHA = intelSHA
	}

	if defaultURL != "" {
		arch := "all"
		if hasArm64 {
			arch = "x64"
		}
		tasks = append(tasks, &bus.DownloadTaskPayload{
			BatchID:      raw.BatchID,
			TaskID:       fmt.Sprintf("%s-%s-%s-%d", item.Token, item.Version, arch, time.Now().UnixNano()),
			SoftwareID:   item.Token,
			SoftwareName: displayName,
			Version:      item.Version,
			OS:           "macOS",
			Arch:         arch,
			DownloadURL:  defaultURL,
			SHA256:       strings.ToLower(defaultSHA),
			Changelog:    item.Desc,
			KeepVersions: 2,
		})
	}

	if len(tasks) == 0 {
		return nil, fmt.Errorf("no downloadable URLs found for cask [%s]", item.Token)
	}

	return tasks, nil
}

func (p *BrewCaskParser) isAlreadyDownloaded(softwareID, version, arch, sha256 string) bool {
	if p.db == nil {
		return false
	}

	var count int
	err := p.db.QueryRow(`
		SELECT COUNT(*) FROM tool_package p
		JOIN tool_software s ON p.software_id = s.id
		WHERE (s.name = ? OR s.name LIKE ?) AND p.version = ? AND (p.arch = ? OR p.arch = 'all')
		  AND (p.sha256 = ? OR p.sha256 = 'no_check' OR ? = 'no_check') AND p.file_status = 1
	`, softwareID, "%"+softwareID+"%", version, arch, strings.ToLower(sha256), strings.ToLower(sha256)).Scan(&count)

	if err == nil && count > 0 {
		return true
	}

	var stateCount int
	err = p.db.QueryRow(`
		SELECT COUNT(*) FROM tool_sync_state
		WHERE software_id = ? AND version = ? AND (arch = ? OR arch = 'all') AND status = 'SUCCESS'
	`, softwareID, version, arch).Scan(&stateCount)

	return err == nil && stateCount > 0
}

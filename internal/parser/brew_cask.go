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

type BrewCaskParser struct {
	eb bus.EventBus
	db *database.DB
}

type caskItemModel struct {
	Token              string                   `json:"token"`
	Name               []string                 `json:"name"`
	Desc               string                   `json:"desc"`
	Homepage           string                   `json:"homepage"`
	Version            string                   `json:"version"`
	URL                string                   `json:"url"`
	SHA256             string                   `json:"sha256"`
	Variations         map[string]caskVariation `json:"variations,omitempty"`
	SupportedPlatforms []string                 `json:"supported_platforms,omitempty"`
}

type caskVariation struct {
	URL     string `json:"url"`
	Version string `json:"version,omitempty"`
	SHA256  string `json:"sha256"`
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
			log.Printf("[BrewCaskParser] Idempotency: [%s %s %s] already exists on disk and in database, skipping download.",
				task.SoftwareName, task.Version, task.Arch)
			downloader.GlobalProgress.Update(task.SoftwareID, &downloader.TaskProgress{
				SoftwareID:   task.SoftwareID,
				SoftwareName: task.SoftwareName,
				Stage:        "success",
				Percent:      100,
			})
			continue
		}

		// 🛡️ 核心修复：如果在解析后准备派发前已被用户取消，直接丢弃
		if downloader.IsTaskCanceled(task.SoftwareID) {
			log.Printf("[BrewCaskParser] 🛑 软件 [%s] 已被用户取消，跳过派发下载任务", task.SoftwareID)
			downloader.GlobalProgress.Clear(task.SoftwareID)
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

	// 1. 探测根 URL 的芯片架构倾向
	rootLowerURL := strings.ToLower(item.URL)
	isRootApple := strings.Contains(rootLowerURL, "apple") || strings.Contains(rootLowerURL, "arm64") || strings.Contains(rootLowerURL, "aarch64") || strings.Contains(rootLowerURL, "-arm")
	isRootIntel := strings.Contains(rootLowerURL, "intel") || strings.Contains(rootLowerURL, "x86_64") || strings.Contains(rootLowerURL, "_x64") || strings.Contains(rootLowerURL, "-x64")

	var arm64URL, arm64SHA, arm64Ver string
	var intelURL, intelSHA, intelVer string

	// 2. 遍历 variations 提取架构变体
	for k, v := range item.Variations {
		if v.URL == "" {
			continue
		}
		kLower := strings.ToLower(k)
		vLowerURL := strings.ToLower(v.URL)
		ver := v.Version
		if ver == "" {
			ver = item.Version
		}

		isVarApple := strings.Contains(kLower, "arm64") || strings.Contains(vLowerURL, "apple") || strings.Contains(vLowerURL, "arm64") || strings.Contains(vLowerURL, "aarch64")
		isVarIntel := !strings.Contains(kLower, "arm64") || strings.Contains(vLowerURL, "intel") || strings.Contains(vLowerURL, "x86_64") || strings.Contains(vLowerURL, "_x64")

		if isVarApple && arm64URL == "" {
			arm64URL = v.URL
			arm64SHA = v.SHA256
			arm64Ver = ver
		} else if isVarIntel && intelURL == "" {
			intelURL = v.URL
			intelSHA = v.SHA256
			intelVer = ver
		}
	}

	// 3. 结合根 URL 进行双向归位
	if isRootApple {
		arm64URL = item.URL
		arm64SHA = item.SHA256
		arm64Ver = item.Version
	} else if isRootIntel {
		intelURL = item.URL
		intelSHA = item.SHA256
		intelVer = item.Version
	} else {
		// 根 URL 未显式包含架构标识
		if arm64URL != "" && intelURL == "" {
			intelURL = item.URL
			intelSHA = item.SHA256
			intelVer = item.Version
		} else if intelURL != "" && arm64URL == "" {
			arm64URL = item.URL
			arm64SHA = item.SHA256
			arm64Ver = item.Version
		}
	}

	// 4. 生成双架构或独立任务
	if arm64URL != "" && intelURL != "" && arm64URL != intelURL {
		// 同时存在独立 Apple Silicon 与 Intel 架构安装包
		tasks = append(tasks, &bus.DownloadTaskPayload{
			BatchID:      raw.BatchID,
			TaskID:       fmt.Sprintf("%s-%s-arm64-%d", item.Token, arm64Ver, time.Now().UnixNano()),
			SoftwareID:   item.Token,
			SoftwareName: displayName,
			Version:      arm64Ver,
			OS:           "macOS",
			Arch:         "arm64",
			Source:       "brew_cask",
			DownloadURL:  arm64URL,
			SHA256:       strings.ToLower(arm64SHA),
			Changelog:    item.Desc,
			KeepVersions: 2,
		})

		tasks = append(tasks, &bus.DownloadTaskPayload{
			BatchID:      raw.BatchID,
			TaskID:       fmt.Sprintf("%s-%s-x64-%d", item.Token, intelVer, time.Now().UnixNano()),
			SoftwareID:   item.Token,
			SoftwareName: displayName,
			Version:      intelVer,
			OS:           "macOS",
			Arch:         "x64",
			Source:       "brew_cask",
			DownloadURL:  intelURL,
			SHA256:       strings.ToLower(intelSHA),
			Changelog:    item.Desc,
			KeepVersions: 2,
		})
	} else if arm64URL != "" {
		tasks = append(tasks, &bus.DownloadTaskPayload{
			BatchID:      raw.BatchID,
			TaskID:       fmt.Sprintf("%s-%s-arm64-%d", item.Token, arm64Ver, time.Now().UnixNano()),
			SoftwareID:   item.Token,
			SoftwareName: displayName,
			Version:      arm64Ver,
			OS:           "macOS",
			Arch:         "arm64",
			Source:       "brew_cask",
			DownloadURL:  arm64URL,
			SHA256:       strings.ToLower(arm64SHA),
			Changelog:    item.Desc,
			KeepVersions: 2,
		})
	} else if intelURL != "" {
		tasks = append(tasks, &bus.DownloadTaskPayload{
			BatchID:      raw.BatchID,
			TaskID:       fmt.Sprintf("%s-%s-x64-%d", item.Token, intelVer, time.Now().UnixNano()),
			SoftwareID:   item.Token,
			SoftwareName: displayName,
			Version:      intelVer,
			OS:           "macOS",
			Arch:         "x64",
			Source:       "brew_cask",
			DownloadURL:  intelURL,
			SHA256:       strings.ToLower(intelSHA),
			Changelog:    item.Desc,
			KeepVersions: 2,
		})
	} else if item.URL != "" {
		// 单一通用包 (Universal Binary)
		tasks = append(tasks, &bus.DownloadTaskPayload{
			BatchID:      raw.BatchID,
			TaskID:       fmt.Sprintf("%s-%s-all-%d", item.Token, item.Version, time.Now().UnixNano()),
			SoftwareID:   item.Token,
			SoftwareName: displayName,
			Version:      item.Version,
			OS:           "macOS",
			Arch:         "all",
			Source:       "brew_cask",
			DownloadURL:  item.URL,
			SHA256:       strings.ToLower(item.SHA256),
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

	var localFilePath string
	var fileStatus int
	err := p.db.QueryRow(`
		SELECT p.local_file_path, p.file_status FROM tool_package p
		JOIN tool_software s ON p.software_id = s.id
		WHERE (s.name = ? OR s.name LIKE ? OR s.desc LIKE ?) AND p.version = ? AND (p.arch = ? OR p.arch = 'all')
		  AND (p.sha256 = ? OR p.sha256 = 'no_check' OR ? = 'no_check') AND p.file_status = 1
		LIMIT 1
	`, softwareID, "%"+softwareID+"%", "%"+softwareID+"%", version, arch, strings.ToLower(sha256), strings.ToLower(sha256)).Scan(&localFilePath, &fileStatus)

	if err != nil || fileStatus != 1 || localFilePath == "" {
		return false
	}

	// 校验磁盘物理文件真实存在且大于 0 字节
	absPath := localFilePath
	if !filepath.IsAbs(absPath) {
		absPath = filepath.Join("./storage/local-software-files", localFilePath)
	}
	fi, err := os.Stat(absPath)
	return err == nil && !fi.IsDir() && fi.Size() > 0
}

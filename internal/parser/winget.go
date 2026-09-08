package parser

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"softweb/internal/bus"
	"softweb/internal/database"
	"softweb/internal/downloader"
)

type WingetManifest struct {
	PackageIdentifier string            `yaml:"PackageIdentifier" json:"package_identifier"`
	PackageVersion    string            `yaml:"PackageVersion" json:"package_version"`
	PackageName       string            `yaml:"PackageName" json:"package_name"`
	Publisher         string            `yaml:"Publisher" json:"publisher"`
	ShortDescription  string            `yaml:"ShortDescription" json:"short_description"`
	Description       string            `yaml:"Description" json:"description"`
	Installers        []WingetInstaller `yaml:"Installers" json:"installers"`
}

type WingetInstaller struct {
	Architecture    string `yaml:"Architecture" json:"architecture"`
	InstallerType   string `yaml:"InstallerType" json:"installer_type"`
	InstallerURL    string `yaml:"InstallerUrl" json:"installer_url"`
	InstallerSha256 string `yaml:"InstallerSha256" json:"installer_sha256"`
	Scope           string `yaml:"Scope" json:"scope"`
}

type WingetParser struct {
	eb bus.EventBus
	db *database.DB
}

func NewWingetParser(eb bus.EventBus, db *database.DB) *WingetParser {
	p := &WingetParser{
		eb: eb,
		db: db,
	}

	if eb != nil {
		eb.Subscribe(bus.EventRawMetaReady, p.handleRawMetaReady)
	}

	return p
}

func (p *WingetParser) Name() string {
	return "winget_parser"
}

func (p *WingetParser) handleRawMetaReady(ctx context.Context, event bus.Event) error {
	payload, ok := event.Payload.(*bus.RawMetaPayload)
	if !ok || payload == nil || payload.Source != "winget" {
		return nil
	}

	tasks, err := p.ParseRawBytes(payload)
	if err != nil {
		log.Printf("[WingetParser] Failed to parse raw meta for [%s]: %v", payload.SoftwareID, err)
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
		// 幂等性检查：查询数据库是否已存在相同版本且物理文件真实存在
		if p.isAlreadyDownloaded(task.SoftwareID, task.Version, task.Arch, task.SHA256) {
			log.Printf("[WingetParser] Idempotency: [%s %s %s] already exists on disk and in database, skipping download.",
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
			log.Printf("[WingetParser] 🛑 软件 [%s] 已被用户取消，跳过派发下载任务", task.SoftwareID)
			downloader.GlobalProgress.Clear(task.SoftwareID)
			continue
		}

		// 发布 EventDownloadTaskReady
		p.eb.Publish(ctx, bus.NewEvent(bus.EventDownloadTaskReady, task))
	}

	return nil
}

// ParseRawBytes 解析多段 YAML 或单一 JSON 原始数据
func (p *WingetParser) ParseRawBytes(raw *bus.RawMetaPayload) ([]*bus.DownloadTaskPayload, error) {
	var mergedManifest WingetManifest

	if raw.Format == "json" {
		if err := json.Unmarshal(raw.RawBytes, &mergedManifest); err != nil {
			return nil, fmt.Errorf("failed to decode winget json payload: %w", err)
		}
	} else {
		decoder := yaml.NewDecoder(bytes.NewReader(raw.RawBytes))
		for {
			var doc map[string]interface{}
			err := decoder.Decode(&doc)
			if err == io.EOF {
				break
			}
			if err != nil {
				return nil, fmt.Errorf("failed to decode yaml chunk: %w", err)
			}

			// 重新编码为强类型合并
			docBytes, _ := yaml.Marshal(doc)
			var chunk WingetManifest
			if err := yaml.Unmarshal(docBytes, &chunk); err == nil {
				if chunk.PackageIdentifier != "" {
					mergedManifest.PackageIdentifier = chunk.PackageIdentifier
				}
				if chunk.PackageVersion != "" {
					mergedManifest.PackageVersion = chunk.PackageVersion
				}
				if chunk.PackageName != "" {
					mergedManifest.PackageName = chunk.PackageName
				}
				if chunk.Publisher != "" {
					mergedManifest.Publisher = chunk.Publisher
				}
				if chunk.ShortDescription != "" {
					mergedManifest.ShortDescription = chunk.ShortDescription
				}
				if chunk.Description != "" {
					mergedManifest.Description = chunk.Description
				}
				if len(chunk.Installers) > 0 {
					mergedManifest.Installers = append(mergedManifest.Installers, chunk.Installers...)
				}
			}
		}
	}

	if mergedManifest.PackageIdentifier == "" {
		mergedManifest.PackageIdentifier = raw.SoftwareID
	}
	if mergedManifest.PackageVersion == "" {
		mergedManifest.PackageVersion = raw.MetaVersion
	}
	if mergedManifest.PackageName == "" {
		parts := strings.Split(raw.SoftwareID, ".")
		if len(parts) > 1 {
			mergedManifest.PackageName = parts[len(parts)-1]
		} else {
			mergedManifest.PackageName = raw.SoftwareID
		}
	}

	if len(mergedManifest.Installers) == 0 {
		return nil, fmt.Errorf("no installers found in winget manifest for [%s]", raw.SoftwareID)
	}

	var tasks []*bus.DownloadTaskPayload
	var preferredInstaller *WingetInstaller

	// 优先挑选 x64 架构安装包，次选 neutral/x86
	for i := range mergedManifest.Installers {
		inst := &mergedManifest.Installers[i]
		arch := strings.ToLower(inst.Architecture)
		if arch == "x64" || arch == "amd64" {
			preferredInstaller = inst
			break
		}
		if (arch == "neutral" || arch == "all" || arch == "x86") && preferredInstaller == nil {
			preferredInstaller = inst
		}
	}

	if preferredInstaller == nil {
		preferredInstaller = &mergedManifest.Installers[0]
	}

	arch := preferredInstaller.Architecture
	if arch == "" {
		arch = "x64"
	}

	task := &bus.DownloadTaskPayload{
		BatchID:      raw.BatchID,
		TaskID:       fmt.Sprintf("%s-%s-%s-%d", raw.SoftwareID, mergedManifest.PackageVersion, arch, time.Now().UnixNano()),
		SoftwareID:   mergedManifest.PackageIdentifier,
		SoftwareName: mergedManifest.PackageName,
		Version:      mergedManifest.PackageVersion,
		OS:           "Windows",
		Arch:         arch,
		Source:       "winget",
		DownloadURL:  preferredInstaller.InstallerURL,
		SHA256:       strings.ToLower(preferredInstaller.InstallerSha256),
		Changelog:    mergedManifest.ShortDescription,
		KeepVersions: 2,
	}

	if task.DownloadURL == "" || task.SHA256 == "" {
		return nil, fmt.Errorf("installer missing DownloadURL or SHA256 for [%s]", raw.SoftwareID)
	}

	tasks = append(tasks, task)
	return tasks, nil
}

// isAlreadyDownloaded 检查数据库中是否已存在该版本且物理文件真实存在的成功包
func (p *WingetParser) isAlreadyDownloaded(softwareID, version, arch, sha256 string) bool {
	if p.db == nil {
		return false
	}

	var localFilePath string
	var fileStatus int
	err := p.db.QueryRow(`
		SELECT p.local_file_path, p.file_status FROM tool_package p
		JOIN tool_software s ON p.software_id = s.id
		WHERE (s.name = ? OR s.name LIKE ? OR s.desc LIKE ?) 
		  AND p.version = ? AND LOWER(p.sha256) = ? AND p.file_status = 1
		LIMIT 1
	`, softwareID, "%"+softwareID+"%", "%"+softwareID+"%", version, strings.ToLower(sha256)).Scan(&localFilePath, &fileStatus)

	if err != nil || fileStatus != 1 || localFilePath == "" {
		return false
	}

	// 进一步校验物理磁盘文件真实存在且大小大于 0
	absPath := localFilePath
	if !filepath.IsAbs(absPath) {
		absPath = filepath.Join("./storage/local-software-files", localFilePath)
	}
	fi, err := os.Stat(absPath)
	return err == nil && !fi.IsDir() && fi.Size() > 0
}

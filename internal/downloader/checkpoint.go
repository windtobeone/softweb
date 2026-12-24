package downloader

import (
	"encoding/json"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"

	"softweb/internal/config"
)

const (
	checkpointMetaSuffix    = ".meta.json"
	checkpointWritingSuffix = ".writing"
)

// downloadCheckpoint persists lightweight metadata alongside an in-progress .tmp_ file in incoming/.
// It is written only at discrete lifecycle transitions (response header received / paused) and
// removed on completion or cancellation, adding zero per-chunk I/O during streaming.
type downloadCheckpoint struct {
	TaskID       string    `json:"task_id,omitempty"`
	SoftwareID   string    `json:"software_id"`
	SoftwareName string    `json:"software_name"`
	Version      string    `json:"version"`
	OS           string    `json:"os,omitempty"`
	Arch         string    `json:"arch,omitempty"`
	Source       string    `json:"source,omitempty"`
	DownloadURL  string    `json:"download_url,omitempty"`
	TotalBytes   int64     `json:"total_bytes"`
	UpdatedAt    time.Time `json:"updated_at"`
}

func checkpointMetaPath(tmpFilePath string) string {
	return tmpFilePath + checkpointMetaSuffix
}

func saveDownloadCheckpoint(tmpFilePath string, cp *downloadCheckpoint) {
	if tmpFilePath == "" || cp == nil || cp.SoftwareID == "" {
		return
	}
	copyCP := *cp
	copyCP.UpdatedAt = time.Now()
	data, err := json.Marshal(copyCP)
	if err != nil {
		return
	}
	metaPath := checkpointMetaPath(tmpFilePath)
	stagePath := metaPath + checkpointWritingSuffix
	if err := os.WriteFile(stagePath, data, 0644); err != nil {
		return
	}
	if err := os.Rename(stagePath, metaPath); err != nil {
		_ = os.Remove(stagePath)
	}
}

func removeDownloadCheckpoint(tmpFilePath string) {
	if tmpFilePath == "" {
		return
	}
	_ = os.Remove(checkpointMetaPath(tmpFilePath))
	_ = os.Remove(checkpointMetaPath(tmpFilePath) + checkpointWritingSuffix)
}

func loadDownloadCheckpoint(metaPath string) (*downloadCheckpoint, error) {
	data, err := os.ReadFile(metaPath)
	if err != nil {
		return nil, err
	}
	var cp downloadCheckpoint
	if err := json.Unmarshal(data, &cp); err != nil {
		return nil, err
	}
	return &cp, nil
}

// removeCheckpointsForSoftware removes any .tmp_ and .meta.json files belonging to softwareID
// inside incomingDir, covering both filename-prefix matches and sidecar metadata matches.
func removeCheckpointsForSoftware(incomingDir, softwareID string) {
	if incomingDir == "" || softwareID == "" {
		return
	}
	cleanSoftID := config.SanitizePathSegment(softwareID, "unknown")
	pattern := filepath.Join(incomingDir, ".tmp_"+cleanSoftID+"_*")
	matches, _ := filepath.Glob(pattern)
	for _, m := range matches {
		if config.IsPathWithinBase(m, incomingDir) {
			_ = os.Remove(m)
		}
	}

	entries, err := os.ReadDir(incomingDir)
	if err != nil {
		return
	}
	for _, ent := range entries {
		if ent.IsDir() || !strings.HasPrefix(ent.Name(), ".tmp_") || !strings.HasSuffix(ent.Name(), checkpointMetaSuffix) {
			continue
		}
		metaPath := filepath.Join(incomingDir, ent.Name())
		cp, err := loadDownloadCheckpoint(metaPath)
		if err != nil || cp.SoftwareID != softwareID {
			continue
		}
		tmpPath := strings.TrimSuffix(metaPath, checkpointMetaSuffix)
		if config.IsPathWithinBase(tmpPath, incomingDir) {
			_ = os.Remove(tmpPath)
		}
		_ = os.Remove(metaPath)
	}
}

type recoveredTaskAgg struct {
	cp              downloadCheckpoint
	downloadedBytes int64
	totalBytes      int64
	hasValidTotal   bool
	subs            []SubTaskProgress
}

// RecoverInterrupted 宕机/重启冷启动自愈巡检：扫描 incoming 目录中未完成的 .tmp_ 分片与伴随 .meta.json，
// 精确还原软件名、版本、已下载字节数与真实进度为 paused 状态，并自动清理空分片与孤儿元数据文件。
func RecoverInterrupted(cfg *config.Config) {
	if cfg == nil || cfg.Storage.IncomingDir == "" {
		return
	}
	incomingDir := cfg.Storage.IncomingDir
	if fi, err := os.Stat(incomingDir); err != nil || !fi.IsDir() {
		return
	}

	files, err := os.ReadDir(incomingDir)
	if err != nil {
		return
	}

	handledTmp := make(map[string]bool)
	aggregated := make(map[string]*recoveredTaskAgg)

	// Pass 1: 优先解析伴随 .meta.json，精确恢复元数据与真实总大小
	for _, file := range files {
		if file.IsDir() {
			continue
		}
		name := file.Name()
		if strings.HasSuffix(name, checkpointWritingSuffix) && strings.HasPrefix(name, ".tmp_") {
			_ = os.Remove(filepath.Join(incomingDir, name))
			continue
		}
		if !strings.HasPrefix(name, ".tmp_") || !strings.HasSuffix(name, checkpointMetaSuffix) {
			continue
		}

		metaPath := filepath.Join(incomingDir, name)
		tmpName := strings.TrimSuffix(name, checkpointMetaSuffix)
		tmpPath := filepath.Join(incomingDir, tmpName)

		cp, loadErr := loadDownloadCheckpoint(metaPath)
		if loadErr != nil || cp.SoftwareID == "" {
			_ = os.Remove(metaPath)
			continue
		}

		fi, statErr := os.Stat(tmpPath)
		if statErr != nil || fi.IsDir() || fi.Size() <= 0 {
			// 对应的 .tmp_ 文件已归档或为空分片，顺手清理孤儿元数据
			_ = os.Remove(metaPath)
			if statErr == nil && !fi.IsDir() && fi.Size() == 0 {
				_ = os.Remove(tmpPath)
			}
			continue
		}

		handledTmp[tmpName] = true
		agg, exists := aggregated[cp.SoftwareID]
		if !exists {
			agg = &recoveredTaskAgg{
				cp:            *cp,
				hasValidTotal: true,
			}
			aggregated[cp.SoftwareID] = agg
		}
		agg.downloadedBytes += fi.Size()
		var subPct float64
		if cp.TotalBytes > 0 {
			agg.totalBytes += cp.TotalBytes
			subPct = float64(int64((float64(fi.Size())/float64(cp.TotalBytes))*1000)) / 10.0
			if subPct >= 100.0 {
				subPct = 99.9
			}
		} else {
			agg.hasValidTotal = false
		}
		subArch := strings.ToLower(strings.TrimSpace(cp.Arch))
		if subArch == "" {
			subArch = "default"
		}
		agg.subs = append(agg.subs, SubTaskProgress{
			Arch:            subArch,
			Label:           archDisplayLabel(subArch),
			Stage:           "paused",
			DownloadURL:     cp.DownloadURL,
			DownloadedBytes: fi.Size(),
			TotalBytes:      cp.TotalBytes,
			Percent:         subPct,
			UpdatedAt:       time.Now(),
		})
		if agg.cp.SoftwareName == "" && cp.SoftwareName != "" {
			agg.cp.SoftwareName = cp.SoftwareName
		}
		if agg.cp.Version == "" && cp.Version != "" {
			agg.cp.Version = cp.Version
		}
	}

	count := 0
	for softID, agg := range aggregated {
		swName := agg.cp.SoftwareName
		if swName == "" {
			swName = softID
		}
		parentMeta := &TaskProgress{
			TaskID:       agg.cp.TaskID,
			SoftwareID:   softID,
			SoftwareName: swName,
			Version:      agg.cp.Version,
			OS:           agg.cp.OS,
			Source:       agg.cp.Source,
		}
		for _, sub := range agg.subs {
			GlobalProgress.UpdateSubTask(softID, parentMeta, sub)
		}
		totalBytes := int64(0)
		pct := float64(0)
		if agg.hasValidTotal && agg.totalBytes > 0 {
			totalBytes = agg.totalBytes
			pct = float64(int64((float64(agg.downloadedBytes)/float64(totalBytes))*1000)) / 10.0
			if pct >= 100.0 {
				pct = 99.9
			}
		}
		count++
		log.Printf("[Downloader] 🛡️ [冷启动自愈] 恢复暂停/中断任务 [%s (%s) %s] (已下载 %d / %d 字节, %.1f%%)，支持继续断点续传",
			swName, softID, agg.cp.Version, agg.downloadedBytes, totalBytes, pct)
	}

	// Pass 2: 兼容升级前遗留的无 .meta.json 旧版 .tmp_ 分片，清理 0 字节空文件
	for _, file := range files {
		if file.IsDir() {
			continue
		}
		name := file.Name()
		if !strings.HasPrefix(name, ".tmp_") || strings.HasSuffix(name, checkpointMetaSuffix) || strings.HasSuffix(name, checkpointWritingSuffix) {
			continue
		}
		if handledTmp[name] {
			continue
		}

		tmpPath := filepath.Join(incomingDir, name)
		info, err := file.Info()
		if err != nil {
			continue
		}
		if info.Size() <= 0 {
			_ = os.Remove(tmpPath)
			continue
		}

		parts := strings.SplitN(name, "_", 4)
		if len(parts) < 3 || parts[1] == "" {
			continue
		}
		softID := parts[1]
		version := parts[2]
		if _, already := aggregated[softID]; already {
			continue
		}

		GlobalProgress.Update(softID, &TaskProgress{
			SoftwareID:      softID,
			SoftwareName:    softID,
			Version:         version,
			Stage:           "paused",
			DownloadedBytes: info.Size(),
			TotalBytes:      0,
			Percent:         0,
		})
		count++
		log.Printf("[Downloader] 🛡️ [冷启动自愈] 发现旧版未完成分片 [%s %s] (已缓存 %d 字节)，已恢复为暂停态支持续传", softID, version, info.Size())
	}

	if count > 0 {
		log.Printf("[Downloader] 🛡️ [冷启动自愈] 共恢复 %d 个未完成下载任务，已保留断点数据！", count)
	}
}


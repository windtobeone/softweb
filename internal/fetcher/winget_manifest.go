package fetcher

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"softweb/internal/bus"
	"softweb/internal/config"
	"softweb/internal/model"
	"softweb/internal/parser"
)
// LocatePackageDir 定位指定 softwareID 的本地目录
// 规则: Altova.Authentic.2025.Enterprise -> manifests/a/Altova/Authentic/2025/Enterprise
func (f *WingetFetcher) LocatePackageDir(softwareID string) (string, error) {
	cacheDir := f.cfg.Sources.Winget.CacheDir
	manifestsDir := filepath.Join(cacheDir, "manifests")

	softwareID = strings.TrimSpace(softwareID)
	if softwareID == "" || strings.HasPrefix(softwareID, ".") ||
		strings.Contains(softwareID, "..") || strings.ContainsAny(softwareID, `/\`) {
		return "", fmt.Errorf("invalid software_id: %s", softwareID)
	}

	parts := strings.Split(softwareID, ".")
	if len(parts) < 2 || len(parts[0]) == 0 {
		directPath := filepath.Join(manifestsDir, strings.ToLower(softwareID[:1]), softwareID)
		if !config.IsPathWithinBase(directPath, manifestsDir) {
			return "", fmt.Errorf("invalid software_id path: %s", softwareID)
		}
		if fi, err := os.Stat(directPath); err == nil && fi.IsDir() {
			return directPath, nil
		}
		return "", fmt.Errorf("invalid software_id format: %s", softwareID)
	}

	publisher := parts[0]
	firstChar := strings.ToLower(string(publisher[0]))
	appName := filepath.Join(parts[1:]...)

	targetPath := filepath.Join(manifestsDir, firstChar, publisher, appName)
	if !config.IsPathWithinBase(targetPath, manifestsDir) {
		return "", fmt.Errorf("invalid software_id path: %s", softwareID)
	}
	if fi, err := os.Stat(targetPath); err == nil && fi.IsDir() {
		return targetPath, nil
	}

	// 容错：有些包没有二级目录 (如 manifests/g/Git/Git)
	flatPath := filepath.Join(manifestsDir, firstChar, publisher, strings.Join(parts[1:], "."))
	if !config.IsPathWithinBase(flatPath, manifestsDir) {
		return "", fmt.Errorf("invalid software_id path: %s", softwareID)
	}
	if fi, err := os.Stat(flatPath); err == nil && fi.IsDir() {
		return flatPath, nil
	}

	return "", fmt.Errorf("package directory not found for ID [%s] at %s", softwareID, targetPath)
}

// ReadSoftwareRawMeta 读取指定软件的最新原始内容 (优先从 SQLite raw_meta 中读取，缺失时回退到本地目录)
func (f *WingetFetcher) ReadSoftwareRawMeta(batchID string, softwareID string) (*bus.RawMetaPayload, error) {
	// 1. 优先尝试从本地数据库中获取已缓存的原始元数据 (适用于方案 A 云端聚合源模式)
	if f.db != nil {
		var swName, bestVer, rawMetaJSON string
		err := f.db.QueryRow(`SELECT name, latest_version, raw_meta FROM tool_sync_catalog WHERE id = ? LIMIT 1`, softwareID).Scan(&swName, &bestVer, &rawMetaJSON)
		if err == nil && rawMetaJSON != "" {
			if swName == "" {
				swName = softwareID
			}
			return &bus.RawMetaPayload{
				BatchID:      batchID,
				Source:       "winget",
				SoftwareID:   softwareID,
				SoftwareName: swName,
				RawBytes:     []byte(rawMetaJSON),
				Format:       "json",
				MetaVersion:  bestVer,
				CreatedAt:    time.Now(),
			}, nil
		}
	}

	// 2. 本地 Git 模式回退：从 manifests 本地磁盘读取
	pkgDir, err := f.LocatePackageDir(softwareID)
	if err != nil {
		return nil, err
	}

	// 遍历查找最新版本目录
	entries, err := os.ReadDir(pkgDir)
	if err != nil {
		return nil, fmt.Errorf("failed to read package dir %s: %w", pkgDir, err)
	}

	var bestVersion string
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		verName := entry.Name()
		if !parser.IsStableVersion(verName) {
			continue
		}
		if bestVersion == "" || parser.CompareVersions(verName, bestVersion) > 0 {
			bestVersion = verName
		}
	}

	if bestVersion == "" {
		// 如果没有找到带语义化过滤的稳定版，尝试取最后一个目录
		for i := len(entries) - 1; i >= 0; i-- {
			if entries[i].IsDir() {
				bestVersion = entries[i].Name()
				break
			}
		}
	}

	if bestVersion == "" {
		return nil, fmt.Errorf("no version directories found in %s", pkgDir)
	}

	versionDir := filepath.Join(pkgDir, bestVersion)
	verFiles, err := os.ReadDir(versionDir)
	if err != nil {
		return nil, fmt.Errorf("failed to read version dir %s: %w", versionDir, err)
	}

	// 合并读取该版本目录下的所有 YAML 文件
	var combinedBytes []byte
	for _, vf := range verFiles {
		if strings.HasSuffix(vf.Name(), ".yaml") || strings.HasSuffix(vf.Name(), ".yml") {
			content, err := os.ReadFile(filepath.Join(versionDir, vf.Name()))
			if err == nil {
				combinedBytes = append(combinedBytes, []byte("\n---\n")...)
				combinedBytes = append(combinedBytes, content...)
			}
		}
	}

	if len(combinedBytes) == 0 {
		return nil, fmt.Errorf("no yaml installer manifests found in %s", versionDir)
	}

	swName := softwareID
	if f.db != nil {
		_ = f.db.QueryRow(`SELECT name FROM tool_sync_catalog WHERE id = ? LIMIT 1`, softwareID).Scan(&swName)
	}
	if swName == "" {
		swName = softwareID
	}

	return &bus.RawMetaPayload{
		BatchID:      batchID,
		Source:       "winget",
		SoftwareID:   softwareID,
		SoftwareName: swName,
		RawBytes:     combinedBytes,
		Format:       "yaml",
		MetaVersion:  bestVersion,
		CreatedAt:    time.Now(),
	}, nil
}

type wingetPackageMeta struct {
	PackageIdentifier string   `yaml:"PackageIdentifier"`
	PackageName       string   `yaml:"PackageName"`
	Moniker           string   `yaml:"Moniker"`
	ShortDescription  string   `yaml:"ShortDescription"`
	Description       string   `yaml:"Description"`
	Publisher         string   `yaml:"Publisher"`
	Tags              []string `yaml:"Tags"`
}

type wingetPkgTarget struct {
	pkgID      string
	version    string
	versionDir string
}

// parsePackageManifestDir 精准解析单个软件版本目录下的多语言元数据
func parsePackageManifestDir(fullVerDir string, pkgID string, version string) *model.SyncCatalog {
	files, err := os.ReadDir(fullVerDir)
	if err != nil {
		return nil
	}

	var (
		name        string
		pub         string
		moniker     string
		desc        string
		tags        []string
		defaultLang string
	)

	var rootFile, zhFile, enFile, defaultLocaleFile string
	var otherLocaleFiles []string

	for _, f := range files {
		fn := f.Name()
		if !strings.HasSuffix(fn, ".yaml") && !strings.HasSuffix(fn, ".yml") {
			continue
		}
		if strings.Contains(fn, ".installer.") {
			continue
		}
		if strings.Contains(fn, ".locale.") {
			if strings.HasSuffix(fn, ".locale.zh-CN.yaml") || strings.HasSuffix(fn, ".locale.zh-Hans.yaml") {
				zhFile = fn
			} else if strings.HasSuffix(fn, ".locale.en-US.yaml") {
				enFile = fn
			} else {
				otherLocaleFiles = append(otherLocaleFiles, fn)
			}
		} else {
			rootFile = fn
		}
	}

	// 1. 读取根 Manifest (提取 DefaultLocale 及基础元数据)
	if rootFile != "" {
		if b, err := os.ReadFile(filepath.Join(fullVerDir, rootFile)); err == nil {
			var m struct {
				wingetPackageMeta `yaml:",inline"`
				DefaultLocale     string `yaml:"DefaultLocale"`
			}
			if err := yaml.Unmarshal(b, &m); err == nil {
				defaultLang = m.DefaultLocale
				if m.PackageName != "" {
					name = m.PackageName
				}
				if m.Publisher != "" {
					pub = m.Publisher
				}
				if m.Moniker != "" {
					moniker = m.Moniker
				}
				if m.ShortDescription != "" {
					desc = m.ShortDescription
				} else if m.Description != "" {
					desc = m.Description
				}
				if len(m.Tags) > 0 {
					tags = m.Tags
				}
			}
		}
	}

	// 2. 匹配 DefaultLocale 对应的官方语言包文件
	if defaultLang != "" {
		targetSuffix := fmt.Sprintf(".locale.%s.yaml", defaultLang)
		for _, lf := range append([]string{enFile, zhFile}, otherLocaleFiles...) {
			if lf != "" && strings.HasSuffix(lf, targetSuffix) {
				defaultLocaleFile = lf
				break
			}
		}
	}

	// 3. 读取 defaultLocale 语言包 (提取官方原生命名)
	if defaultLocaleFile != "" {
		if b, err := os.ReadFile(filepath.Join(fullVerDir, defaultLocaleFile)); err == nil {
			var m wingetPackageMeta
			if err := yaml.Unmarshal(b, &m); err == nil {
				if m.PackageName != "" {
					name = m.PackageName
				}
				if m.Publisher != "" {
					pub = m.Publisher
				}
				if m.Moniker != "" {
					moniker = m.Moniker
				}
				if m.ShortDescription != "" {
					desc = m.ShortDescription
				} else if m.Description != "" {
					desc = m.Description
				}
				if len(tags) == 0 && len(m.Tags) > 0 {
					tags = m.Tags
				}
			}
		}
	}

	// 4. 若名称或厂商仍为空，逐一遍历其他语言包进行补全
	if name == "" || pub == "" {
		for _, lf := range append([]string{enFile}, otherLocaleFiles...) {
			if lf == "" || lf == defaultLocaleFile {
				continue
			}
			if b, err := os.ReadFile(filepath.Join(fullVerDir, lf)); err == nil {
				var m wingetPackageMeta
				if err := yaml.Unmarshal(b, &m); err == nil {
					if name == "" && m.PackageName != "" {
						name = m.PackageName
					}
					if pub == "" && m.Publisher != "" {
						pub = m.Publisher
					}
					if moniker == "" && m.Moniker != "" {
						moniker = m.Moniker
					}
					if desc == "" {
						if m.ShortDescription != "" {
							desc = m.ShortDescription
						} else if m.Description != "" {
							desc = m.Description
						}
					}
					if len(tags) == 0 && len(m.Tags) > 0 {
						tags = m.Tags
					}
				}
			}
			if name != "" && pub != "" {
				break
			}
		}
	}

	// 5. 若有 en-US 语言包，优先补全标准英文名称和简介
	if enFile != "" && enFile != defaultLocaleFile {
		if b, err := os.ReadFile(filepath.Join(fullVerDir, enFile)); err == nil {
			var m wingetPackageMeta
			if err := yaml.Unmarshal(b, &m); err == nil {
				if name == "" && m.PackageName != "" {
					name = m.PackageName
				}
				if pub == "" && m.Publisher != "" {
					pub = m.Publisher
				}
				if moniker == "" && m.Moniker != "" {
					moniker = m.Moniker
				}
				if desc == "" {
					if m.ShortDescription != "" {
						desc = m.ShortDescription
					} else if m.Description != "" {
						desc = m.Description
					}
				}
			}
		}
	}

	// 6. 中文语言包最高优先级覆盖
	if zhFile != "" {
		if b, err := os.ReadFile(filepath.Join(fullVerDir, zhFile)); err == nil {
			var m wingetPackageMeta
			if err := yaml.Unmarshal(b, &m); err == nil {
				if m.PackageName != "" {
					name = m.PackageName
				}
				if m.Publisher != "" {
					pub = m.Publisher
				}
				if m.Moniker != "" {
					moniker = m.Moniker
				}
				if m.ShortDescription != "" {
					desc = m.ShortDescription
				} else if m.Description != "" {
					desc = m.Description
				}
				if len(m.Tags) > 0 {
					tags = append(tags, m.Tags...)
				}
			}
		}
	}

	// 兜底策略
	if name == "" {
		parts := strings.Split(pkgID, ".")
		name = parts[len(parts)-1]
	}
	if pub == "" {
		parts := strings.Split(pkgID, ".")
		pub = parts[0]
	}
	if desc == "" {
		desc = fmt.Sprintf("%s by %s (Winget Package)", name, pub)
	}

	return &model.SyncCatalog{
		ID:            pkgID,
		Name:          name,
		Publisher:     pub,
		LatestVersion: version,
		OS:            "Windows",
		Source:        "winget",
		Moniker:       moniker,
		Tags:          strings.Join(tags, ", "),
		Description:   desc,
	}
}


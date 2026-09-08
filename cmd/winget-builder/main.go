package main

import (
	"bufio"
	"compress/gzip"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"gopkg.in/yaml.v3"

	"softweb/internal/parser"
)

// WingetCatalogItem 聚合后的全量软件包结构
type WingetCatalogItem struct {
	ID            string                   `json:"package_identifier"`
	Name          string                   `json:"package_name"`
	Publisher     string                   `json:"publisher"`
	LatestVersion string                   `json:"package_version"`
	ShortDesc     string                   `json:"short_description,omitempty"`
	Description   string                   `json:"description,omitempty"`
	Homepage      string                   `json:"homepage,omitempty"`
	Moniker       string                   `json:"moniker,omitempty"`
	Tags          []string                 `json:"tags,omitempty"`
	Installers    []parser.WingetInstaller `json:"installers,omitempty"`
}

// MetaInfo 元数据概览 (写入 winget-meta.json)
type MetaInfo struct {
	GeneratedAt time.Time `json:"generated_at"`
	Commit      string    `json:"commit"`
	TotalCount  int       `json:"total_count"`
	FileSizeMB  float64   `json:"file_size_mb"`
	Duration    string    `json:"duration"`
}

type pkgTarget struct {
	pkgID      string
	version    string
	versionDir string
}

func main() {
	repoDir := flag.String("repo", "./storage/cache/winget-pkgs", "微软 winget-pkgs Git 仓库目录")
	outputFile := flag.String("output", "./winget.json.gz", "输出的静态 Gzip 聚合文件路径")
	workers := flag.Int("workers", 32, "并行解析协程数")
	gitUpdate := flag.Bool("git-update", false, "构建前是否执行 git fetch 和 git reset 增量更新")
	cloneURL := flag.String("clone-url", "https://github.com/microsoft/winget-pkgs.git", "若目录不存在时的 Git 克隆地址")
	flag.Parse()

	startTime := time.Now()
	log.Printf("🚀 [WingetBuilder] 开始构建微软 Winget 全量静态元数据包...")

	// 1. 检查或初始化 Git 仓库
	if err := prepareRepo(*repoDir, *cloneURL, *gitUpdate); err != nil {
		log.Fatalf("❌ Git 仓库初始化或更新失败: %v", err)
	}

	commitHash := getGitCommit(*repoDir)
	log.Printf("📌 微软清单库当前 Commit: %s", commitHash)

	// 2. 扫描有效软件包清单
	targets, err := scanManifestTargets(*repoDir)
	if err != nil {
		log.Fatalf("❌ 扫描清单树失败: %v", err)
	}
	log.Printf("📂 成功定位到 %d 款有效官方软件包，正在启动 %d 个并行协程提取全量多语言与安装包信息...", len(targets), *workers)

	// 3. 并行解析软件包
	catalogItems := parseAllTargets(*repoDir, targets, *workers)
	log.Printf("✅ 并发解析完成，共提取有效软件 %d 款，耗时: %v", len(catalogItems), time.Since(startTime))

	// 4. 打包输出 Gzip 压缩文件
	outDir := filepath.Dir(*outputFile)
	if outDir != "" && outDir != "." {
		_ = os.MkdirAll(outDir, 0755)
	}

	f, err := os.Create(*outputFile)
	if err != nil {
		log.Fatalf("❌ 无法创建输出文件: %v", err)
	}
	defer f.Close()

	gw, err := gzip.NewWriterLevel(f, gzip.BestCompression)
	if err != nil {
		log.Fatalf("❌ 初始化 Gzip 压缩器失败: %v", err)
	}

	encoder := json.NewEncoder(gw)
	if err := encoder.Encode(catalogItems); err != nil {
		_ = gw.Close()
		log.Fatalf("❌ JSON 编码失败: %v", err)
	}
	if err := gw.Close(); err != nil {
		log.Fatalf("❌ 关闭 Gzip 压缩流失败: %v", err)
	}

	fi, _ := f.Stat()
	sizeMB := float64(fi.Size()) / (1024 * 1024)
	duration := time.Since(startTime)

	log.Printf("🎉 构建成功！输出文件: %s (%.2f MB), 总耗时: %v", *outputFile, sizeMB, duration)

	// 5. 输出元数据概览文件
	metaPath := strings.TrimSuffix(*outputFile, ".gz")
	metaPath = strings.TrimSuffix(metaPath, ".json") + "-meta.json"
	meta := MetaInfo{
		GeneratedAt: time.Now().UTC(),
		Commit:      commitHash,
		TotalCount:  len(catalogItems),
		FileSizeMB:  sizeMB,
		Duration:    duration.String(),
	}
	if metaBytes, err := json.MarshalIndent(meta, "", "  "); err == nil {
		_ = os.WriteFile(metaPath, metaBytes, 0644)
		log.Printf("📄 元数据概览已写入: %s", metaPath)
	}
}

func prepareRepo(repoDir, cloneURL string, gitUpdate bool) error {
	gitDir := filepath.Join(repoDir, ".git")
	if _, err := os.Stat(gitDir); err != nil {
		log.Printf("⏳ 目标目录无 Git 仓库，正在浅克隆 %s (depth=1)...", cloneURL)
		_ = os.MkdirAll(repoDir, 0755)
		cmd := exec.Command("git", "clone", "--depth=1", cloneURL, repoDir)
		cmd.Stdout = os.Stdout
		cmd.Stderr = os.Stderr
		return cmd.Run()
	}

	if gitUpdate {
		log.Printf("⏳ 正在执行 git fetch --depth=1 origin master 增量同步...")
		fetchCmd := exec.Command("git", "-C", repoDir, "fetch", "--no-tags", "--depth=1", "origin", "master")
		if err := fetchCmd.Run(); err != nil {
			log.Printf("⚠️ git fetch 警告: %v，将继续使用本地已有文件", err)
			return nil
		}
		resetCmd := exec.Command("git", "-C", repoDir, "reset", "--hard", "FETCH_HEAD")
		return resetCmd.Run()
	}

	return nil
}

func getGitCommit(repoDir string) string {
	cmd := exec.Command("git", "-C", repoDir, "rev-parse", "HEAD")
	out, err := cmd.Output()
	if err != nil {
		return "unknown"
	}
	return strings.TrimSpace(string(out))
}

func scanManifestTargets(repoDir string) ([]pkgTarget, error) {
	manifestsDir := filepath.Join(repoDir, "manifests")
	if _, err := os.Stat(manifestsDir); err != nil {
		return nil, fmt.Errorf("manifests 目录不存在: %s", manifestsDir)
	}

	cmd := exec.Command("git", "-C", repoDir, "ls-files", "manifests")
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return scanTargetsFallback(repoDir)
	}
	if err := cmd.Start(); err != nil {
		return scanTargetsFallback(repoDir)
	}

	pkgMap := make(map[string]pkgTarget)
	scanner := bufio.NewScanner(stdout)
	buf := make([]byte, 1024*1024)
	scanner.Buffer(buf, 10*1024*1024)

	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}

		if strings.HasSuffix(line, ".yaml") && !strings.Contains(line, ".installer.") && !strings.Contains(line, ".locale.") {
			base := filepath.Base(line)
			pkgID := strings.TrimSuffix(base, ".yaml")
			verDir := filepath.Dir(line)
			ver := filepath.Base(verDir)

			existing, exists := pkgMap[pkgID]
			if !exists {
				pkgMap[pkgID] = pkgTarget{
					pkgID:      pkgID,
					version:    ver,
					versionDir: verDir,
				}
			} else {
				if parser.IsStableVersion(ver) && (!parser.IsStableVersion(existing.version) || parser.CompareVersions(ver, existing.version) > 0) {
					pkgMap[pkgID] = pkgTarget{
						pkgID:      pkgID,
						version:    ver,
						versionDir: verDir,
					}
				}
			}
		}
	}
	_ = cmd.Wait()

	targets := make([]pkgTarget, 0, len(pkgMap))
	for _, t := range pkgMap {
		targets = append(targets, t)
	}
	return targets, nil
}

func scanTargetsFallback(repoDir string) ([]pkgTarget, error) {
	manifestsDir := filepath.Join(repoDir, "manifests")
	pkgMap := make(map[string]pkgTarget)

	err := filepath.WalkDir(manifestsDir, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		fn := d.Name()
		if strings.HasSuffix(fn, ".yaml") && !strings.Contains(fn, ".installer.") && !strings.Contains(fn, ".locale.") {
			pkgID := strings.TrimSuffix(fn, ".yaml")
			rel, _ := filepath.Rel(repoDir, path)
			verDir := filepath.Dir(rel)
			ver := filepath.Base(verDir)

			existing, exists := pkgMap[pkgID]
			if !exists {
				pkgMap[pkgID] = pkgTarget{pkgID: pkgID, version: ver, versionDir: verDir}
			} else {
				if parser.IsStableVersion(ver) && (!parser.IsStableVersion(existing.version) || parser.CompareVersions(ver, existing.version) > 0) {
					pkgMap[pkgID] = pkgTarget{pkgID: pkgID, version: ver, versionDir: verDir}
				}
			}
		}
		return nil
	})

	targets := make([]pkgTarget, 0, len(pkgMap))
	for _, t := range pkgMap {
		targets = append(targets, t)
	}
	return targets, err
}

func parseAllTargets(repoDir string, targets []pkgTarget, workers int) []*WingetCatalogItem {
	targetChan := make(chan pkgTarget, 2000)
	resultChan := make(chan *WingetCatalogItem, 2000)
	var wg sync.WaitGroup

	var processedCount int64
	total := int64(len(targets))

	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for t := range targetChan {
				item := parseSinglePackage(repoDir, t)
				if item != nil {
					resultChan <- item
				}
				c := atomic.AddInt64(&processedCount, 1)
				if c%2000 == 0 || c == total {
					log.Printf("⏳ [进度] 已解析 %d / %d 款软件包...", c, total)
				}
			}
		}()
	}

	go func() {
		for _, t := range targets {
			targetChan <- t
		}
		close(targetChan)
	}()

	go func() {
		wg.Wait()
		close(resultChan)
	}()

	var items []*WingetCatalogItem
	for item := range resultChan {
		items = append(items, item)
	}
	return items
}

func parseSinglePackage(repoDir string, t pkgTarget) *WingetCatalogItem {
	fullVerDir := filepath.Join(repoDir, t.versionDir)
	files, err := os.ReadDir(fullVerDir)
	if err != nil {
		return nil
	}

	var (
		name        string
		pub         string
		moniker     string
		desc        string
		shortDesc   string
		homepage    string
		tags        []string
		defaultLang string
		installers  []parser.WingetInstaller
	)

	var rootFile, zhFile, enFile, defaultLocaleFile string
	var otherLocaleFiles []string
	var installerFiles []string

	for _, f := range files {
		fn := f.Name()
		if !strings.HasSuffix(fn, ".yaml") && !strings.HasSuffix(fn, ".yml") {
			continue
		}
		if strings.Contains(fn, ".installer.") {
			installerFiles = append(installerFiles, fn)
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

	// 1. 读取根 Manifest
	if rootFile != "" {
		if b, err := os.ReadFile(filepath.Join(fullVerDir, rootFile)); err == nil {
			var m struct {
				PackageIdentifier string                   `yaml:"PackageIdentifier"`
				PackageName       string                   `yaml:"PackageName"`
				Publisher         string                   `yaml:"Publisher"`
				Moniker           string                   `yaml:"Moniker"`
				ShortDescription  string                   `yaml:"ShortDescription"`
				Description       string                   `yaml:"Description"`
				PackageUrl        string                   `yaml:"PackageUrl"`
				Tags              []string                 `yaml:"Tags"`
				DefaultLocale     string                   `yaml:"DefaultLocale"`
				Installers        []parser.WingetInstaller `yaml:"Installers"`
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
					shortDesc = m.ShortDescription
				}
				if m.Description != "" {
					desc = m.Description
				}
				if m.PackageUrl != "" {
					homepage = m.PackageUrl
				}
				if len(m.Tags) > 0 {
					tags = m.Tags
				}
				if len(m.Installers) > 0 {
					installers = append(installers, m.Installers...)
				}
			}
		}
	}

	// 2. 匹配 DefaultLocale 对应语言包
	if defaultLang != "" {
		targetSuffix := fmt.Sprintf(".locale.%s.yaml", defaultLang)
		for _, lf := range append([]string{enFile, zhFile}, otherLocaleFiles...) {
			if lf != "" && strings.HasSuffix(lf, targetSuffix) {
				defaultLocaleFile = lf
				break
			}
		}
	}

	if defaultLocaleFile != "" {
		applyLocaleFile(fullVerDir, defaultLocaleFile, &name, &pub, &moniker, &shortDesc, &desc, &homepage, &tags)
	}

	// 3. 回退遍历其他语言包
	if name == "" || pub == "" {
		for _, lf := range append([]string{enFile}, otherLocaleFiles...) {
			if lf == "" || lf == defaultLocaleFile {
				continue
			}
			applyLocaleFile(fullVerDir, lf, &name, &pub, &moniker, &shortDesc, &desc, &homepage, &tags)
			if name != "" && pub != "" {
				break
			}
		}
	}

	// 4. en-US 补全
	if enFile != "" && enFile != defaultLocaleFile {
		applyLocaleFile(fullVerDir, enFile, &name, &pub, &moniker, &shortDesc, &desc, &homepage, &tags)
	}

	// 5. 中文最高优先级覆盖
	if zhFile != "" {
		applyLocaleFile(fullVerDir, zhFile, &name, &pub, &moniker, &shortDesc, &desc, &homepage, &tags)
	}

	// 6. 读取独立的 installer 文件（如果根清单未包含安装包列表）
	for _, ifn := range installerFiles {
		if b, err := os.ReadFile(filepath.Join(fullVerDir, ifn)); err == nil {
			var im struct {
				Installers []parser.WingetInstaller `yaml:"Installers"`
			}
			if err := yaml.Unmarshal(b, &im); err == nil && len(im.Installers) > 0 {
				installers = append(installers, im.Installers...)
			}
		}
	}

	// 兜底策略
	if name == "" {
		parts := strings.Split(t.pkgID, ".")
		name = parts[len(parts)-1]
	}
	if pub == "" {
		parts := strings.Split(t.pkgID, ".")
		pub = parts[0]
	}
	if desc == "" {
		desc = shortDesc
	}
	if desc == "" {
		desc = fmt.Sprintf("%s by %s (Winget Package)", name, pub)
	}

	return &WingetCatalogItem{
		ID:            t.pkgID,
		Name:          name,
		Publisher:     pub,
		LatestVersion: t.version,
		ShortDesc:     shortDesc,
		Description:   desc,
		Homepage:      homepage,
		Moniker:       moniker,
		Tags:          tags,
		Installers:    installers,
	}
}

func applyLocaleFile(dir, fn string, name, pub, moniker, shortDesc, desc, homepage *string, tags *[]string) {
	b, err := os.ReadFile(filepath.Join(dir, fn))
	if err != nil {
		return
	}
	var m struct {
		PackageName      string   `yaml:"PackageName"`
		Publisher        string   `yaml:"Publisher"`
		Moniker          string   `yaml:"Moniker"`
		ShortDescription string   `yaml:"ShortDescription"`
		Description      string   `yaml:"Description"`
		PackageUrl       string   `yaml:"PackageUrl"`
		Tags             []string `yaml:"Tags"`
	}
	if err := yaml.Unmarshal(b, &m); err != nil {
		return
	}
	if m.PackageName != "" {
		*name = m.PackageName
	}
	if m.Publisher != "" {
		*pub = m.Publisher
	}
	if m.Moniker != "" {
		*moniker = m.Moniker
	}
	if m.ShortDescription != "" {
		*shortDesc = m.ShortDescription
	}
	if m.Description != "" {
		*desc = m.Description
	}
	if m.PackageUrl != "" && *homepage == "" {
		*homepage = m.PackageUrl
	}
	if len(m.Tags) > 0 {
		*tags = append(*tags, m.Tags...)
	}
}

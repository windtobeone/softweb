package main

import (
	"bufio"
	"compress/gzip"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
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

// DaemonStatus 服务运行态状态
type DaemonStatus struct {
	Uptime           string     `json:"uptime"`
	IsSyncing        bool       `json:"is_syncing"`
	LastSyncTime     *time.Time `json:"last_sync_time,omitempty"`
	LastSyncDuration string     `json:"last_sync_duration,omitempty"`
	NextSyncTime     time.Time  `json:"next_sync_time"`
	Commit           string     `json:"commit,omitempty"`
	TotalPackages    int        `json:"total_packages"`
	FileSizeMB       float64    `json:"file_size_mb"`
	LastError        string     `json:"last_error,omitempty"`
	Goroutines       int        `json:"goroutines"`
	MemoryAllocMB    float64    `json:"memory_alloc_mb"`
}

type pkgTarget struct {
	pkgID      string
	version    string
	versionDir string
}

type BuilderServer struct {
	repoDir    string
	outputFile string
	workers    int
	cloneURL   string
	listenAddr string
	interval   time.Duration
	adminToken string

	syncMutex    sync.Mutex
	isSyncing    atomic.Bool
	startTime    time.Time
	lastSyncTime *time.Time
	lastDuration string
	nextSyncTime time.Time
	lastCommit   string
	totalCount   int
	fileSizeMB   float64
	lastError    string
}

func main() {
	once := flag.Bool("once", false, "单次批处理模式：执行一次全量解析后立即退出")
	listenAddr := flag.String("listen", ":8080", "内置 HTTP 服务监听地址 (如 :80 或 :8080)")
	intervalStr := flag.String("interval", "2h", "定时自动同步间隔 (如 2h, 1h, 30m)")
	repoDir := flag.String("repo", "/opt/winget-repo", "微软 winget-pkgs Git 仓库目录")
	outputFile := flag.String("output", "/var/www/winget/winget.json.gz", "输出的静态 Gzip 聚合文件路径")
	workers := flag.Int("workers", 32, "并行解析协程数")
	cloneURL := flag.String("clone-url", "https://github.com/microsoft/winget-pkgs.git", "若目录不存在时的 Git 克隆地址")
	adminToken := flag.String("token", "", "可选：用于鉴权手动触发 /sync 的 Token (留空则允许免密触发)")
	flag.Parse()

	interval, err := time.ParseDuration(*intervalStr)
	if err != nil || interval < 10*time.Minute {
		interval = 2 * time.Hour
	}

	server := &BuilderServer{
		repoDir:    *repoDir,
		outputFile: *outputFile,
		workers:    *workers,
		cloneURL:   *cloneURL,
		listenAddr: *listenAddr,
		interval:   interval,
		adminToken: *adminToken,
		startTime:  time.Now(),
	}

	// 1. 如果指定了单次运行模式 (-once)，执行一次后直接退出
	if *once {
		log.Printf("🚀 [WingetBuilder] 执行单次构建模式...")
		if err := server.executeBuild(true); err != nil {
			log.Fatalf("❌ 构建失败: %v", err)
		}
		log.Printf("🎉 单次构建成功完成！")
		return
	}

	// 2. 启动常驻守护服务 (Daemon 模式)
	server.runDaemon()
}

func (s *BuilderServer) runDaemon() {
	log.Printf("==================================================================")
	log.Printf(" 🚀 微软 Winget 一体化优雅守护服务 (All-in-One Cloud Daemon)")
	log.Printf("==================================================================")
	log.Printf("📡 HTTP 监听地址: http://0.0.0.0%s", s.listenAddr)
	log.Printf("📁 微软清单仓库: %s", s.repoDir)
	log.Printf("🌐 聚合输出目标: %s", s.outputFile)
	log.Printf("⏱️ 自动轮询周期: %v", s.interval)
	log.Printf("==================================================================")

	// 尝试加载现有文件元数据
	s.loadExistingMeta()

	// 启动后台定时任务
	go s.scheduleLoop()

	// 注册 HTTP 路由
	mux := http.NewServeMux()
	mux.HandleFunc("/winget.json.gz", s.handleServeGz)
	mux.HandleFunc("/winget.json", s.handleServeGz)
	mux.HandleFunc("/winget-meta.json", s.handleServeMeta)
	mux.HandleFunc("/status", s.handleStatus)
	mux.HandleFunc("/sync", s.handleManualSync)
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"ok"}`))
	})
	mux.HandleFunc("/", s.handleRoot)

	server := &http.Server{
		Addr:         s.listenAddr,
		Handler:      corsMiddleware(mux),
		ReadTimeout:  30 * time.Second,
		WriteTimeout: 300 * time.Second,
	}

	if err := server.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		log.Fatalf("❌ HTTP 服务启动失败: %v", err)
	}
}

func (s *BuilderServer) scheduleLoop() {
	// 启动时检查：若输出文件不存在，立即在后台启动首次全量构建
	if _, err := os.Stat(s.outputFile); err != nil {
		log.Printf("💡 检测到未曾生成过静态数据包，立即启动首次初始化全量构建...")
		go func() {
			_ = s.executeBuild(true)
		}()
	}

	ticker := time.NewTicker(s.interval)
	defer ticker.Stop()

	for {
		s.nextSyncTime = time.Now().Add(s.interval)
		select {
		case <-ticker.C:
			log.Printf("⏰ 定时任务触发：开始执行周期性微软源同步与构建...")
			if err := s.executeBuild(true); err != nil {
				log.Printf("⚠️ 周期构建警告: %v", err)
			}
		}
	}
}

func (s *BuilderServer) executeBuild(gitUpdate bool) error {
	// 防重入互斥锁：绝不允许两个构建任务并发冲突
	if !s.syncMutex.TryLock() {
		return fmt.Errorf("构建任务正在进行中，已自动跳过重复请求")
	}
	defer s.syncMutex.Unlock()

	s.isSyncing.Store(true)
	defer s.isSyncing.Store(false)

	startTime := time.Now()
	log.Printf("⏳ [WingetBuilder] 正在准备同步微软官方仓库...")

	// 1. Git 准备或增量拉取
	if err := prepareRepo(s.repoDir, s.cloneURL, gitUpdate); err != nil {
		s.lastError = err.Error()
		return fmt.Errorf("git 准备失败: %w", err)
	}

	commit := getGitCommit(s.repoDir)
	s.lastCommit = commit
	log.Printf("📌 微软清单库当前 Commit: %s", commit)

	// 2. 扫描有效软件包清单
	targets, err := scanManifestTargets(s.repoDir)
	if err != nil {
		s.lastError = err.Error()
		return fmt.Errorf("扫描清单失败: %w", err)
	}
	log.Printf("📂 成功定位到 %d 款有效官方软件包，正在启动 %d 个并行协程解析...", len(targets), s.workers)

	// 3. 并行解析
	catalogItems := parseAllTargets(s.repoDir, targets, s.workers)
	parseDuration := time.Since(startTime)
	log.Printf("✅ 并发解析完成，共提取有效软件 %d 款，解析耗时: %v", len(catalogItems), parseDuration)

	// 4. 写入临时文件，避免写入中途客户端读取半包
	outDir := filepath.Dir(s.outputFile)
	_ = os.MkdirAll(outDir, 0755)

	tmpFile := s.outputFile + ".tmp"
	f, err := os.Create(tmpFile)
	if err != nil {
		s.lastError = err.Error()
		return fmt.Errorf("创建输出文件失败: %w", err)
	}

	gw, err := gzip.NewWriterLevel(f, gzip.BestCompression)
	if err != nil {
		_ = f.Close()
		s.lastError = err.Error()
		return err
	}

	encoder := json.NewEncoder(gw)
	if err := encoder.Encode(catalogItems); err != nil {
		_ = gw.Close()
		_ = f.Close()
		s.lastError = err.Error()
		return fmt.Errorf("json 编码失败: %w", err)
	}

	_ = gw.Close()
	_ = f.Close()

	// 原子重命名替换，确保客户端请求 0 中断
	_ = os.Remove(s.outputFile)
	if err := os.Rename(tmpFile, s.outputFile); err != nil {
		s.lastError = err.Error()
		return fmt.Errorf("文件重命名失败: %w", err)
	}

	fi, _ := os.Stat(s.outputFile)
	sizeMB := float64(fi.Size()) / (1024 * 1024)
	totalDuration := time.Since(startTime)

	now := time.Now()
	s.lastSyncTime = &now
	s.lastDuration = totalDuration.Round(time.Millisecond).String()
	s.totalCount = len(catalogItems)
	s.fileSizeMB = sizeMB
	s.lastError = ""

	log.Printf("🎉 构建成功！全量数据: %s (%.2f MB), 总耗时: %v", s.outputFile, sizeMB, totalDuration)

	// 5. 输出元数据概览文件
	metaPath := strings.TrimSuffix(s.outputFile, ".gz")
	metaPath = strings.TrimSuffix(metaPath, ".json") + "-meta.json"
	meta := MetaInfo{
		GeneratedAt: now.UTC(),
		Commit:      commit,
		TotalCount:  len(catalogItems),
		FileSizeMB:  sizeMB,
		Duration:    totalDuration.String(),
	}
	if metaBytes, err := json.MarshalIndent(meta, "", "  "); err == nil {
		_ = os.WriteFile(metaPath, metaBytes, 0644)
	}

	return nil
}

func (s *BuilderServer) loadExistingMeta() {
	metaPath := strings.TrimSuffix(s.outputFile, ".gz")
	metaPath = strings.TrimSuffix(metaPath, ".json") + "-meta.json"
	b, err := os.ReadFile(metaPath)
	if err != nil {
		return
	}
	var meta MetaInfo
	if err := json.Unmarshal(b, &meta); err == nil {
		s.lastSyncTime = &meta.GeneratedAt
		s.lastDuration = meta.Duration
		s.lastCommit = meta.Commit
		s.totalCount = meta.TotalCount
		s.fileSizeMB = meta.FileSizeMB
		log.Printf("📖 已载入历史元数据: 包含 %d 款软件，Commit: %s", meta.TotalCount, meta.Commit)
	}
}

// HTTP 路由处理
func (s *BuilderServer) handleServeGz(w http.ResponseWriter, r *http.Request) {
	if _, err := os.Stat(s.outputFile); err != nil {
		http.Error(w, "Winget 聚合数据包尚未生成，请稍后刷新或查看 /status", http.StatusNotFound)
		return
	}

	w.Header().Set("Content-Type", "application/gzip")
	w.Header().Set("Content-Disposition", "attachment; filename=\"winget.json.gz\"")
	w.Header().Set("Cache-Control", "public, max-age=3600")
	http.ServeFile(w, r, s.outputFile)
}

func (s *BuilderServer) handleServeMeta(w http.ResponseWriter, r *http.Request) {
	metaPath := strings.TrimSuffix(s.outputFile, ".gz")
	metaPath = strings.TrimSuffix(metaPath, ".json") + "-meta.json"
	if _, err := os.Stat(metaPath); err != nil {
		http.Error(w, "元数据概览尚未生成", http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	http.ServeFile(w, r, metaPath)
}

func (s *BuilderServer) handleStatus(w http.ResponseWriter, r *http.Request) {
	var mem runtime.MemStats
	runtime.ReadMemStats(&mem)

	st := DaemonStatus{
		Uptime:           time.Since(s.startTime).Round(time.Second).String(),
		IsSyncing:        s.isSyncing.Load(),
		LastSyncTime:     s.lastSyncTime,
		LastSyncDuration: s.lastDuration,
		NextSyncTime:     s.nextSyncTime,
		Commit:           s.lastCommit,
		TotalPackages:    s.totalCount,
		FileSizeMB:       s.fileSizeMB,
		LastError:        s.lastError,
		Goroutines:       runtime.NumGoroutine(),
		MemoryAllocMB:    float64(mem.Alloc) / (1024 * 1024),
	}

	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_ = json.NewEncoder(w).Encode(st)
}

func (s *BuilderServer) handleManualSync(w http.ResponseWriter, r *http.Request) {
	if s.adminToken != "" {
		token := r.URL.Query().Get("token")
		if token == "" {
			token = r.Header.Get("X-Admin-Token")
		}
		if token != s.adminToken {
			http.Error(w, "Unauthorized: invalid admin token", http.StatusUnauthorized)
			return
		}
	}

	if s.isSyncing.Load() {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusConflict)
		_, _ = w.Write([]byte(`{"status":"busy","message":"sync is already running"}`))
		return
	}

	go func() {
		_ = s.executeBuild(true)
	}()

	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write([]byte(`{"status":"triggered","message":"background sync started successfully"}`))
}

func (s *BuilderServer) handleRoot(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}

	// 如果客户端要求 JSON，返回 status
	if strings.Contains(r.Header.Get("Accept"), "application/json") {
		s.handleStatus(w, r)
		return
	}

	// 浏览器直接访问展示极简现代化仪表盘
	lastTimeStr := "尚未同步"
	if s.lastSyncTime != nil {
		lastTimeStr = s.lastSyncTime.Format("2006-01-02 15:04:05 UTC")
	}

	statusBadge := "<span style='background:#10b981;color:#fff;padding:3px 8px;border-radius:999px;font-size:12px;'>🟢 运行就绪 (Idle)</span>"
	if s.isSyncing.Load() {
		statusBadge = "<span style='background:#f59e0b;color:#fff;padding:3px 8px;border-radius:999px;font-size:12px;'>⏳ 正在同步中...</span>"
	}

	html := fmt.Sprintf(`<!DOCTYPE html>
<html lang="zh-CN">
<head>
  <meta charset="UTF-8">
  <title>Winget 微软源云端聚合分发服务</title>
  <style>
    body { font-family: -apple-system, BlinkMacSystemFont, "Segoe UI", Roboto, sans-serif; background: #0f172a; color: #f8fafc; padding: 40px 20px; display: flex; justify-content: center; }
    .card { background: #1e293b; border: 1px solid #334155; border-radius: 12px; width: 100%%; max-width: 650px; padding: 28px; box-shadow: 0 10px 25px rgba(0,0,0,0.5); }
    h1 { font-size: 20px; margin-top: 0; display: flex; align-items: center; justify-content: space-between; border-bottom: 1px solid #334155; padding-bottom: 16px; }
    .item { display: flex; justify-content: space-between; padding: 10px 0; border-bottom: 1px solid #1e293b; font-size: 14px; }
    .label { color: #94a3b8; }
    .val { font-family: monospace; font-weight: bold; }
    .btn-group { margin-top: 24px; display: flex; gap: 12px; }
    .btn { padding: 10px 18px; border-radius: 6px; font-weight: bold; text-decoration: none; font-size: 14px; display: inline-flex; align-items: center; gap: 6px; cursor: pointer; border: none; }
    .btn-primary { background: #3b82f6; color: #fff; }
    .btn-primary:hover { background: #2563eb; }
    .btn-sec { background: #334155; color: #cbd5e1; }
    .btn-sec:hover { background: #475569; }
    .code-box { background: #090d16; padding: 12px; border-radius: 6px; font-family: monospace; font-size: 12px; color: #38bdf8; word-break: break-all; margin-top: 16px; }
  </style>
</head>
<body>
  <div class="card">
    <h1>
      <span>🚀 Winget 云端聚合服务</span>
      %s
    </h1>
    <div class="item"><span class="label">软件收录总量:</span><span class="val" style="color:#38bdf8;font-size:16px;">%d 款</span></div>
    <div class="item"><span class="label">静态文件体积:</span><span class="val">%.2f MB (Gzip 压缩)</span></div>
    <div class="item"><span class="label">微软 Git Commit:</span><span class="val" title="%s">%s</span></div>
    <div class="item"><span class="label">最近成功同步:</span><span class="val">%s</span></div>
    <div class="item"><span class="label">最近同步耗时:</span><span class="val">%s</span></div>
    <div class="item"><span class="label">下次定时同步:</span><span class="val">%s</span></div>
    <div class="item"><span class="label">服务连续运行:</span><span class="val">%s</span></div>

    <div class="code-box">客户端配置: api_url: "http://&lt;本服务器IP&gt;:%s/winget.json.gz"</div>

    <div class="btn-group">
      <a class="btn btn-primary" href="/winget.json.gz" download>📥 下载静态聚合包 (.gz)</a>
      <a class="btn btn-sec" href="/status" target="_blank">🔍 查看运行状态 (JSON)</a>
      <button class="btn btn-sec" onclick="triggerSync()">🔄 手动触发一次构建</button>
    </div>
  </div>
  <script>
    function triggerSync() {
      fetch('/sync', {method: 'POST'}).then(r => r.json()).then(data => {
        alert(data.message || data.status);
        setTimeout(() => location.reload(), 1500);
      }).catch(e => alert('请求失败: ' + e));
    }
  </script>
</body>
</html>`,
		statusBadge,
		s.totalCount,
		s.fileSizeMB,
		s.lastCommit,
		truncateStr(s.lastCommit, 12),
		lastTimeStr,
		s.lastDuration,
		s.nextSyncTime.Format("15:04:05"),
		time.Since(s.startTime).Round(time.Second).String(),
		strings.TrimPrefix(s.listenAddr, ":"),
	)

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write([]byte(html))
}

func corsMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
		w.Header().Set("Access-Control-Allow-Headers", "*")
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusOK)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func truncateStr(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "..."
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

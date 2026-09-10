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
	"strconv"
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

// LogEntry 实时日志条目
type LogEntry struct {
	Time string `json:"time"`
	Text string `json:"text"`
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
	ServerTime       time.Time  `json:"server_time"`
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

	logMu sync.RWMutex
	logs  []LogEntry
}

// cstZone 显式固定中国标准时间 (UTC+8 / Asia/Shanghai)
// 无论 VPS 系统本身处于何种时区，均强制保证日志时间与控制台显示为北京时间
var cstZone = time.FixedZone("CST", 8*3600)

func init() {
	time.Local = cstZone
}

func (s *BuilderServer) appendLog(format string, a ...interface{}) {
	msg := fmt.Sprintf(format, a...)
	now := time.Now().In(cstZone)
	log.Println(msg)

	s.logMu.Lock()
	defer s.logMu.Unlock()
	s.logs = append(s.logs, LogEntry{
		Time: now.Format("15:04:05"),
		Text: msg,
	})
	if len(s.logs) > 500 {
		s.logs = s.logs[len(s.logs)-500:]
	}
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

	s.appendLog("🚀 微软 Winget 一体化优雅守护服务已成功启动！")
	s.appendLog("📡 HTTP 监听地址: http://0.0.0.0%s", s.listenAddr)
	s.appendLog("📁 清单仓库: %s | 目标文件: %s", s.repoDir, s.outputFile)
	s.appendLog("⏱️ 定时轮询周期: %v", s.interval)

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
	mux.HandleFunc("/logs", s.handleServeLogs)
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
		s.appendLog("💡 检测到未曾生成过静态数据包，立即启动首次初始化全量构建...")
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
			s.appendLog("⏰ 定时任务触发：开始执行周期性微软源同步与构建...")
			if err := s.executeBuild(true); err != nil {
				s.appendLog("⚠️ 周期构建警告: %v", err)
			}
		}
	}
}

func (s *BuilderServer) executeBuild(gitUpdate bool) error {
	// 防重入互斥锁：绝不允许两个构建任务并发冲突
	if !s.syncMutex.TryLock() {
		s.appendLog("⚠️ 构建任务正在进行中，已自动跳过重复请求")
		return fmt.Errorf("构建任务正在进行中，已自动跳过重复请求")
	}
	defer s.syncMutex.Unlock()

	s.isSyncing.Store(true)
	defer s.isSyncing.Store(false)

	startTime := time.Now()
	s.appendLog("⏳ [WingetBuilder] 开始执行微软官方源全量同步与构建...")

	// 1. Git 准备或增量拉取
	if err := s.prepareRepo(gitUpdate); err != nil {
		s.lastError = err.Error()
		s.appendLog("❌ Git 准备失败: %v", err)
		return fmt.Errorf("git 准备失败: %w", err)
	}

	commit := s.getGitCommit()
	s.lastCommit = commit
	s.appendLog("📌 微软清单库当前 Commit: %s", commit)

	// 2. 扫描有效软件包清单
	s.appendLog("📂 正在扫描微软官方清单目录 (ls-files manifests)...")
	targets, err := scanManifestTargets(s.repoDir)
	if err != nil {
		s.lastError = err.Error()
		s.appendLog("❌ 扫描清单失败: %v", err)
		return fmt.Errorf("扫描清单失败: %w", err)
	}
	s.appendLog("📂 成功定位到 %d 款有效官方软件包，启动 %d 个并行协程解析...", len(targets), s.workers)

	// 3. 并行解析
	catalogItems := parseAllTargets(s.repoDir, targets, s.workers, func(done, total int64) {
		pct := float64(done) / float64(total) * 100
		s.appendLog("⚙️ 解析进度: %d / %d (%.1f%%)...", done, total, pct)
	})
	parseDuration := time.Since(startTime)
	s.appendLog("✅ 并发解析完成，共提取有效软件 %d 款，耗时: %v", len(catalogItems), parseDuration.Round(time.Millisecond))

	// 4. 写入临时文件，避免写入中途客户端读取半包
	outDir := filepath.Dir(s.outputFile)
	_ = os.MkdirAll(outDir, 0755)

	tmpFile := s.outputFile + ".tmp"
	f, err := os.Create(tmpFile)
	if err != nil {
		s.lastError = err.Error()
		s.appendLog("❌ 创建输出文件失败: %v", err)
		return fmt.Errorf("创建输出文件失败: %w", err)
	}

	gw, err := gzip.NewWriterLevel(f, gzip.BestCompression)
	if err != nil {
		_ = f.Close()
		s.lastError = err.Error()
		s.appendLog("❌ gzip 初始化失败: %v", err)
		return err
	}

	s.appendLog("📦 正在对聚合数据进行 Gzip 最高级别压缩写入...")
	encoder := json.NewEncoder(gw)
	if err := encoder.Encode(catalogItems); err != nil {
		_ = gw.Close()
		_ = f.Close()
		s.lastError = err.Error()
		s.appendLog("❌ JSON 编码失败: %v", err)
		return fmt.Errorf("json 编码失败: %w", err)
	}

	_ = gw.Close()
	_ = f.Close()

	// 原子重命名替换，确保客户端请求 0 中断
	_ = os.Remove(s.outputFile)
	if err := os.Rename(tmpFile, s.outputFile); err != nil {
		s.lastError = err.Error()
		s.appendLog("❌ 文件重命名失败: %v", err)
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

	s.appendLog("🎉 构建大获成功！全量数据: %s (%.2f MB)，总耗时: %v", s.outputFile, sizeMB, totalDuration.Round(time.Millisecond))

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
		s.appendLog("📖 已载入历史元数据: 包含 %d 款软件，Commit: %s", meta.TotalCount, meta.Commit)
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
		ServerTime:       time.Now().In(cstZone),
	}

	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_ = json.NewEncoder(w).Encode(st)
}

func (s *BuilderServer) handleServeLogs(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	s.logMu.RLock()
	defer s.logMu.RUnlock()

	offset := 0
	if offsetStr := r.URL.Query().Get("offset"); offsetStr != "" {
		if val, err := strconv.Atoi(offsetStr); err == nil && val >= 0 {
			offset = val
		}
	}

	total := len(s.logs)
	var slice []LogEntry
	if offset < total {
		slice = s.logs[offset:]
	} else {
		slice = []LogEntry{}
	}

	_ = json.NewEncoder(w).Encode(map[string]interface{}{
		"total":      total,
		"logs":       slice,
		"is_syncing": s.isSyncing.Load(),
	})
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

	s.appendLog("📥 收到外部手动同步请求，正在启动后台全量构建...")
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

	const html = `<!DOCTYPE html>
<html lang="zh-CN">
<head>
  <meta charset="UTF-8">
  <meta name="viewport" content="width=device-width, initial-scale=1.0">
  <title>Winget 微软源云端聚合分发服务</title>
  <style>
    * { box-sizing: border-box; }
    body {
      font-family: -apple-system, BlinkMacSystemFont, "Segoe UI", Roboto, "Helvetica Neue", Arial, sans-serif;
      background: #0b1120;
      color: #f1f5f9;
      margin: 0;
      padding: 30px 16px;
      display: flex;
      justify-content: center;
    }
    .container {
      width: 100%;
      max-width: 780px;
    }
    .card {
      background: #1e293b;
      border: 1px solid #334155;
      border-radius: 12px;
      padding: 26px 30px;
      box-shadow: 0 16px 36px rgba(0, 0, 0, 0.45);
    }
    .header {
      display: flex;
      align-items: center;
      justify-content: space-between;
      border-bottom: 1px solid #334155;
      padding-bottom: 16px;
      margin-bottom: 16px;
    }
    .header h1 {
      font-size: 19px;
      font-weight: 700;
      margin: 0;
      display: flex;
      align-items: center;
      gap: 8px;
    }
    .badge {
      display: inline-flex;
      align-items: center;
      gap: 6px;
      padding: 4px 12px;
      border-radius: 9999px;
      font-size: 12px;
      font-weight: 600;
      transition: all 0.3s ease;
    }
    .badge-idle { background: #065f46; color: #34d399; border: 1px solid #059669; }
    .badge-syncing { background: #78350f; color: #fbbf24; border: 1px solid #d97706; animation: pulse 2s infinite; }
    @keyframes pulse {
      0%, 100% { opacity: 1; }
      50% { opacity: 0.55; }
    }
    .item {
      display: flex;
      justify-content: space-between;
      align-items: center;
      padding: 10px 0;
      border-bottom: 1px solid #273549;
      font-size: 14px;
    }
    .item:last-of-type { border-bottom: none; }
    .label { color: #94a3b8; }
    .val { font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace; font-weight: 600; }
    .val-highlight { color: #38bdf8; font-size: 16px; }
    .code-box {
      background: #090e1a;
      border: 1px solid #1e293b;
      padding: 12px 14px;
      border-radius: 6px;
      font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
      font-size: 12.5px;
      color: #38bdf8;
      word-break: break-all;
      margin-top: 18px;
      display: flex;
      align-items: center;
      justify-content: space-between;
    }
    .btn-group {
      margin-top: 20px;
      display: flex;
      gap: 12px;
      flex-wrap: wrap;
    }
    .btn {
      padding: 10px 18px;
      border-radius: 6px;
      font-weight: 600;
      text-decoration: none;
      font-size: 13.5px;
      display: inline-flex;
      align-items: center;
      gap: 6px;
      cursor: pointer;
      border: none;
      transition: all 0.15s ease;
    }
    .btn-primary { background: #2563eb; color: #fff; }
    .btn-primary:hover { background: #1d4ed8; }
    .btn-sec { background: #334155; color: #e2e8f0; }
    .btn-sec:hover { background: #475569; }
    .btn-accent { background: #0284c7; color: #fff; }
    .btn-accent:hover { background: #0369a1; }
    .btn-accent:disabled { background: #475569; color: #94a3b8; cursor: not-allowed; opacity: 0.8; }

    /* 终端窗口样式 */
    .terminal-card {
      margin-top: 24px;
      background: #070c14;
      border: 1px solid #1e293b;
      border-radius: 8px;
      overflow: hidden;
      box-shadow: inset 0 2px 8px rgba(0,0,0,0.6);
    }
    .terminal-header {
      background: #0f172a;
      padding: 9px 14px;
      display: flex;
      justify-content: space-between;
      align-items: center;
      border-bottom: 1px solid #1e293b;
      font-size: 12px;
      color: #94a3b8;
    }
    .terminal-title {
      font-weight: 600;
      display: flex;
      align-items: center;
      gap: 6px;
      color: #e2e8f0;
    }
    .terminal-actions {
      display: flex;
      align-items: center;
      gap: 12px;
    }
    .terminal-actions label {
      cursor: pointer;
      display: flex;
      align-items: center;
      gap: 4px;
      user-select: none;
    }
    .terminal-actions button {
      background: #1e293b;
      border: 1px solid #334155;
      color: #94a3b8;
      border-radius: 4px;
      padding: 3px 8px;
      font-size: 11px;
      cursor: pointer;
    }
    .terminal-actions button:hover { background: #334155; color: #f1f5f9; }
    .terminal-body {
      padding: 12px 14px;
      height: 250px;
      overflow-y: auto;
      font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, "Liberation Mono", "Courier New", monospace;
      font-size: 12px;
      line-height: 1.65;
      color: #cbd5e1;
      white-space: pre-wrap;
      word-break: break-all;
    }
    .terminal-body::-webkit-scrollbar { width: 6px; }
    .terminal-body::-webkit-scrollbar-thumb { background: #334155; border-radius: 3px; }
    .terminal-body::-webkit-scrollbar-track { background: #070c14; }
    .log-line { display: block; margin-bottom: 3px; }
    .log-time { color: #64748b; margin-right: 8px; }
    .log-ok { color: #34d399; font-weight: 500; }
    .log-info { color: #38bdf8; }
    .log-warn { color: #fbbf24; }
    .log-err { color: #f87171; font-weight: 600; }
  </style>
</head>
<body>
  <div class="container">
    <div class="card">
      <div class="header">
        <h1>🚀 Winget 云端聚合服务</h1>
        <span class="badge badge-idle" id="statusBadge">🟢 运行就绪 (Idle)</span>
      </div>

      <div class="item">
        <span class="label">软件收录总量:</span>
        <span class="val val-highlight" id="valTotal">-- 款</span>
      </div>
      <div class="item">
        <span class="label">静态文件体积:</span>
        <span class="val" id="valSize">-- MB (Gzip 压缩)</span>
      </div>
      <div class="item">
        <span class="label">微软 Git Commit:</span>
        <span class="val" id="valCommit">--</span>
      </div>
      <div class="item">
        <span class="label">最近成功同步:</span>
        <span class="val" id="valLastSync">--</span>
      </div>
      <div class="item">
        <span class="label">最近同步耗时:</span>
        <span class="val" id="valDuration">--</span>
      </div>
      <div class="item">
        <span class="label">下次定时同步:</span>
        <span class="val" id="valNextSync">--</span>
      </div>
      <div class="item">
        <span class="label">服务连续运行:</span>
        <span class="val" id="valUptime">--</span>
      </div>

      <div class="code-box">
        <span>客户端配置: <span id="clientConfig" style="user-select:all;">api_url: ""</span></span>
      </div>

      <div class="btn-group">
        <a class="btn btn-primary" href="/winget.json.gz" download>📥 下载静态聚合包 (.gz)</a>
        <a class="btn btn-sec" href="/status" target="_blank">🔍 运行状态 (JSON)</a>
        <button class="btn btn-accent" id="btnSync" onclick="triggerSync()">🔄 手动触发一次构建</button>
      </div>

      <!-- 终端控制台 -->
      <div class="terminal-card">
        <div class="terminal-header">
          <span class="terminal-title">🖥️ 构建实时流水日志 (Live Console)</span>
          <div class="terminal-actions">
            <label><input type="checkbox" id="chkAutoScroll" checked> 自动滚屏</label>
            <button onclick="clearLogs()">清空窗口</button>
          </div>
        </div>
        <div class="terminal-body" id="terminalBody"></div>
      </div>
    </div>
  </div>

  <script>
    let currentOffset = 0;
    let isCurrentlySyncing = false;
    let nextSyncUtc = null;
    let pollTimer = null;

    document.getElementById('clientConfig').innerText = 'api_url: "' + window.location.origin + '/winget.json.gz"';

    function formatLocalDateTime(utcStr) {
      if (!utcStr) return '尚未同步';
      const d = new Date(utcStr);
      if (isNaN(d.getTime())) return utcStr;
      const pad = n => String(n).padStart(2, '0');
      return d.getFullYear() + '-' + pad(d.getMonth()+1) + '-' + pad(d.getDate()) + ' ' + pad(d.getHours()) + ':' + pad(d.getMinutes()) + ':' + pad(d.getSeconds());
    }

    function updateCountdown() {
      const elem = document.getElementById('valNextSync');
      if (!elem || !nextSyncUtc) return;
      const target = new Date(nextSyncUtc);
      const now = new Date();
      const diffSec = Math.floor((target - now) / 1000);
      const timeStr = formatLocalDateTime(nextSyncUtc);
      if (diffSec <= 0) {
        elem.innerText = timeStr + ' (即将执行)';
        return;
      }
      const h = Math.floor(diffSec / 3600);
      const m = Math.floor((diffSec % 3600) / 60);
      const s = diffSec % 60;
      let countdownText = '';
      if (h > 0) countdownText += h + ' 小时 ';
      countdownText += m + ' 分钟 ' + s + ' 秒后';
      elem.innerText = timeStr + ' (约 ' + countdownText + ')';
    }

    setInterval(updateCountdown, 1000);

    function escapeHtml(str) {
      return str.replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;');
    }

    function appendLogs(logs) {
      const body = document.getElementById('terminalBody');
      const autoScroll = document.getElementById('chkAutoScroll').checked;
      for (let i = 0; i < logs.length; i++) {
        const item = logs[i];
        const div = document.createElement('div');
        div.className = 'log-line';
        let cls = 'log-info';
        if (item.text.includes('🎉') || item.text.includes('✅') || item.text.includes('成功')) {
          cls = 'log-ok';
        } else if (item.text.includes('⚠️') || item.text.includes('警告')) {
          cls = 'log-warn';
        } else if (item.text.includes('❌') || item.text.includes('失败')) {
          cls = 'log-err';
        }
        div.innerHTML = '<span class="log-time">[' + item.time + ']</span><span class="' + cls + '">' + escapeHtml(item.text) + '</span>';
        body.appendChild(div);
      }
      if (autoScroll && logs.length > 0) {
        body.scrollTop = body.scrollHeight;
      }
    }

    function clearLogs() {
      document.getElementById('terminalBody').innerHTML = '';
    }

    async function fetchStatusAndLogs() {
      try {
        const [stRes, logRes] = await Promise.all([
          fetch('/status'),
          fetch('/logs?offset=' + currentOffset)
        ]);
        if (stRes.ok) {
          const st = await stRes.json();
          updateDashboard(st);
        }
        if (logRes.ok) {
          const logData = await logRes.json();
          if (logData.logs && logData.logs.length > 0) {
            appendLogs(logData.logs);
          }
          currentOffset = logData.total;
          isCurrentlySyncing = logData.is_syncing;
        }
      } catch (e) {
        console.error('Fetch error:', e);
      } finally {
        const delay = isCurrentlySyncing ? 1000 : 3000;
        pollTimer = setTimeout(fetchStatusAndLogs, delay);
      }
    }

    function updateDashboard(st) {
      document.getElementById('valTotal').innerText = (st.total_packages || 0).toLocaleString() + ' 款';
      document.getElementById('valSize').innerText = (st.file_size_mb || 0).toFixed(2) + ' MB (Gzip 压缩)';
      document.getElementById('valCommit').innerText = st.commit ? st.commit.substring(0, 12) : 'unknown';
      document.getElementById('valCommit').title = st.commit || '';
      document.getElementById('valLastSync').innerText = formatLocalDateTime(st.last_sync_time);
      document.getElementById('valDuration').innerText = st.last_sync_duration || '未知';
      document.getElementById('valUptime').innerText = st.uptime || '刚刚启动';

      nextSyncUtc = st.next_sync_time;
      updateCountdown();

      const badge = document.getElementById('statusBadge');
      const btn = document.getElementById('btnSync');
      if (st.is_syncing) {
        badge.className = 'badge badge-syncing';
        badge.innerHTML = '⏳ 正在同步构建中...';
        btn.disabled = true;
        btn.innerText = '⏳ 构建进行中...';
      } else {
        badge.className = 'badge badge-idle';
        badge.innerHTML = '🟢 运行就绪 (Idle)';
        btn.disabled = false;
        btn.innerText = '🔄 手动触发一次构建';
      }
    }

    async function triggerSync() {
      const btn = document.getElementById('btnSync');
      btn.disabled = true;
      btn.innerText = '⏳ 正在发起...';
      try {
        const res = await fetch('/sync', { method: 'POST' });
        const data = await res.json();
        if (!res.ok && res.status !== 200) {
          alert(data.message || '触发失败');
        }
      } catch (err) {
        alert('请求失败: ' + err);
      }
      clearTimeout(pollTimer);
      fetchStatusAndLogs();
    }

    fetchStatusAndLogs();
  </script>
</body>
</html>`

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

func (s *BuilderServer) prepareRepo(gitUpdate bool) error {
	gitDir := filepath.Join(s.repoDir, ".git")
	if _, err := os.Stat(gitDir); err != nil {
		s.appendLog("⏳ 目标目录无 Git 仓库，正在浅克隆 %s (depth=1)...", s.cloneURL)
		_ = os.MkdirAll(s.repoDir, 0755)
		cmd := exec.Command("git", "clone", "--depth=1", s.cloneURL, s.repoDir)
		out, err := cmd.CombinedOutput()
		if err != nil {
			return fmt.Errorf("%v: %s", err, string(out))
		}
		s.appendLog("✅ 微软 Git 仓库克隆完成！")
		return nil
	}

	if gitUpdate {
		s.appendLog("⏳ 正在执行 git fetch --depth=1 检查微软源更新...")
		fetchCmd := exec.Command("git", "-C", s.repoDir, "fetch", "--no-tags", "--depth=1", "origin", "master")
		if out, err := fetchCmd.CombinedOutput(); err != nil {
			s.appendLog("⚠️ git fetch 提示: %s (继续使用本地已有清单)", strings.TrimSpace(string(out)))
			return nil
		}
		resetCmd := exec.Command("git", "-C", s.repoDir, "reset", "--hard", "FETCH_HEAD")
		if out, err := resetCmd.CombinedOutput(); err != nil {
			s.appendLog("⚠️ git reset 提示: %s", strings.TrimSpace(string(out)))
			return nil
		}
		s.appendLog("✅ 微软 Git 仓库已同步到最新提交！")
	}

	return nil
}

func (s *BuilderServer) getGitCommit() string {
	cmd := exec.Command("git", "-C", s.repoDir, "rev-parse", "HEAD")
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

func parseAllTargets(repoDir string, targets []pkgTarget, workers int, onProgress func(done, total int64)) []*WingetCatalogItem {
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
				if c%2500 == 0 || c == total {
					if onProgress != nil {
						onProgress(c, total)
					}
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

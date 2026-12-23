package fetcher

import (
	"context"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)
// getGitExecutable 智能探测可用的 Git 命令路径
// 优先寻找本地携带的便携式 MinGit (./tools/git/cmd/git.exe)，未找到再自动降级为系统环境变量中的 git
func getGitExecutable() string {
	// 1. 尝试从当前正在运行的 softweb.exe 所在目录探测
	if execPath, err := os.Executable(); err == nil {
		execDir := filepath.Dir(execPath)
		candidates := []string{
			filepath.Join(execDir, "tools", "git", "cmd", "git.exe"),
			filepath.Join(execDir, "tools", "git", "bin", "git.exe"),
			filepath.Join(execDir, "bin", "git", "cmd", "git.exe"),
			filepath.Join(execDir, "bin", "git", "bin", "git.exe"),
		}
		for _, cand := range candidates {
			if fi, err := os.Stat(cand); err == nil && !fi.IsDir() {
				return cand
			}
		}
	}

	// 2. 尝试从当前工作目录探测
	if wd, err := os.Getwd(); err == nil {
		candidates := []string{
			filepath.Join(wd, "tools", "git", "cmd", "git.exe"),
			filepath.Join(wd, "tools", "git", "bin", "git.exe"),
			filepath.Join(wd, "bin", "git", "cmd", "git.exe"),
			filepath.Join(wd, "bin", "git", "bin", "git.exe"),
		}
		for _, cand := range candidates {
			if fi, err := os.Stat(cand); err == nil && !fi.IsDir() {
				return cand
			}
		}
	}

	// 3. 自动探测系统环境变量 PATH 中的 git (跨平台自动支持 git / git.exe)
	if p, err := exec.LookPath("git"); err == nil && p != "" {
		return p
	}

	return "git"
}

func getGitCommit(ctx context.Context, gitExe, cacheDir, ref string) string {
	cmd := exec.CommandContext(ctx, gitExe, "-c", "safe.directory=*", "-C", cacheDir, "rev-parse", ref)
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// cleanDirectoryContents removes all entries inside dir without removing dir itself
// (safe even when dir is a pre-created directory or container mount point).
func cleanDirectoryContents(dir string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	for _, entry := range entries {
		if rmErr := os.RemoveAll(filepath.Join(dir, entry.Name())); rmErr != nil {
			return rmErr
		}
	}
	return nil
}

// isHealthyWingetGitRepo returns true only if cacheDir has .git, manifests/, and a valid HEAD commit.
func isHealthyWingetGitRepo(ctx context.Context, gitExe, cacheDir string) (bool, string) {
	gitDir := filepath.Join(cacheDir, ".git")
	fi, err := os.Stat(gitDir)
	if err != nil || !fi.IsDir() {
		return false, ""
	}
	manifestsDir := filepath.Join(cacheDir, "manifests")
	mfi, merr := os.Stat(manifestsDir)
	if merr != nil || !mfi.IsDir() {
		return false, ""
	}
	head := getGitCommit(ctx, gitExe, cacheDir, "HEAD")
	if head == "" {
		return false, ""
	}
	return true, head
}

func summarizeGitOutput(raw []byte) string {
	s := strings.TrimSpace(string(raw))
	if len(s) > 400 {
		s = s[len(s)-400:]
	}
	return strings.ReplaceAll(s, "\r", "")
}

func extractPkgIDFromManifestPath(relPath string) string {
	if !strings.HasSuffix(relPath, ".yaml") && !strings.HasSuffix(relPath, ".yml") {
		return ""
	}
	base := filepath.Base(relPath)
	if strings.HasPrefix(base, ".") {
		return ""
	}
	base = strings.TrimSuffix(base, ".yaml")
	base = strings.TrimSuffix(base, ".yml")
	if idx := strings.Index(base, ".installer"); idx != -1 {
		base = base[:idx]
	} else if idx := strings.Index(base, ".locale"); idx != -1 {
		base = base[:idx]
	}
	base = strings.TrimSpace(base)
	if !strings.Contains(base, ".") {
		return ""
	}
	return base
}

func getRemoteCommit(ctx context.Context, gitExe, cacheDir, repoURL string, proxy string) string {
	probeCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	cmd := exec.CommandContext(probeCtx, gitExe, "-c", "safe.directory=*", "-C", cacheDir, "ls-remote", "--heads", "origin", "master")
	if proxy != "" {
		cmd.Env = append(os.Environ(),
			fmt.Sprintf("HTTP_PROXY=%s", proxy),
			fmt.Sprintf("HTTPS_PROXY=%s", proxy),
			fmt.Sprintf("http_proxy=%s", proxy),
			fmt.Sprintf("https_proxy=%s", proxy),
		)
	}
	out, err := cmd.Output()
	if err != nil {
		// 回退使用直连 repoURL 探测
		cmd2 := exec.CommandContext(probeCtx, gitExe, "ls-remote", "--heads", repoURL, "master")
		if proxy != "" {
			cmd2.Env = cmd.Env
		}
		out2, err2 := cmd2.Output()
		if err2 != nil {
			return ""
		}
		out = out2
	}

	fields := strings.Fields(string(out))
	if len(fields) > 0 && len(fields[0]) == 40 {
		return fields[0]
	}
	return ""
}

// updateGitRepo 执行 Git 浅克隆或增量拉取，并返回更新前后的 Commit Hash
func (f *WingetFetcher) updateGitRepo(ctx context.Context) (string, string, error) {
	f.cfg.RLock()
	cacheDir := f.cfg.Sources.Winget.CacheDir
	repoURL := f.cfg.Sources.Winget.RepoURL
	proxy := f.cfg.Sync.Proxy
	f.cfg.RUnlock()

	if repoURL == "" {
		repoURL = "https://github.com/microsoft/winget-pkgs.git"
	}

	gitExe := getGitExecutable()
	probeCtx, probeCancel := context.WithTimeout(ctx, 15*time.Second)
	hasHealthyGit, oldCommit := isHealthyWingetGitRepo(probeCtx, gitExe, cacheDir)
	probeCancel()

	// Detect broken/partial .git or stray files left over from an interrupted clone and self-heal
	if !hasHealthyGit {
		if entries, readErr := os.ReadDir(cacheDir); readErr == nil && len(entries) > 0 {
			LogProgress("⚠️ [WingetFetcher] 检测到缓存目录存在中断残留或不完整 Git 仓库，正在自动清理并重建...")
			if cleanErr := cleanDirectoryContents(cacheDir); cleanErr != nil {
				return "", "", fmt.Errorf("failed to clean incomplete winget cache dir %s: %w", cacheDir, cleanErr)
			}
		}
	}

	var gitEnv []string
	if proxy != "" {
		gitEnv = append(os.Environ(),
			fmt.Sprintf("HTTP_PROXY=%s", proxy),
			fmt.Sprintf("HTTPS_PROXY=%s", proxy),
			fmt.Sprintf("http_proxy=%s", proxy),
			fmt.Sprintf("https_proxy=%s", proxy),
		)
	}

	var newCommit string
	if hasHealthyGit {
		timeoutCtx, cancel := context.WithTimeout(ctx, 180*time.Second)
		defer cancel()

		LogProgress("📡 [WingetFetcher] 正在执行轻量级远端 Commit 探针探测微软官方仓库最新提交...")
		remoteCommit := getRemoteCommit(timeoutCtx, gitExe, cacheDir, repoURL, proxy)
		if remoteCommit != "" && remoteCommit == oldCommit {
			shortHash := oldCommit
			if len(shortHash) > 8 {
				shortHash = shortHash[:8]
			}
			LogProgress("⚡ [WingetFetcher] 远端探针检测完毕：本地已是微软官方最新提交 [%s]，无需重复拉取！", shortHash)
			return oldCommit, oldCommit, nil
		}
		if remoteCommit != "" {
			oldShort := oldCommit
			if len(oldShort) > 8 {
				oldShort = oldShort[:8]
			}
			remShort := remoteCommit
			if len(remShort) > 8 {
				remShort = remShort[:8]
			}
			LogProgress("⏳ [WingetFetcher] 远端探针检测到微软官方有新提交 [%s -> %s]，正在高速同步...", oldShort, remShort)
		}

		LogProgress("⏳ [WingetFetcher] 正在执行 Git 增量拉取微软官方仓库最新提交 (depth=1)...")
		fetchCmd := exec.CommandContext(timeoutCtx, gitExe, "-c", "safe.directory=*", "-C", cacheDir, "fetch", "--no-tags", "--no-recurse-submodules", "--depth=1", "origin", "master")
		if len(gitEnv) > 0 {
			fetchCmd.Env = gitEnv
		}
		if output, err := fetchCmd.CombinedOutput(); err != nil {
			errSummary := summarizeGitOutput(output)
			log.Printf("[WingetFetcher] Git fetch warning: %v (output: %s)", err, errSummary)
			LogProgress("⚠️ [WingetFetcher] Git 增量拉取失败 (%v: %s)，将继续基于本地已有清单库同步", err, errSummary)
			return oldCommit, oldCommit, nil
		}

		resetCmd := exec.CommandContext(timeoutCtx, gitExe, "-c", "safe.directory=*", "-C", cacheDir, "reset", "--hard", "FETCH_HEAD")
		if output, err := resetCmd.CombinedOutput(); err != nil {
			log.Printf("[WingetFetcher] Git reset warning: %v (output: %s)", err, summarizeGitOutput(output))
		}
		newCommit = getGitCommit(timeoutCtx, gitExe, cacheDir, "HEAD")
	} else {
		cloneCtx, cancel := context.WithTimeout(ctx, 5*time.Minute)
		defer cancel()

		LogProgress(fmt.Sprintf("⏳ [WingetFetcher] 首次同步：正在通过 Git [%s] 浅克隆微软 winget-pkgs 官方仓库 (depth=1)...", filepath.Base(gitExe)))
		if err := os.MkdirAll(cacheDir, 0755); err != nil {
			return "", "", fmt.Errorf("failed to create winget cache dir: %w", err)
		}
		cmd := exec.CommandContext(cloneCtx, gitExe, "-c", "safe.directory=*", "clone", "--depth=1", repoURL, cacheDir)
		if len(gitEnv) > 0 {
			cmd.Env = gitEnv
		}
		output, err := cmd.CombinedOutput()
		if err != nil {
			errSummary := summarizeGitOutput(output)
			// Clean partial .git leftovers so subsequent runs don't mistake it for a valid repo
			_ = cleanDirectoryContents(cacheDir)
			return "", "", fmt.Errorf("git clone failed: %v (%s)", err, errSummary)
		}
		newCommit = getGitCommit(cloneCtx, gitExe, cacheDir, "HEAD")
	}

	LogProgress("✅ [WingetFetcher] 微软 winget-pkgs 官方清单库增量拉取成功！")
	return oldCommit, newCommit, nil
}


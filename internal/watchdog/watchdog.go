package watchdog

import (
	"log"
	"os"
	"path/filepath"

	"softweb/internal/config"
	"softweb/internal/database"
)

// RecoverStartupState 启动时自愈看门狗：扫描并自动修复因断电、崩溃等意外中断的任务与锁状态
func RecoverStartupState(db *database.DB, cfg *config.Config) {
	if db == nil {
		return
	}

	log.Println("[Watchdog] 🛡️ 启动自愈看门狗正在巡检未完成任务与死锁状态...")

	// 1. 自愈同步执行状态表 (tool_sync_state) 与订阅状态表 (tool_sync_subscription)
	var syncRecovered int64 = 0
	if res1, err := db.Exec(`
		UPDATE tool_sync_state
		SET status = 'INTERRUPTED',
		    error_message = '服务意外重启中断，已由启动看门狗自动解锁并标记自愈'
		WHERE UPPER(status) = 'RUNNING'
	`); err == nil && res1 != nil {
		n, _ := res1.RowsAffected()
		syncRecovered += n
	}
	if resSub, err := db.Exec(`
		UPDATE tool_sync_subscription
		SET last_sync_status = 'INTERRUPTED',
		    error_msg = '服务意外重启中断，已由启动看门狗自动重置状态'
		WHERE UPPER(last_sync_status) IN ('RUNNING', 'SYNCING')
	`); err == nil && resSub != nil {
		n, _ := resSub.RowsAffected()
		syncRecovered += n
	}

	// 2. 自愈官方大盘元数据采集日志 (tool_catalog_sync_log)
	res2, err := db.Exec(`
		UPDATE tool_catalog_sync_log 
		SET status = 'interrupted', 
		    error_msg = '服务意外重启中断，已由启动看门狗自动重置状态' 
		WHERE status = 'running'
	`)
	var catRecovered int64 = 0
	if err == nil && res2 != nil {
		catRecovered, _ = res2.RowsAffected()
	}

	// 3. 自愈处于下载中的临时软件包状态 (tool_package)
	var pkgRecovered int64 = 0
	rows, err := db.Query("SELECT id, local_file_path FROM tool_package WHERE file_status = 0")
	if err == nil && rows != nil {
		defer rows.Close()
		type pendingPkg struct {
			id       int64
			filePath string
		}
		var pendingList []pendingPkg
		for rows.Next() {
			var p pendingPkg
			if err := rows.Scan(&p.id, &p.filePath); err == nil {
				pendingList = append(pendingList, p)
			}
		}

		for _, p := range pendingList {
			absPath := p.filePath
			if cfg != nil && !filepath.IsAbs(absPath) {
				absPath = filepath.Join(cfg.Storage.RootDir, p.filePath)
			}
			newStatus := 2 // 默认物理文件缺失
			if fi, err := os.Stat(absPath); err == nil && !fi.IsDir() && fi.Size() > 0 {
				newStatus = 1 // 物理文件存在且有效
			}
			if _, err := db.Exec("UPDATE tool_package SET file_status = ? WHERE id = ?", newStatus, p.id); err == nil {
				pkgRecovered++
			}
		}
	}

	if syncRecovered > 0 || catRecovered > 0 || pkgRecovered > 0 {
		log.Printf("[Watchdog] 🛡️ 启动自愈巡检完毕: 成功修复 %d 个中断同步任务，%d 个中断大盘采集任务，校准 %d 个软件包状态",
			syncRecovered, catRecovered, pkgRecovered)
	} else {
		log.Println("[Watchdog] 🛡️ 启动自愈巡检完毕: 未检测到残留死锁与异常状态，系统健康就绪。")
	}
}

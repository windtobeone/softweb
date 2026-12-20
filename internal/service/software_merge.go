package service

import (
	"context"
	"database/sql"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"

	"softweb/internal/config"
	"softweb/internal/model"
)
// MergeSoftware merges sourceID into targetID: moves all packages (resolving version/os/arch conflicts),
// accumulates download counts, backfills missing target metadata, deletes sourceID, and recalculates versions.
func (s *SoftwareService) MergeSoftware(sourceID, targetID int64) error {
	if sourceID <= 0 || targetID <= 0 || sourceID == targetID {
		return fmt.Errorf("请选择两个不同的有效软件进行合并")
	}
	if s.db == nil {
		return fmt.Errorf("数据库未初始化")
	}

	type swMeta struct {
		icon          string
		desc          string
		remark        string
		downloadCount int64
		src           string
		srcID         string
	}
	loadMeta := func(tx *sql.Tx, id int64) (swMeta, error) {
		var m swMeta
		err := tx.QueryRow(`
			SELECT COALESCE(icon, ''), COALESCE(desc, ''), COALESCE(remark, ''),
			       COALESCE(download_count, 0), COALESCE(source, ''), COALESCE(source_software_id, '')
			FROM tool_software
			WHERE id = ?
		`, id).Scan(&m.icon, &m.desc, &m.remark, &m.downloadCount, &m.src, &m.srcID)
		return m, err
	}

	tx, err := s.db.Begin()
	if err != nil {
		return fmt.Errorf("开启合并事务失败: %w", err)
	}
	defer tx.Rollback()

	srcMeta, err := loadMeta(tx, sourceID)
	if err != nil {
		if err == sql.ErrNoRows {
			return fmt.Errorf("待并出的源软件不存在 (id=%d)", sourceID)
		}
		return fmt.Errorf("读取源软件失败: %w", err)
	}
	tgtMeta, err := loadMeta(tx, targetID)
	if err != nil {
		if err == sql.ErrNoRows {
			return fmt.Errorf("目标主软件不存在 (id=%d)", targetID)
		}
		return fmt.Errorf("读取目标软件失败: %w", err)
	}

	// 读取源软件下的全部安装包，关闭游标后再逐条迁入目标软件
	rows, err := tx.Query(`
		SELECT id, version, os, arch, size, size_bytes, sha256,
		       local_file_path, local_file_name, file_status, tag_type,
		       changelog, publish_time, download_count
		FROM tool_package
		WHERE software_id = ?
		ORDER BY id ASC
	`, sourceID)
	if err != nil {
		return fmt.Errorf("读取源软件安装包失败: %w", err)
	}
	var srcPkgs []model.Package
	for rows.Next() {
		var p model.Package
		if err := rows.Scan(
			&p.ID, &p.Version, &p.OS, &p.Arch, &p.Size, &p.SizeBytes, &p.SHA256,
			&p.LocalFilePath, &p.LocalFileName, &p.FileStatus, &p.TagType,
			&p.Changelog, &p.PublishTime, &p.DownloadCount,
		); err != nil {
			rows.Close()
			return fmt.Errorf("扫描源软件安装包失败: %w", err)
		}
		srcPkgs = append(srcPkgs, p)
	}
	rows.Close()

	var redundantFilePaths []string
	for _, sp := range srcPkgs {
		var tgtPkgID int64
		var tgtLocalPath string
		var tgtFileStatus int
		err := tx.QueryRow(`
			SELECT id, COALESCE(local_file_path, ''), file_status
			FROM tool_package
			WHERE software_id = ? AND version = ? AND os = ? AND arch = ?
			LIMIT 1
		`, targetID, sp.Version, sp.OS, sp.Arch).Scan(&tgtPkgID, &tgtLocalPath, &tgtFileStatus)

		if err == sql.ErrNoRows {
			if _, err := tx.Exec(`UPDATE tool_package SET software_id = ? WHERE id = ?`, targetID, sp.ID); err != nil {
				return fmt.Errorf("迁移安装包失败: %w", err)
			}
			continue
		} else if err != nil {
			return fmt.Errorf("检查目标版本冲突失败: %w", err)
		}

		// 若目标已有同 (version, os, arch) 包：叠加下载量，若目标包异常而源包正常则用源包替换
		if tgtFileStatus != 1 && sp.FileStatus == 1 {
			if _, err := tx.Exec(`
				UPDATE tool_package
				SET size = ?, size_bytes = ?, sha256 = ?, local_file_path = ?,
				    local_file_name = ?, file_status = ?, tag_type = ?, changelog = ?,
				    publish_time = ?, download_count = download_count + ?
				WHERE id = ?
			`, sp.Size, sp.SizeBytes, sp.SHA256, sp.LocalFilePath, sp.LocalFileName,
				sp.FileStatus, sp.TagType, sp.Changelog, sp.PublishTime, sp.DownloadCount, tgtPkgID); err != nil {
				return fmt.Errorf("更新目标安装包失败: %w", err)
			}
			if strings.TrimSpace(tgtLocalPath) != "" && tgtLocalPath != sp.LocalFilePath {
				redundantFilePaths = append(redundantFilePaths, tgtLocalPath)
			}
		} else {
			if sp.DownloadCount > 0 {
				_, _ = tx.Exec(`UPDATE tool_package SET download_count = download_count + ? WHERE id = ?`, sp.DownloadCount, tgtPkgID)
			}
			if strings.TrimSpace(sp.LocalFilePath) != "" && sp.LocalFilePath != tgtLocalPath {
				redundantFilePaths = append(redundantFilePaths, sp.LocalFilePath)
			}
		}

		if _, err := tx.Exec(`DELETE FROM tool_package WHERE id = ?`, sp.ID); err != nil {
			return fmt.Errorf("清理冲突源包记录失败: %w", err)
		}
	}

	mergedIcon := tgtMeta.icon
	var oldSourceIcon string
	if strings.TrimSpace(mergedIcon) == "" ||
		(!strings.HasPrefix(mergedIcon, IconRoutePrefix) && strings.HasPrefix(srcMeta.icon, IconRoutePrefix)) {
		mergedIcon = srcMeta.icon
	} else if srcMeta.icon != "" && srcMeta.icon != mergedIcon && strings.HasPrefix(srcMeta.icon, IconRoutePrefix) {
		oldSourceIcon = srcMeta.icon
	}
	mergedDesc := tgtMeta.desc
	if strings.TrimSpace(mergedDesc) == "" {
		mergedDesc = srcMeta.desc
	}
	mergedRemark := tgtMeta.remark
	if strings.TrimSpace(mergedRemark) == "" {
		mergedRemark = srcMeta.remark
	}
	mergedSrc := tgtMeta.src
	if strings.TrimSpace(mergedSrc) == "" {
		mergedSrc = srcMeta.src
	}
	mergedSrcID := tgtMeta.srcID
	if strings.TrimSpace(mergedSrcID) == "" {
		mergedSrcID = srcMeta.srcID
	}

	if _, err := tx.Exec(`
		UPDATE tool_software
		SET icon = ?, desc = ?, remark = ?, download_count = download_count + ?,
		    source = ?, source_software_id = ?, update_time = CURRENT_TIMESTAMP
		WHERE id = ?
	`, mergedIcon, mergedDesc, mergedRemark, srcMeta.downloadCount, mergedSrc, mergedSrcID, targetID); err != nil {
		return fmt.Errorf("更新目标软件汇总信息失败: %w", err)
	}

	if _, err := tx.Exec(`DELETE FROM tool_software WHERE id = ?`, sourceID); err != nil {
		return fmt.Errorf("删除已并出源软件失败: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("提交软件合并事务失败: %w", err)
	}

	// 事务提交后回收被冲突替换的物理安装包和无主本地图标，并重算版本与保留策略
	for _, fp := range redundantFilePaths {
		var refCount int
		if s.db.QueryRow(`SELECT COUNT(*) FROM tool_package WHERE local_file_path = ?`, fp).Scan(&refCount) == nil && refCount == 0 && s.storage != nil {
			_ = s.storage.DeleteFile(fp)
		}
	}
	if oldSourceIcon != "" {
		s.cleanupUnusedLocalIcon(oldSourceIcon, sourceID)
	}
	s.PruneSupersededPackages(targetID)
	s.RefreshLatestVersion(targetID)
	return nil
}

func (s *SoftwareService) cleanupUnusedLocalIcon(iconPath string, excludeSoftwareID int64) {
	if s.storage == nil || s.db == nil || !strings.HasPrefix(iconPath, IconRoutePrefix) {
		return
	}
	var refCount int
	if err := s.db.QueryRow("SELECT COUNT(*) FROM tool_software WHERE icon = ? AND id != ?", iconPath, excludeSoftwareID).Scan(&refCount); err != nil || refCount > 0 {
		return
	}
	fileName := filepath.Clean(filepath.FromSlash(strings.TrimPrefix(iconPath, IconRoutePrefix)))
	iconsDir := s.storage.IconsDirPath()
	fullPath := filepath.Join(iconsDir, fileName)
	if config.IsPathWithinBase(fullPath, iconsDir) {
		if err := os.Remove(fullPath); err == nil {
			log.Printf("[IconGC] 🗑️ 已清理无主本地图标文件: %s", fileName)
		}
	}
}

func (s *SoftwareService) resolveAndPersistIconForRow(ctx context.Context, id int64, name, curIcon, source, srcSoftID string) bool {
	if s == nil || s.db == nil || s.iconResolver == nil {
		return false
	}
	var osName string
	_ = s.db.QueryRow(`SELECT COALESCE(os, '') FROM tool_package WHERE software_id = ? LIMIT 1`, id).Scan(&osName)

	resolved := s.iconResolver.ResolveAndCacheIcon(ctx, IconLookupInput{
		DirectIconURL:    curIcon,
		SoftwareName:     name,
		Source:           source,
		SourceSoftwareID: srcSoftID,
		OS:               osName,
	})
	if resolved != "" && resolved != curIcon {
		if _, err := s.db.Exec(`UPDATE tool_software SET icon = ? WHERE id = ?`, resolved, id); err == nil {
			return true
		}
	}
	return false
}

// EnsureSoftwareIcon 对单个软件执行图标本地化或按名称自动补图（已有本地图标则直接跳过）。
func (s *SoftwareService) EnsureSoftwareIcon(ctx context.Context, softwareID int64) {
	if s == nil || s.db == nil || s.iconResolver == nil || softwareID <= 0 {
		return
	}
	var name, icon, source, srcSoftID string
	err := s.db.QueryRow(`
		SELECT name, COALESCE(icon, ''), COALESCE(source, ''), COALESCE(source_software_id, '')
		FROM tool_software WHERE id = ? LIMIT 1
	`, softwareID).Scan(&name, &icon, &source, &srcSoftID)
	if err != nil {
		return
	}
	if strings.HasPrefix(icon, IconRoutePrefix) {
		return
	}
	if s.resolveAndPersistIconForRow(ctx, softwareID, name, icon, source, srcSoftID) {
		log.Printf("[IconEnsure] 🖼️ 已为软件 [%s] (ID=%d) 自动补全/本地化图标", name, softwareID)
	}
}

// BackfillMissingIcons 扫描未本地化（空或仍为外网 http 链接）的软件记录，通过多级图标流水线补全并缓存到本地。
func (s *SoftwareService) BackfillMissingIcons(ctx context.Context) (int, int) {
	if s == nil || s.db == nil || s.iconResolver == nil {
		return 0, 0
	}
	type targetRow struct {
		id         int64
		name       string
		icon       string
		source     string
		srcSoftID  string
	}
	rows, err := s.db.Query(`
		SELECT id, name, COALESCE(icon, ''), COALESCE(source, ''), COALESCE(source_software_id, '')
		FROM tool_software
		WHERE icon IS NULL OR icon = '' OR icon LIKE 'http://%' OR icon LIKE 'https://%'
	`)
	if err != nil {
		return 0, 0
	}
	var targets []targetRow
	for rows.Next() {
		var r targetRow
		if err := rows.Scan(&r.id, &r.name, &r.icon, &r.source, &r.srcSoftID); err == nil {
			targets = append(targets, r)
		}
	}
	rows.Close()

	updated, failed := 0, 0
	for _, item := range targets {
		if ctx != nil && ctx.Err() != nil {
			break
		}
		if s.resolveAndPersistIconForRow(ctx, item.id, item.name, item.icon, item.source, item.srcSoftID) {
			updated++
		} else {
			failed++
		}
	}
	if updated > 0 {
		log.Printf("[IconBackfill] 🖼️ 已成功为 %d 款软件自动补全/本地化高清图标 (未命中 %d 款)", updated, failed)
	}
	return updated, failed
}


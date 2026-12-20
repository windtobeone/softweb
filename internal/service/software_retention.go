package service

import (
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"

	"softweb/internal/model"
)
func (s *SoftwareService) RefreshLatestVersion(softwareID int64) {
	rows, err := s.db.Query(`
		SELECT id, version, tag_type
		FROM tool_package
		WHERE software_id = ? AND file_status = 1 AND tag_type != 3
	`, softwareID)
	ver := ""
	if err == nil {
		defer rows.Close()
		var candidates []*model.Package
		for rows.Next() {
			var p model.Package
			if err := rows.Scan(&p.ID, &p.Version, &p.TagType); err == nil {
				candidates = append(candidates, &p)
			}
		}
		if len(candidates) > 0 {
			sortPackagesByVersionDesc(candidates)
			ver = candidates[0].Version
			for _, c := range candidates {
				if c.TagType == 1 {
					ver = c.Version
					break
				}
			}
		}
	}
	now := time.Now().Format("2006-01-02 15:04:05")
	_, _ = s.db.Exec("UPDATE tool_software SET latest_ver = ?, update_time = ? WHERE id = ?", ver, now, softwareID)
}

// PruneSupersededPackages enforces historical version retention by distinct version
// (newest first via SemVer), deleting both physical files and database rows for older versions.
func (s *SoftwareService) PruneSupersededPackages(softwareID int64) {
	if softwareID <= 0 || s.db == nil {
		return
	}

	keepVersions := 2
	if s.cfg != nil && s.cfg.Sync.KeepVersionsDefault > 0 {
		keepVersions = s.cfg.Sync.KeepVersionsDefault
	}

	var swName, srcSoftID string
	_ = s.db.QueryRow(`SELECT name, COALESCE(source_software_id, '') FROM tool_software WHERE id = ?`, softwareID).Scan(&swName, &srcSoftID)

	var subKeepVersions int
	if srcSoftID != "" {
		err := s.db.QueryRow(`SELECT keep_versions FROM tool_sync_subscription WHERE software_id = ? LIMIT 1`, srcSoftID).Scan(&subKeepVersions)
		if err == nil && subKeepVersions > 0 {
			keepVersions = subKeepVersions
		}
	}
	if subKeepVersions <= 0 && swName != "" {
		err := s.db.QueryRow(`
			SELECT sub.keep_versions
			FROM tool_sync_subscription sub
			JOIN tool_sync_catalog cat ON cat.id = sub.software_id
			WHERE LOWER(cat.name) = LOWER(?)
			LIMIT 1
		`, swName).Scan(&subKeepVersions)
		if err == nil && subKeepVersions > 0 {
			keepVersions = subKeepVersions
		}
	}

	rows, err := s.db.Query(`
		SELECT id, version, os, arch, size_bytes, local_file_path, tag_type
		FROM tool_package
		WHERE software_id = ?
		ORDER BY id DESC
	`, softwareID)
	if err != nil {
		log.Printf("[Storage GC] Query packages failed for software %d: %v", softwareID, err)
		return
	}
	defer rows.Close()

	var allPkgs []*model.Package
	for rows.Next() {
		var p model.Package
		if err := rows.Scan(&p.ID, &p.Version, &p.OS, &p.Arch, &p.SizeBytes, &p.LocalFilePath, &p.TagType); err == nil {
			allPkgs = append(allPkgs, &p)
		}
	}
	rows.Close()

	if countDistinctVersions(allPkgs) <= keepVersions {
		return
	}

	sortPackagesByVersionDesc(allPkgs)
	keptVersions := make(map[string]bool)
	var toPrune []*model.Package
	for _, p := range allPkgs {
		verKey := strings.TrimSpace(p.Version)
		if !keptVersions[verKey] {
			if len(keptVersions) < keepVersions {
				keptVersions[verKey] = true
				continue
			}
			toPrune = append(toPrune, p)
		}
	}

	for _, p := range toPrune {
		if p.LocalFilePath != "" && s.storage != nil {
			absPath := s.storage.ResolveAbsolutePath(p.LocalFilePath)
			if err := s.storage.DeleteFile(p.LocalFilePath); err == nil {
				log.Printf("[Storage GC] 🗑️ 淘汰软件 [%d] 超期版本 [%s %s %s]，释放空间 %s",
					softwareID, p.Version, p.OS, p.Arch, FormatFileSize(p.SizeBytes))
			} else {
				log.Printf("[Storage GC] ⚠️ 删除超期历史文件失败 [%s]: %v", absPath, err)
			}
			parentDir := filepath.Dir(absPath)
			if entries, err := os.ReadDir(parentDir); err == nil {
				// 若版本目录仅剩归档生成的 manifest.json，一并清理以便删除空壳目录
				if len(entries) == 1 && strings.EqualFold(entries[0].Name(), "manifest.json") {
					_ = os.Remove(filepath.Join(parentDir, entries[0].Name()))
					entries, _ = os.ReadDir(parentDir)
				}
				if len(entries) == 0 {
					_ = os.Remove(parentDir)
				}
			}
		}
		_, _ = s.db.Exec("DELETE FROM tool_package WHERE id = ?", p.ID)
	}

	s.RefreshLatestVersion(softwareID)
}

// CleanupEmptyResult stores the stats of clean up operation
type CleanupEmptyResult struct {
	DeletedPackages  int64 `json:"deleted_packages"`
	DeletedSoftwares int64 `json:"deleted_softwares"`
}

// CleanupEmptySoftwares removes missing package records and softwares with zero normal packages
// (preserving newly created manual software drafts that have never had packages yet),
// while cleaning up orphaned icons and sync subscriptions.
func (s *SoftwareService) CleanupEmptySoftwares() (*CleanupEmptyResult, error) {
	// 0. 找出包含缺失包 (file_status = 2) 的软件 ID，避免清除缺失包后无法区分“曾有包但已丢失”与“刚手工新建尚未传包”
	hadMissingSwIDs := make(map[int64]bool)
	if rows, err := s.db.Query(`SELECT DISTINCT software_id FROM tool_package WHERE file_status = 2`); err == nil {
		for rows.Next() {
			var swID int64
			if rows.Scan(&swID) == nil {
				hadMissingSwIDs[swID] = true
			}
		}
		rows.Close()
	}

	// 1. Remove packages marked as missing (file_status = 2)
	pkgRes, err := s.db.Exec(`DELETE FROM tool_package WHERE file_status = 2`)
	if err != nil {
		return nil, fmt.Errorf("failed to clean missing packages: %w", err)
	}
	deletedPkgs, _ := pkgRes.RowsAffected()

	// 2. 筛选出无任何正常可用包 (file_status = 1) 的候选软件，保护纯手工新建的空草稿（无来源且从未关联包）
	type deadSoftware struct {
		id         int64
		srcSoftID  string
		icon       string
		hasAnyPkg  bool
	}
	rows, err := s.db.Query(`
		SELECT s.id, COALESCE(s.source_software_id, ''), COALESCE(s.icon, ''),
		       EXISTS (SELECT 1 FROM tool_package p WHERE p.software_id = s.id)
		FROM tool_software s
		WHERE s.id NOT IN (
			SELECT DISTINCT software_id
			FROM tool_package
			WHERE file_status = 1
		)
	`)
	if err != nil {
		return nil, fmt.Errorf("failed to query empty softwares: %w", err)
	}
	var toDelete []deadSoftware
	for rows.Next() {
		var ds deadSoftware
		if rows.Scan(&ds.id, &ds.srcSoftID, &ds.icon, &ds.hasAnyPkg) == nil {
			if hadMissingSwIDs[ds.id] || ds.hasAnyPkg || strings.TrimSpace(ds.srcSoftID) != "" {
				toDelete = append(toDelete, ds)
			}
		}
	}
	rows.Close()

	var deletedSws int64
	for _, ds := range toDelete {
		if err := s.Delete(ds.id, true); err == nil {
			deletedSws++
		}
	}

	// 3. Also clean any dangling packages if any remain for deleted softwares
	_, _ = s.db.Exec(`DELETE FROM tool_package WHERE software_id NOT IN (SELECT id FROM tool_software)`)

	return &CleanupEmptyResult{
		DeletedPackages:  deletedPkgs,
		DeletedSoftwares: deletedSws,
	}, nil
}

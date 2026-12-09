package service

import (
	"context"
	"database/sql"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"softweb/internal/config"
	"softweb/internal/database"
	"softweb/internal/model"
	"softweb/internal/parser"
)

type SoftwareService struct {
	db           *database.DB
	storage      *StorageService
	cfg          *config.Config
	iconResolver *IconResolver
}

func NewSoftwareService(db *database.DB, storage *StorageService, cfgs ...*config.Config) *SoftwareService {
	var cfg *config.Config
	if len(cfgs) > 0 && cfgs[0] != nil {
		cfg = cfgs[0]
	} else if storage != nil && storage.cfg != nil {
		cfg = storage.cfg
	}
	var resolver *IconResolver
	if storage != nil {
		resolver = NewIconResolver(db, storage, cfg)
	}
	return &SoftwareService{db: db, storage: storage, cfg: cfg, iconResolver: resolver}
}

// List retrieves softwares with optional keyword & category filters
func (s *SoftwareService) List(keyword string, categoryID int64, onlyActive bool) ([]*model.Software, error) {
	query := `
		SELECT s.id, s.category_id, c.name as category_name, s.name, s.icon, s.desc, 
		       s.latest_ver, s.download_count, s.remark, s.status, COALESCE(s.source, ''), COALESCE(s.source_software_id, ''), s.update_time
		FROM tool_software s
		LEFT JOIN tool_category c ON s.category_id = c.id
		WHERE 1=1
	`
	args := make([]interface{}, 0)

	if onlyActive {
		// Only display softwares with active categories, active software status,
		// and at least one healthy available package
		query += ` AND s.status = 1 AND c.status = 1
			AND EXISTS (
				SELECT 1 FROM tool_package p 
				WHERE p.software_id = s.id 
				  AND p.file_status = 1 
				  AND p.tag_type != 3
			)`
	}
	if categoryID > 0 {
		query += " AND s.category_id = ?"
		args = append(args, categoryID)
	}
	if strings.TrimSpace(keyword) != "" {
		likePattern := "%" + strings.TrimSpace(keyword) + "%"
		query += " AND (s.name LIKE ? OR s.desc LIKE ? OR s.remark LIKE ? OR s.latest_ver LIKE ?)"
		args = append(args, likePattern, likePattern, likePattern, likePattern)
	}

	query += " ORDER BY s.update_time DESC, s.download_count DESC, s.id DESC"

	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, fmt.Errorf("failed to query software list: %w", err)
	}
	defer rows.Close()

	list := make([]*model.Software, 0)
	for rows.Next() {
		var sw model.Software
		var catName sql.NullString
		var updateTimeStr string

		err := rows.Scan(
			&sw.ID, &sw.CategoryID, &catName, &sw.Name, &sw.Icon, &sw.Desc,
			&sw.LatestVer, &sw.DownloadCount, &sw.Remark, &sw.Status, &sw.Source, &sw.SourceSoftwareID, &updateTimeStr,
		)
		if err != nil {
			return nil, err
		}
		if catName.Valid {
			sw.CategoryName = catName.String
		}
		sw.UpdateTime = ParseDBTime(updateTimeStr)
		list = append(list, &sw)
	}

	if err := s.populatePackageSummaries(list, onlyActive); err != nil {
		return nil, fmt.Errorf("failed to populate package summaries: %w", err)
	}

	return list, nil
}

func displayPlatform(rawOS string) string {
	switch NormalizeOS(rawOS) {
	case "win":
		return "Windows"
	case "mac":
		return "macOS"
	case "linux":
		return "Linux"
	default:
		return "All"
	}
}

func (s *SoftwareService) populatePackageSummaries(list []*model.Software, onlyActive bool) error {
	if len(list) == 0 {
		return nil
	}

	swMap := make(map[int64]*model.Software, len(list))
	placeholders := make([]string, 0, len(list))
	args := make([]interface{}, 0, len(list))
	for _, sw := range list {
		swMap[sw.ID] = sw
		placeholders = append(placeholders, "?")
		args = append(args, sw.ID)
	}

	query := fmt.Sprintf(`
		SELECT id, software_id, os, size, version, tag_type
		FROM tool_package
		WHERE software_id IN (%s)
	`, strings.Join(placeholders, ","))
	if onlyActive {
		query += ` AND file_status = 1 AND tag_type != 3`
	}
	query += ` ORDER BY id DESC`

	rows, err := s.db.Query(query, args...)
	if err != nil {
		return err
	}
	defer rows.Close()

	type bestSummaryPkg struct {
		pkg  *model.Package
		size string
	}
	bestSizeBySw := make(map[int64]bestSummaryPkg, len(list))
	seenPlatforms := make(map[int64]map[string]bool, len(list))
	seenVersions := make(map[int64]map[string]bool, len(list))
	for rows.Next() {
		var pkgID, swID int64
		var osVal, sizeVal, verVal string
		var tagType int
		if err := rows.Scan(&pkgID, &swID, &osVal, &sizeVal, &verVal, &tagType); err != nil {
			return err
		}
		sw := swMap[swID]
		if sw == nil {
			continue
		}
		if trimmedSize := strings.TrimSpace(sizeVal); trimmedSize != "" {
			cand := &model.Package{ID: pkgID, Version: verVal, TagType: tagType}
			cur, ok := bestSizeBySw[swID]
			if !ok || isBetterSummaryPkg(cand, cur.pkg) {
				bestSizeBySw[swID] = bestSummaryPkg{pkg: cand, size: trimmedSize}
				sw.LatestSize = trimmedSize
			}
		}
		plat := displayPlatform(osVal)
		if seenPlatforms[swID] == nil {
			seenPlatforms[swID] = make(map[string]bool)
		}
		if !seenPlatforms[swID][plat] {
			seenPlatforms[swID][plat] = true
			sw.Platforms = append(sw.Platforms, plat)
		}
		if trimmedVer := strings.TrimSpace(verVal); trimmedVer != "" {
			if seenVersions[swID] == nil {
				seenVersions[swID] = make(map[string]bool)
			}
			if !seenVersions[swID][trimmedVer] {
				seenVersions[swID][trimmedVer] = true
				sw.TotalVersionsCount++
			}
		}
	}

	return rows.Err()
}

func isBetterSummaryPkg(cand, cur *model.Package) bool {
	if cur == nil {
		return true
	}
	candStable := cand.TagType == 1
	curStable := cur.TagType == 1
	if candStable != curStable {
		return candStable
	}
	cmp := parser.CompareVersions(cand.Version, cur.Version)
	if cmp != 0 {
		return cmp > 0
	}
	if cand.TagType != cur.TagType {
		return cand.TagType < cur.TagType
	}
	return cand.ID > cur.ID
}

// GetByID gets software detail with its packages sorted newest-first by SemVer.
func (s *SoftwareService) GetByID(id int64, onlyActivePackages bool) (*model.Software, error) {
	query := `
		SELECT s.id, s.category_id, c.name as category_name, s.name, s.icon, s.desc, 
		       s.latest_ver, s.download_count, s.remark, s.status, COALESCE(s.source, ''), COALESCE(s.source_software_id, ''), s.update_time
		FROM tool_software s
		LEFT JOIN tool_category c ON s.category_id = c.id
		WHERE s.id = ?
	`
	if onlyActivePackages {
		query += " AND s.status = 1 AND c.status = 1"
	}
	var sw model.Software
	var catName sql.NullString
	var updateTimeStr string

	err := s.db.QueryRow(query, id).Scan(
		&sw.ID, &sw.CategoryID, &catName, &sw.Name, &sw.Icon, &sw.Desc,
		&sw.LatestVer, &sw.DownloadCount, &sw.Remark, &sw.Status, &sw.Source, &sw.SourceSoftwareID, &updateTimeStr,
	)
	if err != nil {
		if err == sql.ErrNoRows {
			return nil, fmt.Errorf("软件不存在或已下架")
		}
		return nil, err
	}
	if catName.Valid {
		sw.CategoryName = catName.String
	}
	sw.UpdateTime = ParseDBTime(updateTimeStr)

	// Fetch packages
	pkgQuery := `
		SELECT id, software_id, version, os, arch, size, size_bytes, sha256, 
		       local_file_path, local_file_name, file_status, tag_type, changelog, 
		       publish_time, download_count
		FROM tool_package
		WHERE software_id = ?
	`
	if onlyActivePackages {
		// Only stable and beta, excluding deprecated (tag_type != 3), and file_status == 1
		pkgQuery += " AND tag_type != 3 AND file_status = 1"
	}
	pkgQuery += " ORDER BY id DESC"

	pkgRows, err := s.db.Query(pkgQuery, id)
	if err != nil {
		return nil, err
	}
	defer pkgRows.Close()

	sw.Packages = make([]*model.Package, 0)
	for pkgRows.Next() {
		var p model.Package
		err := pkgRows.Scan(
			&p.ID, &p.SoftwareID, &p.Version, &p.OS, &p.Arch, &p.Size, &p.SizeBytes, &p.SHA256,
			&p.LocalFilePath, &p.LocalFileName, &p.FileStatus, &p.TagType, &p.Changelog,
			&p.PublishTime, &p.DownloadCount,
		)
		if err != nil {
			return nil, err
		}
		sw.Packages = append(sw.Packages, &p)
	}

	// 前台详情页按后台配置的 visible_platforms 过滤隐藏平台的安装包
	if onlyActivePackages && s.cfg != nil {
		s.cfg.RLock()
		visPlats := append([]string{}, s.cfg.Portal.VisiblePlatforms...)
		displayLimit := s.cfg.Portal.DisplayVersionsLimit
		s.cfg.RUnlock()

		visSet := make(map[string]bool, len(visPlats))
		for _, vp := range visPlats {
			visSet[vp] = true
		}
		filteredPkgs := make([]*model.Package, 0, len(sw.Packages))
		for _, p := range sw.Packages {
			plat := displayPlatform(p.OS)
			if plat == "All" || visSet[plat] {
				filteredPkgs = append(filteredPkgs, p)
			}
		}
		sw.Packages = filteredPkgs

		sortPackagesByVersionDesc(sw.Packages)
		sw.TotalVersionsCount = countDistinctVersions(sw.Packages)
		if displayLimit > 0 {
			sw.Packages = limitPackagesByVersionCount(sw.Packages, displayLimit)
		}
		return &sw, nil
	}

	sortPackagesByVersionDesc(sw.Packages)
	sw.TotalVersionsCount = countDistinctVersions(sw.Packages)

	return &sw, nil
}

func sortPackagesByVersionDesc(pkgs []*model.Package) {
	sort.SliceStable(pkgs, func(i, j int) bool {
		cmp := parser.CompareVersions(pkgs[i].Version, pkgs[j].Version)
		if cmp != 0 {
			return cmp > 0
		}
		if pkgs[i].TagType != pkgs[j].TagType {
			return pkgs[i].TagType < pkgs[j].TagType
		}
		return pkgs[i].ID > pkgs[j].ID
	})
}

func countDistinctVersions(pkgs []*model.Package) int {
	seen := make(map[string]bool)
	for _, p := range pkgs {
		key := strings.TrimSpace(p.Version)
		if key != "" {
			seen[key] = true
		}
	}
	return len(seen)
}

func limitPackagesByVersionCount(pkgs []*model.Package, limit int) []*model.Package {
	if limit <= 0 || len(pkgs) == 0 {
		return pkgs
	}
	keptVersions := make(map[string]bool)
	result := make([]*model.Package, 0, len(pkgs))
	for _, p := range pkgs {
		verKey := strings.TrimSpace(p.Version)
		if !keptVersions[verKey] {
			if len(keptVersions) >= limit {
				continue
			}
			keptVersions[verKey] = true
		}
		result = append(result, p)
	}
	return result
}

func (s *SoftwareService) Create(sw *model.Software) (*model.Software, error) {
	now := time.Now().Format("2006-01-02 15:04:05")
	res, err := s.db.Exec(`
		INSERT INTO tool_software (category_id, name, icon, desc, latest_ver, download_count, remark, status, update_time)
		VALUES (?, ?, ?, ?, ?, 0, ?, ?, ?)
	`, sw.CategoryID, sw.Name, sw.Icon, sw.Desc, sw.LatestVer, sw.Remark, sw.Status, now)
	if err != nil {
		return nil, fmt.Errorf("failed to create software: %w", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return nil, err
	}
	sw.ID = id
	return sw, nil
}

func (s *SoftwareService) Update(sw *model.Software) error {
	var oldIcon string
	_ = s.db.QueryRow("SELECT COALESCE(icon, '') FROM tool_software WHERE id = ?", sw.ID).Scan(&oldIcon)

	now := time.Now().Format("2006-01-02 15:04:05")
	_, err := s.db.Exec(`
		UPDATE tool_software 
		SET category_id = ?, name = ?, icon = ?, desc = ?, latest_ver = ?, remark = ?, status = ?, update_time = ?
		WHERE id = ?
	`, sw.CategoryID, sw.Name, sw.Icon, sw.Desc, sw.LatestVer, sw.Remark, sw.Status, now, sw.ID)
	if err == nil && oldIcon != "" && oldIcon != sw.Icon {
		s.cleanupUnusedLocalIcon(oldIcon, sw.ID)
	}
	return err
}

func (s *SoftwareService) Delete(id int64, deletePhysicalFiles bool) error {
	var sourceSoftwareID, oldIcon string
	_ = s.db.QueryRow("SELECT COALESCE(source_software_id, ''), COALESCE(icon, '') FROM tool_software WHERE id = ?", id).Scan(&sourceSoftwareID, &oldIcon)

	if deletePhysicalFiles {
		// Get all packages
		rows, err := s.db.Query("SELECT local_file_path FROM tool_package WHERE software_id = ?", id)
		if err == nil {
			for rows.Next() {
				var path string
				if err := rows.Scan(&path); err == nil {
					_ = s.storage.DeleteFile(path)
				}
			}
			rows.Close()
		}
	}

	_, err := s.db.Exec("DELETE FROM tool_package WHERE software_id = ?", id)
	if err != nil {
		return err
	}
	_, err = s.db.Exec("DELETE FROM tool_software WHERE id = ?", id)
	if err != nil {
		return err
	}
	if strings.TrimSpace(sourceSoftwareID) != "" {
		_, _ = s.db.Exec("DELETE FROM tool_sync_subscription WHERE software_id = ?", sourceSoftwareID)
	}
	if oldIcon != "" {
		s.cleanupUnusedLocalIcon(oldIcon, id)
	}
	return nil
}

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

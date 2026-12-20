package service

import (
	"database/sql"
	"fmt"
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


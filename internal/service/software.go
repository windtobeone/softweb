package service

import (
	"database/sql"
	"fmt"
	"strings"
	"time"

	"softweb/internal/database"
	"softweb/internal/model"
)

type SoftwareService struct {
	db      *database.DB
	storage *StorageService
}

func NewSoftwareService(db *database.DB, storage *StorageService) *SoftwareService {
	return &SoftwareService{db: db, storage: storage}
}

// List retrieves softwares with optional keyword & category filters
func (s *SoftwareService) List(keyword string, categoryID int64, onlyActive bool) ([]*model.Software, error) {
	query := `
		SELECT s.id, s.category_id, c.name as category_name, s.name, s.icon, s.desc, 
		       s.latest_ver, s.download_count, s.remark, s.status, s.update_time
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
			&sw.LatestVer, &sw.DownloadCount, &sw.Remark, &sw.Status, &updateTimeStr,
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
		SELECT software_id, os, size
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

	seenPlatforms := make(map[int64]map[string]bool, len(list))
	for rows.Next() {
		var swID int64
		var osVal, sizeVal string
		if err := rows.Scan(&swID, &osVal, &sizeVal); err != nil {
			return err
		}
		sw := swMap[swID]
		if sw == nil {
			continue
		}
		if sw.LatestSize == "" && strings.TrimSpace(sizeVal) != "" {
			sw.LatestSize = strings.TrimSpace(sizeVal)
		}
		plat := displayPlatform(osVal)
		if seenPlatforms[swID] == nil {
			seenPlatforms[swID] = make(map[string]bool)
		}
		if !seenPlatforms[swID][plat] {
			seenPlatforms[swID][plat] = true
			sw.Platforms = append(sw.Platforms, plat)
		}
	}

	return rows.Err()
}

// GetByID gets software detail with its packages
func (s *SoftwareService) GetByID(id int64, onlyActivePackages bool) (*model.Software, error) {
	query := `
		SELECT s.id, s.category_id, c.name as category_name, s.name, s.icon, s.desc, 
		       s.latest_ver, s.download_count, s.remark, s.status, s.update_time
		FROM tool_software s
		LEFT JOIN tool_category c ON s.category_id = c.id
		WHERE s.id = ?
	`
	var sw model.Software
	var catName sql.NullString
	var updateTimeStr string

	err := s.db.QueryRow(query, id).Scan(
		&sw.ID, &sw.CategoryID, &catName, &sw.Name, &sw.Icon, &sw.Desc,
		&sw.LatestVer, &sw.DownloadCount, &sw.Remark, &sw.Status, &updateTimeStr,
	)
	if err != nil {
		if err == sql.ErrNoRows {
			return nil, fmt.Errorf("软件不存在")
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

	return &sw, nil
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
	now := time.Now().Format("2006-01-02 15:04:05")
	_, err := s.db.Exec(`
		UPDATE tool_software 
		SET category_id = ?, name = ?, icon = ?, desc = ?, latest_ver = ?, remark = ?, status = ?, update_time = ?
		WHERE id = ?
	`, sw.CategoryID, sw.Name, sw.Icon, sw.Desc, sw.LatestVer, sw.Remark, sw.Status, now, sw.ID)
	return err
}

func (s *SoftwareService) Delete(id int64, deletePhysicalFiles bool) error {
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
	return err
}

func (s *SoftwareService) RefreshLatestVersion(softwareID int64) {
	var latestVer sql.NullString
	err := s.db.QueryRow("SELECT version FROM tool_package WHERE software_id = ? AND file_status = 1 AND tag_type != 3 ORDER BY id DESC LIMIT 1", softwareID).Scan(&latestVer)
	ver := ""
	if err == nil && latestVer.Valid {
		ver = latestVer.String
	}
	now := time.Now().Format("2006-01-02 15:04:05")
	_, _ = s.db.Exec("UPDATE tool_software SET latest_ver = ?, update_time = ? WHERE id = ?", ver, now, softwareID)
}

// CleanupEmptyResult stores the stats of clean up operation
type CleanupEmptyResult struct {
	DeletedPackages  int64 `json:"deleted_packages"`
	DeletedSoftwares int64 `json:"deleted_softwares"`
}

// CleanupEmptySoftwares removes missing package records and softwares with zero normal packages
func (s *SoftwareService) CleanupEmptySoftwares() (*CleanupEmptyResult, error) {
	// 1. Remove packages marked as missing (file_status = 2)
	pkgRes, err := s.db.Exec(`DELETE FROM tool_package WHERE file_status = 2`)
	if err != nil {
		return nil, fmt.Errorf("failed to clean missing packages: %w", err)
	}
	deletedPkgs, _ := pkgRes.RowsAffected()

	// 2. Remove softwares that have no normal active packages remaining
	swRes, err := s.db.Exec(`
		DELETE FROM tool_software 
		WHERE id NOT IN (
			SELECT DISTINCT software_id 
			FROM tool_package 
			WHERE file_status = 1
		)
	`)
	if err != nil {
		return nil, fmt.Errorf("failed to clean empty softwares: %w", err)
	}
	deletedSws, _ := swRes.RowsAffected()

	// 3. Also clean any dangling packages if any remain for deleted softwares
	_, _ = s.db.Exec(`DELETE FROM tool_package WHERE software_id NOT IN (SELECT id FROM tool_software)`)

	return &CleanupEmptyResult{
		DeletedPackages:  deletedPkgs,
		DeletedSoftwares: deletedSws,
	}, nil
}

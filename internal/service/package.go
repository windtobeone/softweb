package service

import (
	"database/sql"
	"fmt"
	"mime/multipart"
	"strings"
	"time"

	"softweb/internal/database"
	"softweb/internal/model"
)

type PackageService struct {
	db       *database.DB
	storage  *StorageService
	software *SoftwareService
}

func NewPackageService(db *database.DB, storage *StorageService, software *SoftwareService) *PackageService {
	return &PackageService{
		db:       db,
		storage:  storage,
		software: software,
	}
}

func (s *PackageService) GetByID(id int64) (*model.Package, error) {
	query := `
		SELECT p.id, p.software_id, s.name as software_name, p.version, p.os, p.arch, 
		       p.size, p.size_bytes, p.sha256, p.local_file_path, p.local_file_name, 
		       p.file_status, p.tag_type, p.changelog, p.publish_time, p.download_count
		FROM tool_package p
		LEFT JOIN tool_software s ON p.software_id = s.id
		WHERE p.id = ?
	`
	var p model.Package
	var swName sql.NullString
	err := s.db.QueryRow(query, id).Scan(
		&p.ID, &p.SoftwareID, &swName, &p.Version, &p.OS, &p.Arch,
		&p.Size, &p.SizeBytes, &p.SHA256, &p.LocalFilePath, &p.LocalFileName,
		&p.FileStatus, &p.TagType, &p.Changelog, &p.PublishTime, &p.DownloadCount,
	)
	if err != nil {
		if err == sql.ErrNoRows {
			return nil, fmt.Errorf("版本包不存在")
		}
		return nil, err
	}
	if swName.Valid {
		p.SoftwareName = swName.String
	}
	return &p, nil
}

// CanPublicDownload 校验该安装包是否允许公开匿名下载（要求软件上架、分类启用、文件正常、非废弃包，且在可见平台范围内）。
func (s *PackageService) CanPublicDownload(id int64) (bool, error) {
	var pkgOS string
	err := s.db.QueryRow(`
		SELECT COALESCE(p.os, '')
		FROM tool_package p
		JOIN tool_software s ON p.software_id = s.id
		JOIN tool_category c ON s.category_id = c.id
		WHERE p.id = ?
		  AND p.file_status = 1
		  AND p.tag_type != 3
		  AND s.status = 1
		  AND c.status = 1
	`, id).Scan(&pkgOS)
	if err != nil {
		if err == sql.ErrNoRows {
			return false, nil
		}
		return false, err
	}
	if s.storage != nil && s.storage.cfg != nil {
		s.storage.cfg.RLock()
		visible := append([]string{}, s.storage.cfg.Portal.VisiblePlatforms...)
		s.storage.cfg.RUnlock()
		if len(visible) == 0 {
			return false, nil
		}
		norm := NormalizeOS(pkgOS)
		if norm != "common" {
			matched := false
			for _, vp := range visible {
				if NormalizeOS(vp) == norm {
					matched = true
					break
				}
			}
			if !matched {
				return false, nil
			}
		}
	}
	return true, nil
}

func (s *PackageService) List(softwareID int64) ([]*model.Package, error) {
	query := `
		SELECT p.id, p.software_id, s.name as software_name, p.version, p.os, p.arch, 
		       p.size, p.size_bytes, p.sha256, p.local_file_path, p.local_file_name, 
		       p.file_status, p.tag_type, p.changelog, p.publish_time, p.download_count
		FROM tool_package p
		LEFT JOIN tool_software s ON p.software_id = s.id
		WHERE 1=1
	`
	args := make([]interface{}, 0)
	if softwareID > 0 {
		query += " AND p.software_id = ?"
		args = append(args, softwareID)
	}
	query += " ORDER BY p.id DESC"

	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	list := make([]*model.Package, 0)
	for rows.Next() {
		var p model.Package
		var swName sql.NullString
		err := rows.Scan(
			&p.ID, &p.SoftwareID, &swName, &p.Version, &p.OS, &p.Arch,
			&p.Size, &p.SizeBytes, &p.SHA256, &p.LocalFilePath, &p.LocalFileName,
			&p.FileStatus, &p.TagType, &p.Changelog, &p.PublishTime, &p.DownloadCount,
		)
		if err != nil {
			return nil, err
		}
		if swName.Valid {
			p.SoftwareName = swName.String
		}
		list = append(list, &p)
	}
	if softwareID > 0 && len(list) > 1 {
		sortPackagesByVersionDesc(list)
	}
	return list, nil
}

type UploadPackageInput struct {
	FileHeader     *multipart.FileHeader
	SoftwareID     int64
	SoftwareName   string
	CategoryID     int64
	SoftwareIcon   string
	SoftwareDesc   string
	SoftwareRemark string
	Version        string
	OS             string
	Arch           string
	TagType        int
	Changelog      string
	PublishTime    string
}

func (s *PackageService) UploadAndCreate(in UploadPackageInput) (*model.Package, error) {
	if in.FileHeader == nil {
		return nil, fmt.Errorf("缺少上传的安装包文件")
	}

	softwareID := in.SoftwareID
	var swName string
	createdNewSoftware := false

	if softwareID > 0 {
		if err := s.db.QueryRow("SELECT name FROM tool_software WHERE id = ?", softwareID).Scan(&swName); err != nil {
			return nil, fmt.Errorf("指定的软件不存在 (ID: %d)", softwareID)
		}
	} else {
		swName = strings.TrimSpace(in.SoftwareName)
		if swName == "" {
			return nil, fmt.Errorf("请选择已有软件或填写新软件名称")
		}
		// 若同名软件已存在则自动关联复用，避免重复建壳
		var existingID int64
		var existingName string
		if err := s.db.QueryRow("SELECT id, name FROM tool_software WHERE LOWER(name) = LOWER(?) LIMIT 1", swName).Scan(&existingID, &existingName); err == nil && existingID > 0 {
			softwareID = existingID
			swName = existingName
		} else {
			catID := in.CategoryID
			if catID <= 0 {
				_ = s.db.QueryRow("SELECT id FROM tool_category WHERE status = 1 ORDER BY sort ASC, id ASC LIMIT 1").Scan(&catID)
				if catID <= 0 {
					catID = 1
				}
			}
			newSw, err := s.software.Create(&model.Software{
				CategoryID: catID,
				Name:       swName,
				Icon:       strings.TrimSpace(in.SoftwareIcon),
				Desc:       strings.TrimSpace(in.SoftwareDesc),
				LatestVer:  in.Version,
				Remark:     strings.TrimSpace(in.SoftwareRemark),
				Status:     1,
			})
			if err != nil {
				return nil, fmt.Errorf("创建新软件 [%s] 失败: %w", swName, err)
			}
			softwareID = newSw.ID
			createdNewSoftware = true
		}
	}

	rollbackNewSoftware := func() {
		if createdNewSoftware && softwareID > 0 {
			_ = s.software.Delete(softwareID, false)
		}
	}

	publishTime := strings.TrimSpace(in.PublishTime)
	if publishTime == "" {
		publishTime = time.Now().Format("2006-01-02")
	}
	osName := strings.TrimSpace(in.OS)
	if osName == "" {
		osName = "Windows"
	}
	arch := strings.TrimSpace(in.Arch)
	if arch == "" {
		arch = "x64"
	}
	tagType := in.TagType
	if tagType <= 0 {
		tagType = 1
	}

	sizeBytes, sha256Val, relPath, localFileName, err := s.storage.SaveUploadedPackage(
		in.FileHeader, softwareID, swName, osName, in.Version, arch,
	)
	if err != nil {
		rollbackNewSoftware()
		return nil, fmt.Errorf("保存文件失败: %w", err)
	}

	formattedSize := FormatFileSize(sizeBytes)

	var id int64
	var oldLocalPath string
	existErr := s.db.QueryRow(`
		SELECT id, COALESCE(local_file_path, '')
		FROM tool_package
		WHERE software_id = ? AND version = ? AND os = ? AND arch = ?
		LIMIT 1
	`, softwareID, in.Version, osName, arch).Scan(&id, &oldLocalPath)

	if existErr == nil && id > 0 {
		// 同 (software_id, version, os, arch) 重复上传时原地覆盖，避免产生重复行并回收旧物理文件
		_, err = s.db.Exec(`
			UPDATE tool_package SET
				size = ?, size_bytes = ?, sha256 = ?,
				local_file_path = ?, local_file_name = ?, file_status = 1,
				tag_type = ?, changelog = ?, publish_time = ?
			WHERE id = ?
		`, formattedSize, sizeBytes, sha256Val, relPath, localFileName, tagType, in.Changelog, publishTime, id)
		if err != nil {
			_ = s.storage.DeleteFile(relPath)
			rollbackNewSoftware()
			return nil, fmt.Errorf("数据库记录更新失败: %w", err)
		}
		if oldLocalPath != "" && oldLocalPath != relPath {
			var refCount int
			if s.db.QueryRow("SELECT COUNT(*) FROM tool_package WHERE local_file_path = ?", oldLocalPath).Scan(&refCount) == nil && refCount == 0 {
				_ = s.storage.DeleteFile(oldLocalPath)
			}
		}
	} else {
		res, err := s.db.Exec(`
			INSERT INTO tool_package (
				software_id, version, os, arch, size, size_bytes, sha256,
				local_file_path, local_file_name, file_status, tag_type,
				changelog, publish_time, download_count
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, 1, ?, ?, ?, 0)
		`, softwareID, in.Version, osName, arch, formattedSize, sizeBytes, sha256Val, relPath, localFileName, tagType, in.Changelog, publishTime)
		if err != nil {
			// Clean up file and newly created empty software on failure
			_ = s.storage.DeleteFile(relPath)
			rollbackNewSoftware()
			return nil, fmt.Errorf("数据库记录创建失败: %w", err)
		}

		id, err = res.LastInsertId()
		if err != nil {
			rollbackNewSoftware()
			return nil, err
		}
	}

	// Update software latest version and enforce retention policy
	s.software.RefreshLatestVersion(softwareID)
	s.software.PruneSupersededPackages(softwareID)

	return &model.Package{
		ID:            id,
		SoftwareID:    softwareID,
		SoftwareName:  swName,
		Version:       in.Version,
		OS:            osName,
		Arch:          arch,
		Size:          formattedSize,
		SizeBytes:     sizeBytes,
		SHA256:        sha256Val,
		LocalFilePath: relPath,
		LocalFileName: localFileName,
		FileStatus:    1,
		TagType:       tagType,
		Changelog:     in.Changelog,
		PublishTime:   publishTime,
		DownloadCount: 0,
	}, nil
}

type LocalImportItem struct {
	AbsolutePath string `json:"absolute_path"`
	SoftwareID   int64  `json:"software_id"`
	SoftwareName string `json:"software_name"`
	CategoryID   int64  `json:"category_id"`
	Version      string `json:"version"`
	OS           string `json:"os"`
	Arch         string `json:"arch"`
	TagType      int    `json:"tag_type"`
	PublishTime  string `json:"publish_time"`
	Changelog    string `json:"changelog"`
	MoveFile     bool   `json:"move_file"`
}

func (s *PackageService) ImportLocalFile(item LocalImportItem) (*model.Package, error) {
	// If SoftwareID <= 0, check if we should auto-create software
	if item.SoftwareID <= 0 {
		swName := strings.TrimSpace(item.SoftwareName)
		if swName == "" {
			return nil, fmt.Errorf("必须指定所属软件或输入软件名称")
		}

		// Check if software already exists by name
		var existingID int64
		err := s.db.QueryRow("SELECT id FROM tool_software WHERE name = ?", swName).Scan(&existingID)
		if err == nil && existingID > 0 {
			item.SoftwareID = existingID
		} else {
			// Auto create software
			catID := item.CategoryID
			if catID <= 0 {
				_ = s.db.QueryRow("SELECT id FROM tool_category WHERE status = 1 ORDER BY sort ASC, id ASC LIMIT 1").Scan(&catID)
				if catID <= 0 {
					catID = 1
				}
			}

			newSw, err := s.software.Create(&model.Software{
				CategoryID: catID,
				Name:       swName,
				LatestVer:  item.Version,
				Status:     1,
				Desc:       "自动扫盘导入生成的软件条目",
			})
			if err != nil {
				return nil, fmt.Errorf("自动创建软件 [%s] 失败: %w", swName, err)
			}
			item.SoftwareID = newSw.ID
		}
	} else {
		// Verify existing software exists
		var swExists bool
		err := s.db.QueryRow("SELECT 1 FROM tool_software WHERE id = ?", item.SoftwareID).Scan(&swExists)
		if err != nil || !swExists {
			return nil, fmt.Errorf("指定的软件不存在 (ID: %d)", item.SoftwareID)
		}
	}

	if item.PublishTime == "" {
		item.PublishTime = time.Now().Format("2006-01-02")
	}
	if item.TagType <= 0 {
		item.TagType = 1
	}
	if item.OS == "" {
		item.OS = "All"
	}
	if item.Arch == "" {
		item.Arch = "all"
	}
	if item.Version == "" {
		item.Version = "1.0.0"
	}

	var swName string
	_ = s.db.QueryRow("SELECT name FROM tool_software WHERE id = ?", item.SoftwareID).Scan(&swName)
	if swName == "" {
		swName = item.SoftwareName
	}

	sizeBytes, sha256Val, relPath, localFileName, err := s.storage.ArchiveLocalFile(
		item.AbsolutePath, item.SoftwareID, swName, item.OS, item.Version, item.Arch, item.MoveFile,
	)
	if err != nil {
		return nil, fmt.Errorf("处理本地文件失败: %w", err)
	}

	formattedSize := FormatFileSize(sizeBytes)

	res, err := s.db.Exec(`
		INSERT INTO tool_package (
			software_id, version, os, arch, size, size_bytes, sha256,
			local_file_path, local_file_name, file_status, tag_type,
			changelog, publish_time, download_count
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, 1, ?, ?, ?, 0)
	`, item.SoftwareID, item.Version, item.OS, item.Arch, formattedSize, sizeBytes, sha256Val, relPath, localFileName, item.TagType, item.Changelog, item.PublishTime)
	if err != nil {
		return nil, fmt.Errorf("数据库记录创建失败: %w", err)
	}

	id, err := res.LastInsertId()
	if err != nil {
		return nil, err
	}

	// Update software latest version and enforce retention policy
	s.software.RefreshLatestVersion(item.SoftwareID)
	s.software.PruneSupersededPackages(item.SoftwareID)

	return &model.Package{
		ID:            id,
		SoftwareID:    item.SoftwareID,
		Version:       item.Version,
		OS:            item.OS,
		Arch:          item.Arch,
		Size:          formattedSize,
		SizeBytes:     sizeBytes,
		SHA256:        sha256Val,
		LocalFilePath: relPath,
		LocalFileName: localFileName,
		FileStatus:    1,
		TagType:       item.TagType,
		Changelog:     item.Changelog,
		PublishTime:   item.PublishTime,
		DownloadCount: 0,
	}, nil
}

func (s *PackageService) Update(p *model.Package) error {
	_, err := s.db.Exec(`
		UPDATE tool_package 
		SET version = ?, os = ?, arch = ?, tag_type = ?, changelog = ?, publish_time = ?
		WHERE id = ?
	`, p.Version, p.OS, p.Arch, p.TagType, p.Changelog, p.PublishTime, p.ID)
	if err == nil {
		s.software.RefreshLatestVersion(p.SoftwareID)
	}
	return err
}

func (s *PackageService) Delete(id int64, deletePhysicalFile bool) error {
	pkg, err := s.GetByID(id)
	if err != nil {
		return err
	}

	if deletePhysicalFile {
		_ = s.storage.DeleteFile(pkg.LocalFilePath)
	}

	_, err = s.db.Exec("DELETE FROM tool_package WHERE id = ?", id)
	if err == nil {
		s.software.RefreshLatestVersion(pkg.SoftwareID)
	}
	return err
}

func (s *PackageService) RecordDownload(packageID int64, softwareID int64, clientIP string, userAgent string) {
	// Execute async to never block file download stream
	go func() {
		_, _ = s.db.Exec("UPDATE tool_package SET download_count = download_count + 1 WHERE id = ?", packageID)
		_, _ = s.db.Exec("UPDATE tool_software SET download_count = download_count + 1 WHERE id = ?", softwareID)
		_, _ = s.db.Exec("INSERT INTO tool_download_log (package_id, software_id, client_ip, user_agent) VALUES (?, ?, ?, ?)",
			packageID, softwareID, clientIP, userAgent)
	}()
}

// CheckSingleFile checks and updates status of single package
func (s *PackageService) CheckSingleFile(id int64) (int, error) {
	pkg, err := s.GetByID(id)
	if err != nil {
		return 0, err
	}

	status, err := s.storage.CheckFileIntegrity(pkg.LocalFilePath, pkg.SHA256)
	_, _ = s.db.Exec("UPDATE tool_package SET file_status = ? WHERE id = ?", status, id)
	return status, err
}

// CheckAllFiles checks and updates status of all packages
func (s *PackageService) CheckAllFiles() (map[string]int, error) {
	rows, err := s.db.Query("SELECT id, local_file_path, sha256 FROM tool_package")
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	results := map[string]int{
		"total":     0,
		"normal":    0,
		"missing":   0,
		"corrupted": 0,
	}

	type item struct {
		id     int64
		path   string
		sha256 string
	}
	var items []item
	for rows.Next() {
		var it item
		if err := rows.Scan(&it.id, &it.path, &it.sha256); err == nil {
			items = append(items, it)
		}
	}

	for _, it := range items {
		results["total"]++
		status, _ := s.storage.CheckFileIntegrity(it.path, it.sha256)
		switch status {
		case 1:
			results["normal"]++
		case 2:
			results["missing"]++
		case 3:
			results["corrupted"]++
		}
		_, _ = s.db.Exec("UPDATE tool_package SET file_status = ? WHERE id = ?", status, it.id)
	}

	return results, nil
}

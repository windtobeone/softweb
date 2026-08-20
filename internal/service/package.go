package service

import (
	"database/sql"
	"fmt"
	"mime/multipart"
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
	return list, nil
}

func (s *PackageService) UploadAndCreate(
	fileHeader *multipart.FileHeader,
	softwareID int64,
	version string,
	osName string,
	arch string,
	tagType int,
	changelog string,
	publishTime string,
) (*model.Package, error) {
	// Verify software exists
	var swExists bool
	err := s.db.QueryRow("SELECT 1 FROM tool_software WHERE id = ?", softwareID).Scan(&swExists)
	if err != nil {
		return nil, fmt.Errorf("指定的软件不存在 (ID: %d)", softwareID)
	}

	if publishTime == "" {
		publishTime = time.Now().Format("2006-01-02")
	}

	sizeBytes, sha256Val, relPath, localFileName, err := s.storage.SaveUploadedPackage(
		fileHeader, softwareID, osName, version, arch,
	)
	if err != nil {
		return nil, fmt.Errorf("保存文件失败: %w", err)
	}

	formattedSize := FormatFileSize(sizeBytes)

	res, err := s.db.Exec(`
		INSERT INTO tool_package (
			software_id, version, os, arch, size, size_bytes, sha256,
			local_file_path, local_file_name, file_status, tag_type,
			changelog, publish_time, download_count
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, 1, ?, ?, ?, 0)
	`, softwareID, version, osName, arch, formattedSize, sizeBytes, sha256Val, relPath, localFileName, tagType, changelog, publishTime)
	if err != nil {
		// Clean up file on failure
		_ = s.storage.DeleteFile(relPath)
		return nil, fmt.Errorf("数据库记录创建失败: %w", err)
	}

	id, err := res.LastInsertId()
	if err != nil {
		return nil, err
	}

	// Update software latest version and update_time
	s.software.RefreshLatestVersion(softwareID)

	return &model.Package{
		ID:            id,
		SoftwareID:    softwareID,
		Version:       version,
		OS:            osName,
		Arch:          arch,
		Size:          formattedSize,
		SizeBytes:     sizeBytes,
		SHA256:        sha256Val,
		LocalFilePath: relPath,
		LocalFileName: localFileName,
		FileStatus:    1,
		TagType:       tagType,
		Changelog:     changelog,
		PublishTime:   publishTime,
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

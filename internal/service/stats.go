package service

import (
	"database/sql"

	"softweb/internal/database"
)

type StatsService struct {
	db      *database.DB
	storage *StorageService
}

func NewStatsService(db *database.DB, storage *StorageService) *StatsService {
	return &StatsService{db: db, storage: storage}
}

type SystemStats struct {
	SoftwareCount       int64  `json:"software_count"`
	ActiveSoftwareCount int64  `json:"active_software_count"`
	PackageCount        int64  `json:"package_count"`
	NormalPackageCount  int64  `json:"normal_package_count"`
	CategoryCount       int64  `json:"category_count"`
	TotalDownloads      int64  `json:"total_downloads"`
	TotalSizeBytes      int64  `json:"total_size_bytes"`
	TotalSizeStr        string `json:"total_size_str"`
}

func (s *StatsService) GetStats() (*SystemStats, error) {
	var stats SystemStats

	_ = s.db.QueryRow("SELECT COUNT(*) FROM tool_software").Scan(&stats.SoftwareCount)
	_ = s.db.QueryRow(`
		SELECT COUNT(*) FROM tool_software s
		WHERE s.status = 1 AND EXISTS (
			SELECT 1 FROM tool_package p 
			WHERE p.software_id = s.id AND p.file_status = 1 AND p.tag_type != 3
		)
	`).Scan(&stats.ActiveSoftwareCount)

	_ = s.db.QueryRow("SELECT COUNT(*) FROM tool_package").Scan(&stats.PackageCount)
	_ = s.db.QueryRow("SELECT COUNT(*) FROM tool_package WHERE file_status = 1").Scan(&stats.NormalPackageCount)
	_ = s.db.QueryRow("SELECT COUNT(*) FROM tool_category WHERE status = 1").Scan(&stats.CategoryCount)

	var totalDownloads sql.NullInt64
	_ = s.db.QueryRow("SELECT SUM(download_count) FROM tool_software").Scan(&totalDownloads)
	if totalDownloads.Valid {
		stats.TotalDownloads = totalDownloads.Int64
	}

	var totalSize sql.NullInt64
	// Calculate disk size only for healthy/existing packages
	_ = s.db.QueryRow("SELECT SUM(size_bytes) FROM tool_package WHERE file_status = 1").Scan(&totalSize)
	if totalSize.Valid {
		stats.TotalSizeBytes = totalSize.Int64
	}
	stats.TotalSizeStr = FormatFileSize(stats.TotalSizeBytes)

	return &stats, nil
}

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
	SoftwareCount  int64  `json:"software_count"`
	PackageCount   int64  `json:"package_count"`
	CategoryCount  int64  `json:"category_count"`
	TotalDownloads int64  `json:"total_downloads"`
	TotalSizeBytes int64  `json:"total_size_bytes"`
	TotalSizeStr   string `json:"total_size_str"`
}

func (s *StatsService) GetStats() (*SystemStats, error) {
	var stats SystemStats

	_ = s.db.QueryRow("SELECT COUNT(*) FROM tool_software").Scan(&stats.SoftwareCount)
	_ = s.db.QueryRow("SELECT COUNT(*) FROM tool_package").Scan(&stats.PackageCount)
	_ = s.db.QueryRow("SELECT COUNT(*) FROM tool_category").Scan(&stats.CategoryCount)

	var totalDownloads sql.NullInt64
	_ = s.db.QueryRow("SELECT SUM(download_count) FROM tool_software").Scan(&totalDownloads)
	if totalDownloads.Valid {
		stats.TotalDownloads = totalDownloads.Int64
	}

	var totalSize sql.NullInt64
	_ = s.db.QueryRow("SELECT SUM(size_bytes) FROM tool_package").Scan(&totalSize)
	if totalSize.Valid {
		stats.TotalSizeBytes = totalSize.Int64
	}
	stats.TotalSizeStr = FormatFileSize(stats.TotalSizeBytes)

	return &stats, nil
}

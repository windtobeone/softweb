package service

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"softweb/internal/config"
	"softweb/internal/database"
	"softweb/internal/model"
)

type SyncService struct {
	db           *database.DB
	storageSvc   *StorageService
	softwareSvc  *SoftwareService
	cfg          *config.Config
	iconResolver *IconResolver
}

func NewSyncService(db *database.DB, storageSvc *StorageService, softwareSvc *SoftwareService, cfgs ...*config.Config) *SyncService {
	var cfg *config.Config
	if len(cfgs) > 0 {
		cfg = cfgs[0]
	}
	var resolver *IconResolver
	if storageSvc != nil {
		resolver = NewIconResolver(db, storageSvc, cfg)
	}
	return &SyncService{
		db:           db,
		storageSvc:   storageSvc,
		softwareSvc:  softwareSvc,
		cfg:          cfg,
		iconResolver: resolver,
	}
}


// IngestPackageRequest Webhook 传入的单包元数据
type IngestPackageRequest struct {
	SoftwareName     string `json:"software_name"`
	Source           string `json:"source"`
	SourceSoftwareID string `json:"source_software_id"`
	CategoryName     string `json:"category_name"`
	CategoryID       int64  `json:"category_id"`
	Version          string `json:"version"`
	OS               string `json:"os"`
	Arch             string `json:"arch"`
	IconURL          string `json:"icon_url"`
	SHA256           string `json:"sha256"`
	SizeBytes        int64  `json:"size_bytes"`
	LocalFilePath    string `json:"local_file_path"`
	LocalFileName    string `json:"local_file_name"`
	Changelog        string `json:"changelog"`
	PublishTime      string `json:"publish_time"`
	TagType          int    `json:"tag_type"` // 1: 稳定版, 2: 测试版
}

// IngestPackage 接收 soft-sync 的 Webhook 推送，原子性入库
func (s *SyncService) IngestPackage(req *IngestPackageRequest) (*model.Package, error) {
	req.SoftwareName = strings.TrimSpace(req.SoftwareName)
	if req.SoftwareName == "" {
		if req.LocalFileName != "" {
			req.SoftwareName = strings.TrimSuffix(req.LocalFileName, filepath.Ext(req.LocalFileName))
		} else {
			req.SoftwareName = "常用软件"
		}
	}

	if req.Version == "" || req.LocalFilePath == "" {
		return nil, fmt.Errorf("version and local_file_path are required")
	}
	if s.storageSvc != nil {
		if _, err := s.storageSvc.ResolveSafePath(req.LocalFilePath); err != nil {
			return nil, fmt.Errorf("invalid local_file_path: %w", err)
		}
	}
	if strings.TrimSpace(req.LocalFileName) != "" {
		req.LocalFileName = filepath.Base(strings.ReplaceAll(strings.TrimSpace(req.LocalFileName), "\\", "/"))
	}

	if req.TagType <= 0 {
		req.TagType = 1 // 默认为稳定版
	}
	if req.PublishTime == "" {
		req.PublishTime = time.Now().Format("2006-01-02")
	}
	if req.OS == "" {
		req.OS = "Windows"
	}
	if req.Arch == "" {
		req.Arch = "x64"
	}

	// 0. 在开启 SQLite 写事务前先完成图标多级解析与本地化下载，防止网络 IO 阻塞数据库锁
	resolvedIcon := strings.TrimSpace(req.IconURL)
	existingLocalIcon := ""
	if matched, findErr := findSamePlatformSoftware(s.db, req.SoftwareName, req.SourceSoftwareID, req.OS); findErr == nil {
		existingLocalIcon = matched.icon
	}
	if strings.HasPrefix(existingLocalIcon, IconRoutePrefix) {
		resolvedIcon = existingLocalIcon
	} else if s.iconResolver != nil {
		if localIcon := s.iconResolver.ResolveAndCacheIcon(context.Background(), IconLookupInput{
			DirectIconURL:    resolvedIcon,
			SoftwareName:     req.SoftwareName,
			Source:           req.Source,
			SourceSoftwareID: req.SourceSoftwareID,
			OS:               req.OS,
		}); localIcon != "" {
			resolvedIcon = localIcon
		}
	}

	tx, err := s.db.Begin()
	if err != nil {
		return nil, fmt.Errorf("failed to begin transaction: %w", err)
	}
	defer tx.Rollback()

	// 1. 确保分类存在（优先继承订阅表指定的 category_id，避免覆盖管理员选定的目标分类）
	categoryID := req.CategoryID
	if categoryID <= 0 && strings.TrimSpace(req.SourceSoftwareID) != "" {
		var subCatID int64
		if subErr := tx.QueryRow("SELECT category_id FROM tool_sync_subscription WHERE software_id = ? LIMIT 1", strings.TrimSpace(req.SourceSoftwareID)).Scan(&subCatID); subErr == nil && subCatID > 0 {
			var exists int
			if tx.QueryRow("SELECT 1 FROM tool_category WHERE id = ? LIMIT 1", subCatID).Scan(&exists) == nil && exists == 1 {
				categoryID = subCatID
			}
		}
	}
	if categoryID <= 0 {
		catName := strings.TrimSpace(req.CategoryName)
		if catName == "" || catName == "未分类" {
			catName = "常用工具"
		}
		req.CategoryName = catName
		// 查找或创建分类
		err := tx.QueryRow("SELECT id FROM tool_category WHERE name = ?", req.CategoryName).Scan(&categoryID)
		if err == sql.ErrNoRows {
			res, err := tx.Exec("INSERT INTO tool_category (name, sort, status) VALUES (?, 0, 1)", req.CategoryName)
			if err != nil {
				return nil, fmt.Errorf("failed to create category %s: %w", req.CategoryName, err)
			}
			categoryID, _ = res.LastInsertId()
		} else if err != nil {
			return nil, fmt.Errorf("failed to query category: %w", err)
		}
	}

	// 2. 使用预处理后的本地化图标路径
	finalIcon := resolvedIcon

	// 3. 查找或创建软件主表记录（跨平台严格分端隔离；同平台跨源按 source_software_id -> 名称 -> 别名组自动归并）
	var softwareID int64
	matchedSw, err := findSamePlatformSoftware(tx, req.SoftwareName, req.SourceSoftwareID, req.OS)

	if err == sql.ErrNoRows {
		res, err := tx.Exec(`
			INSERT INTO tool_software (category_id, name, icon, desc, latest_ver, status, source, source_software_id, update_time)
			VALUES (?, ?, ?, ?, ?, 1, ?, ?, CURRENT_TIMESTAMP)
		`, categoryID, req.SoftwareName, finalIcon, req.Changelog, req.Version, req.Source, req.SourceSoftwareID)
		if err != nil {
			return nil, fmt.Errorf("failed to create software %s: %w", req.SoftwareName, err)
		}
		softwareID, _ = res.LastInsertId()
	} else if err != nil {
		return nil, fmt.Errorf("failed to query software: %w", err)
	} else {
		softwareID = matchedSw.id
		updateIcon := matchedSw.icon
		if (updateIcon == "" || strings.HasPrefix(updateIcon, "http://") || strings.HasPrefix(updateIcon, "https://")) && finalIcon != "" {
			updateIcon = finalIcon
		}
		updateSrc := matchedSw.src
		if updateSrc == "" && req.Source != "" {
			updateSrc = req.Source
		}
		updateSrcID := matchedSw.srcID
		if updateSrcID == "" && req.SourceSoftwareID != "" {
			updateSrcID = req.SourceSoftwareID
		}
		updateDesc := matchedSw.desc
		if strings.TrimSpace(updateDesc) == "" && strings.TrimSpace(req.Changelog) != "" {
			updateDesc = req.Changelog
		}
		_, _ = tx.Exec("UPDATE tool_software SET icon = ?, desc = ?, source = ?, source_software_id = ?, update_time = CURRENT_TIMESTAMP WHERE id = ?",
			updateIcon, updateDesc, updateSrc, updateSrcID, softwareID)
	}

	// 4. 检查当前软件包版本是否已存在
	var pkgID int64
	var oldLocalFilePath string
	sizeFormatted := FormatFileSize(req.SizeBytes)
	err = tx.QueryRow(`
		SELECT id, COALESCE(local_file_path, '') FROM tool_package 
		WHERE software_id = ? AND version = ? AND os = ? AND arch = ?
	`, softwareID, req.Version, req.OS, req.Arch).Scan(&pkgID, &oldLocalFilePath)

	if err == sql.ErrNoRows {
		// 插入新版本包
		res, err := tx.Exec(`
			INSERT INTO tool_package (
				software_id, version, os, arch, size, size_bytes, sha256,
				local_file_path, local_file_name, file_status, tag_type,
				changelog, publish_time, download_count
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, 1, ?, ?, ?, 0)
		`, softwareID, req.Version, req.OS, req.Arch, sizeFormatted, req.SizeBytes, strings.ToLower(req.SHA256),
			req.LocalFilePath, req.LocalFileName, req.TagType, req.Changelog, req.PublishTime)
		if err != nil {
			return nil, fmt.Errorf("failed to insert package: %w", err)
		}
		pkgID, _ = res.LastInsertId()
	} else if err != nil {
		return nil, fmt.Errorf("failed to check package existence: %w", err)
	} else {
		// 已存在则更新文件路径、哈希与大小
		_, err = tx.Exec(`
			UPDATE tool_package SET
				size = ?, size_bytes = ?, sha256 = ?, local_file_path = ?,
				local_file_name = ?, file_status = 1, tag_type = ?, changelog = ?, publish_time = ?
			WHERE id = ?
		`, sizeFormatted, req.SizeBytes, strings.ToLower(req.SHA256), req.LocalFilePath,
			req.LocalFileName, req.TagType, req.Changelog, req.PublishTime, pkgID)
		if err != nil {
			return nil, fmt.Errorf("failed to update existing package: %w", err)
		}
	}

	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("failed to commit transaction: %w", err)
	}

	// 若覆盖了同版本同架构包且物理路径发生变更，安全回收旧物理文件（确认无其他包引用）
	if oldLocalFilePath != "" && oldLocalFilePath != req.LocalFilePath && s.storageSvc != nil {
		var refCount int
		if err := s.db.QueryRow("SELECT COUNT(*) FROM tool_package WHERE local_file_path = ?", oldLocalFilePath).Scan(&refCount); err == nil && refCount == 0 {
			_ = s.storageSvc.DeleteFile(oldLocalFilePath)
		}
	}

	// 5. 同步刷新真实最高版本号并执行历史版本保留淘汰 (Storage GC)
	if s.softwareSvc != nil {
		s.softwareSvc.RefreshLatestVersion(softwareID)
		s.softwareSvc.PruneSupersededPackages(softwareID)
	}

	return &model.Package{
		ID:            pkgID,
		SoftwareID:    softwareID,
		SoftwareName:  req.SoftwareName,
		Version:       req.Version,
		OS:            req.OS,
		Arch:          req.Arch,
		Size:          sizeFormatted,
		SizeBytes:     req.SizeBytes,
		SHA256:        strings.ToLower(req.SHA256),
		LocalFilePath: req.LocalFilePath,
		LocalFileName: req.LocalFileName,
		FileStatus:    1,
		TagType:       req.TagType,
		Changelog:     req.Changelog,
		PublishTime:   req.PublishTime,
	}, nil
}

// PruneSupersededPackages 自动清理软件超期历史版本，释放物理磁盘空间 (Storage GC)
func (s *SyncService) PruneSupersededPackages(softwareID int64) {
	if s.softwareSvc != nil {
		s.softwareSvc.PruneSupersededPackages(softwareID)
	}
}

// SaveCatalogBatch 批量保存/更新软件大盘索引
func (s *SyncService) SaveCatalogBatch(items []*model.SyncCatalog) error {
	if len(items) == 0 {
		return nil
	}

	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	stmt, err := tx.Prepare(`
		INSERT INTO tool_sync_catalog (id, name, publisher, latest_version, os, source, description, homepage, moniker, tags, norm_names, commands, update_time)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, CURRENT_TIMESTAMP)
		ON CONFLICT(id) DO UPDATE SET
			name = excluded.name,
			publisher = excluded.publisher,
			latest_version = excluded.latest_version,
			os = excluded.os,
			source = excluded.source,
			description = excluded.description,
			homepage = excluded.homepage,
			moniker = excluded.moniker,
			tags = excluded.tags,
			norm_names = excluded.norm_names,
			commands = excluded.commands,
			update_time = CURRENT_TIMESTAMP
	`)
	if err != nil {
		return err
	}
	defer stmt.Close()

	for _, item := range items {
		_, err := stmt.Exec(
			item.ID, item.Name, item.Publisher, item.LatestVersion,
			item.OS, item.Source, item.Description, item.Homepage,
			item.Moniker, item.Tags, item.NormNames, item.Commands,
		)
		if err != nil {
			return fmt.Errorf("failed to save catalog item %s: %w", item.ID, err)
		}
	}

	// 同步更新 FTS5 索引表 (先删后插，避免累积重复记录)
	delFtsStmt, _ := tx.Prepare(`DELETE FROM tool_sync_catalog_fts WHERE id = ?`)
	if delFtsStmt != nil {
		defer delFtsStmt.Close()
	}
	ftsStmt, err := tx.Prepare(`
		INSERT INTO tool_sync_catalog_fts (id, name, pinyin_initials, pinyin_full)
		VALUES (?, ?, ?, ?)
	`)
	if err == nil {
		defer ftsStmt.Close()
		for _, item := range items {
			if delFtsStmt != nil {
				_, _ = delFtsStmt.Exec(item.ID)
			}
			norm := item.NormNames
			if norm == "" {
				norm = item.Name
			}
			_, _ = ftsStmt.Exec(item.ID, item.Name, norm, strings.ToLower(item.Name))
		}
	}

	return tx.Commit()
}

// RebuildCatalogFTSIndex 全量重建 FTS5 全文索引，清理历史孤儿与重复数据
func (s *SyncService) RebuildCatalogFTSIndex() error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	_, _ = tx.Exec("DELETE FROM tool_sync_catalog_fts")
	_, err = tx.Exec(`
		INSERT INTO tool_sync_catalog_fts (id, name, pinyin_initials, pinyin_full)
		SELECT id, name, COALESCE(norm_names, name), LOWER(name) FROM tool_sync_catalog
	`)
	if err != nil {
		return err
	}
	return tx.Commit()
}

func (s *SyncService) getEnabledSources() []string {
	if s.cfg == nil {
		return []string{"qq_soft", "360_soft", "winget", "brew_cask", "custom"}
	}
	var res []string
	if s.cfg.Sources.QQSoft.Enabled {
		res = append(res, "qq_soft")
	}
	if s.cfg.Sources.Soft360.Enabled {
		res = append(res, "360_soft")
	}
	if s.cfg.Sources.Winget.Enabled {
		res = append(res, "winget")
	}
	if s.cfg.Sources.BrewCask.Enabled {
		res = append(res, "brew_cask")
	}
	if s.cfg.Sources.Custom.Enabled {
		res = append(res, "custom")
	}
	return res
}

// ListCatalog 查询软件大盘列表 (支持基于 FTS5 全文索引+BM25 权重排序、名称/ID/别名/标签多维搜索、操作系统过滤、数据源过滤及分页)
func (s *SyncService) ListCatalog(keyword, osFilter, sourceFilter string, page, pageSize int) ([]*model.SyncCatalog, int, error) {
	if page <= 0 {
		page = 1
	}
	if pageSize <= 0 || pageSize > 100 {
		pageSize = 20
	}
	offset := (page - 1) * pageSize

	var conditions []string
	var args []interface{}
	var joinClause string
	var orderBy = "ORDER BY c.name ASC"

	cleanKeyword := strings.TrimSpace(keyword)
	useFTS := false

	if cleanKeyword != "" {
		// 构建严格转义的 FTS5 检索表达式：按词拆分、双引号包裹并去除保留操作符，避免 syntax error / 查询操纵
		tokens := strings.Fields(cleanKeyword)
		var ftsTerms []string
		for _, tok := range tokens {
			cleanTok := strings.NewReplacer(`"`, "", `'`, "", `*`, "", `(`, "", `)`, "", `:`, "", `^`, "", `-`, "").Replace(tok)
			cleanTok = strings.TrimSpace(cleanTok)
			if cleanTok != "" {
				ftsTerms = append(ftsTerms, fmt.Sprintf(`"%s"*`, cleanTok))
			}
		}

		if len(ftsTerms) > 0 {
			ftsQuery := strings.Join(ftsTerms, " ")
			var ftsTotal int
			if err := s.db.QueryRow("SELECT COUNT(*) FROM tool_sync_catalog_fts WHERE tool_sync_catalog_fts MATCH ?", ftsQuery).Scan(&ftsTotal); err == nil && ftsTotal > 0 {
				useFTS = true
				joinClause = "JOIN tool_sync_catalog_fts fts ON c.id = fts.id"
				conditions = append(conditions, "tool_sync_catalog_fts MATCH ?")
				args = append(args, ftsQuery)
				orderBy = "ORDER BY bm25(tool_sync_catalog_fts, 5.0, 10.0, 1.0) ASC, c.name ASC"
			}
		}

		if !useFTS {
			conditions = append(conditions, `(
				c.name LIKE ? OR c.id LIKE ? OR c.moniker LIKE ? OR c.norm_names LIKE ? OR 
				c.tags LIKE ? OR c.commands LIKE ? OR c.publisher LIKE ? OR c.description LIKE ? OR c.homepage LIKE ?
			)`)
			searchTerm := "%" + cleanKeyword + "%"
			args = append(args, searchTerm, searchTerm, searchTerm, searchTerm, searchTerm, searchTerm, searchTerm, searchTerm, searchTerm)
		}
	}

	if osFilter != "" && osFilter != "all" {
		conditions = append(conditions, "LOWER(c.os) = LOWER(?)")
		args = append(args, osFilter)
	}

	enabledSources := s.getEnabledSources()
	if len(enabledSources) == 0 {
		return []*model.SyncCatalog{}, 0, nil
	}

	if sourceFilter != "" && sourceFilter != "all" {
		isAllowed := false
		for _, es := range enabledSources {
			if es == sourceFilter {
				isAllowed = true
				break
			}
		}
		if !isAllowed {
			return []*model.SyncCatalog{}, 0, nil
		}
		conditions = append(conditions, "c.source = ?")
		args = append(args, sourceFilter)
	} else {
		placeholders := make([]string, len(enabledSources))
		for i, es := range enabledSources {
			placeholders[i] = "?"
			args = append(args, es)
		}
		conditions = append(conditions, fmt.Sprintf("c.source IN (%s)", strings.Join(placeholders, ", ")))
	}

	whereClause := ""
	if len(conditions) > 0 {
		whereClause = "WHERE " + strings.Join(conditions, " AND ")
	}

	// 统计总数
	countQuery := fmt.Sprintf("SELECT COUNT(*) FROM tool_sync_catalog c %s %s", joinClause, whereClause)
	var total int
	if err := s.db.QueryRow(countQuery, args...).Scan(&total); err != nil {
		return nil, 0, err
	}

	// 查询列表，左联 tool_sync_subscription 判断是否已订阅，并关联合并本地已有安装包物理大小
	query := fmt.Sprintf(`
		SELECT c.id, c.name, c.publisher, c.latest_version, c.os, c.source, c.description, c.homepage,
		       COALESCE(c.icon_url, ''), COALESCE(c.moniker, ''), COALESCE(c.tags, ''), COALESCE(c.norm_names, ''), COALESCE(c.commands, ''), COALESCE(c.raw_meta, ''), c.update_time,
		       CASE WHEN s.software_id IS NOT NULL THEN 1 ELSE 0 END AS is_subscribed,
		       COALESCE((
		           SELECT p.size 
		           FROM tool_package p 
		           JOIN tool_software ts ON p.software_id = ts.id 
		           WHERE p.file_status = 1 AND (LOWER(ts.name) = LOWER(c.name) OR p.local_file_path LIKE '%%/' || c.name || '/%%' OR p.local_file_path LIKE '%%\\' || c.name || '\\%%')
		           ORDER BY p.id DESC LIMIT 1
		       ), '') AS downloaded_size
		FROM tool_sync_catalog c
		%s
		LEFT JOIN tool_sync_subscription s ON c.id = s.software_id
		%s
		%s
		LIMIT ? OFFSET ?
	`, joinClause, whereClause, orderBy)


	queryArgs := append(args, pageSize, offset)
	rows, err := s.db.Query(query, queryArgs...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	var list []*model.SyncCatalog
	for rows.Next() {
		var item model.SyncCatalog
		var isSub int
		if err := rows.Scan(
			&item.ID, &item.Name, &item.Publisher, &item.LatestVersion,
			&item.OS, &item.Source, &item.Description, &item.Homepage,
			&item.IconURL, &item.Moniker, &item.Tags, &item.NormNames, &item.Commands, &item.RawMeta,
			&item.UpdateTime, &isSub, &item.DownloadedSize,
		); err != nil {
			return nil, 0, err
		}
		item.IsSubscribed = (isSub == 1)

		// 如果本地未下载但上游元数据自带体积大小，解析填入 UpstreamSize
		if item.RawMeta != "" {
			var rawObj struct {
				Size string `json:"size"`
			}
			if err := json.Unmarshal([]byte(item.RawMeta), &rawObj); err == nil && rawObj.Size != "" {
				item.UpstreamSize = rawObj.Size
			}
		}



		// 动态计算智能匹配原因
		if keyword != "" {
			kwLower := strings.ToLower(keyword)
			if item.Moniker != "" && (strings.EqualFold(item.Moniker, keyword) || strings.Contains(strings.ToLower(item.Moniker), kwLower)) {
				item.MatchReason = fmt.Sprintf("Moniker: %s", item.Moniker)
			} else if item.Commands != "" && strings.Contains(strings.ToLower(item.Commands), kwLower) {
				item.MatchReason = fmt.Sprintf("Command: %s", keyword)
			} else if item.Tags != "" && strings.Contains(strings.ToLower(item.Tags), kwLower) {
				item.MatchReason = fmt.Sprintf("Tag: %s", keyword)
			} else if item.NormNames != "" && strings.Contains(strings.ToLower(item.NormNames), kwLower) {
				item.MatchReason = fmt.Sprintf("别名: %s", keyword)
			}
		}

		list = append(list, &item)
	}



	return list, total, nil
}

// Subscribe 开启软件自动同步订阅（keepVersions=0 表示跟随系统配置中心的全局保留数）
func (s *SyncService) Subscribe(softwareID string, categoryID int64, keepVersions int) error {
	if softwareID == "" {
		return fmt.Errorf("software_id is required")
	}
	if categoryID <= 0 {
		categoryID = 1
	}
	if keepVersions < 0 {
		keepVersions = 0
	}
	if keepVersions > 100 {
		keepVersions = 100
	}

	_, err := s.db.Exec(`
		INSERT INTO tool_sync_subscription (software_id, enabled, category_id, keep_versions, last_sync_status)
		VALUES (?, 1, ?, ?, 'PENDING')
		ON CONFLICT(software_id) DO UPDATE SET
			enabled = 1,
			category_id = excluded.category_id,
			keep_versions = excluded.keep_versions
	`, softwareID, categoryID, keepVersions)

	return err
}

// Unsubscribe 取消或暂停软件订阅
func (s *SyncService) Unsubscribe(softwareID string) error {
	_, err := s.db.Exec("DELETE FROM tool_sync_subscription WHERE software_id = ?", softwareID)
	return err
}

// ListSubscriptions 查询当前全部已订阅软件列表
func (s *SyncService) ListSubscriptions() ([]*model.SyncSubscription, error) {
	rows, err := s.db.Query(`
		SELECT s.software_id, c.name, c.os, c.source, c.latest_version, s.enabled,
		       s.category_id, IFNULL(cat.name, '') AS category_name, s.keep_versions,
		       s.last_sync_time, s.last_sync_status, s.error_msg
		FROM tool_sync_subscription s
		JOIN tool_sync_catalog c ON s.software_id = c.id
		LEFT JOIN tool_category cat ON s.category_id = cat.id
		ORDER BY s.software_id ASC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var list []*model.SyncSubscription
	for rows.Next() {
		var sub model.SyncSubscription
		var lastTime sql.NullTime
		if err := rows.Scan(
			&sub.SoftwareID, &sub.SoftwareName, &sub.OS, &sub.Source, &sub.LatestVersion,
			&sub.Enabled, &sub.CategoryID, &sub.CategoryName, &sub.KeepVersions,
			&lastTime, &sub.LastSyncStatus, &sub.ErrorMsg,
		); err != nil {
			return nil, err
		}
		if lastTime.Valid {
			sub.LastSyncTime = &lastTime.Time
		}
		list = append(list, &sub)
	}

	return list, nil
}

// GetEnabledSubscriptions 获取所有处于启用状态的待同步软件清单 (供 soft-sync 执行器调用)
func (s *SyncService) GetEnabledSubscriptions() ([]*model.SyncSubscription, error) {
	rows, err := s.db.Query(`
		SELECT s.software_id, c.name, c.os, c.source, c.latest_version, s.enabled,
		       s.category_id, IFNULL(cat.name, '') AS category_name, s.keep_versions
		FROM tool_sync_subscription s
		JOIN tool_sync_catalog c ON s.software_id = c.id
		LEFT JOIN tool_category cat ON s.category_id = cat.id
		WHERE s.enabled = 1
		ORDER BY s.software_id ASC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var list []*model.SyncSubscription
	for rows.Next() {
		var sub model.SyncSubscription
		if err := rows.Scan(
			&sub.SoftwareID, &sub.SoftwareName, &sub.OS, &sub.Source, &sub.LatestVersion,
			&sub.Enabled, &sub.CategoryID, &sub.CategoryName, &sub.KeepVersions,
		); err != nil {
			return nil, err
		}
		list = append(list, &sub)
	}

	return list, nil
}

type sqlQueryer interface {
	Query(query string, args ...interface{}) (*sql.Rows, error)
	QueryRow(query string, args ...interface{}) *sql.Row
}

type swIngestMatch struct {
	id        int64
	name      string
	latestVer string
	icon      string
	src       string
	srcID     string
	desc      string
}

func isSoftwareCompatibleWithOS(q sqlQueryer, softwareID int64, targetNormOS string) bool {
	rows, err := q.Query("SELECT DISTINCT COALESCE(os, '') FROM tool_package WHERE software_id = ?", softwareID)
	if err != nil {
		return true
	}
	defer rows.Close()

	hasAnyPkg := false
	for rows.Next() {
		var osVal string
		if rows.Scan(&osVal) != nil {
			continue
		}
		hasAnyPkg = true
		pkgNorm := NormalizeOS(osVal)
		if targetNormOS == "" || targetNormOS == "common" || pkgNorm == "common" || pkgNorm == targetNormOS {
			return true
		}
	}
	// 无任何安装包的新建空白软件草稿，允许按同名称归并
	return !hasAnyPkg
}

func collectSwMatchRows(q sqlQueryer, query string, args ...interface{}) ([]swIngestMatch, error) {
	rows, err := q.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var list []swIngestMatch
	for rows.Next() {
		var m swIngestMatch
		if err := rows.Scan(&m.id, &m.name, &m.latestVer, &m.icon, &m.src, &m.srcID, &m.desc); err != nil {
			return nil, err
		}
		list = append(list, m)
	}
	return list, rows.Err()
}

func pickOSCompatibleMatch(q sqlQueryer, candidates []swIngestMatch, targetNormOS string) (swIngestMatch, bool) {
	for _, c := range candidates {
		if isSoftwareCompatibleWithOS(q, c.id, targetNormOS) {
			return c, true
		}
	}
	return swIngestMatch{}, false
}

// findSamePlatformSoftware 实现「跨平台分端隔离 + 同平台跨源归并」：
// 1. 优先精确匹配 source_software_id（且需通过同操作系统兼容性校验）
// 2. 不限 source 按软件名称大小写不敏感匹配同一平台软件
// 3. 基于双向中英文别名组（如 微信 <-> WeChat）及 catalog moniker 自动归并同平台跨源软件
func findSamePlatformSoftware(q sqlQueryer, softwareName, sourceSoftwareID, osName string) (swIngestMatch, error) {
	targetNormOS := NormalizeOS(osName)
	trimSrcID := strings.TrimSpace(sourceSoftwareID)
	trimName := strings.TrimSpace(softwareName)

	// 1. 精确 source_software_id 匹配（仍校验同平台）
	if trimSrcID != "" {
		cands, err := collectSwMatchRows(q, `
			SELECT id, name, latest_ver, COALESCE(icon, ''), COALESCE(source, ''), COALESCE(source_software_id, ''), COALESCE(desc, '')
			FROM tool_software
			WHERE source_software_id = ?
			ORDER BY id ASC
		`, trimSrcID)
		if err != nil {
			return swIngestMatch{}, err
		}
		if hit, ok := pickOSCompatibleMatch(q, cands, targetNormOS); ok {
			return hit, nil
		}
	}

	// 2. 跨源同平台精确名称匹配（去掉 source 隔离限制）
	if trimName != "" {
		cands, err := collectSwMatchRows(q, `
			SELECT id, name, latest_ver, COALESCE(icon, ''), COALESCE(source, ''), COALESCE(source_software_id, ''), COALESCE(desc, '')
			FROM tool_software
			WHERE LOWER(TRIM(name)) = LOWER(?)
			ORDER BY id ASC
		`, trimName)
		if err != nil {
			return swIngestMatch{}, err
		}
		if hit, ok := pickOSCompatibleMatch(q, cands, targetNormOS); ok {
			return hit, nil
		}
	}

	// 3. 基于归一化别名键（双向别名表 + 目录 moniker）跨源同平台自动归并
	candidateNames := []string{trimName}
	if trimSrcID != "" {
		var moniker string
		_ = q.QueryRow(`SELECT COALESCE(moniker, '') FROM tool_sync_catalog WHERE id = ? LIMIT 1`, trimSrcID).Scan(&moniker)
		if len(normalizeTokenKey(moniker)) >= 3 {
			candidateNames = append(candidateNames, moniker)
		}
	}
	targetKeys := equivalentSoftwareNameKeys(candidateNames...)
	if len(targetKeys) == 0 {
		return swIngestMatch{}, sql.ErrNoRows
	}

	allRows, err := collectSwMatchRows(q, `
		SELECT id, name, latest_ver, COALESCE(icon, ''), COALESCE(source, ''), COALESCE(source_software_id, ''), COALESCE(desc, '')
		FROM tool_software
		ORDER BY id ASC
	`)
	if err != nil {
		return swIngestMatch{}, err
	}

	var aliasMatched []swIngestMatch
	for _, item := range allRows {
		itemKeys := equivalentSoftwareNameKeys(item.name)
		matched := false
		for k := range itemKeys {
			if targetKeys[k] {
				matched = true
				break
			}
		}
		if matched {
			aliasMatched = append(aliasMatched, item)
		}
	}
	if hit, ok := pickOSCompatibleMatch(q, aliasMatched, targetNormOS); ok {
		return hit, nil
	}
	return swIngestMatch{}, sql.ErrNoRows
}

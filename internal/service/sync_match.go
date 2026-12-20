package service

import (
	"database/sql"
	"strings"
)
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

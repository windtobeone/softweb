package fetcher

import (
	"encoding/json"
	"fmt"
	"log"
	"math"
	"strconv"
	"strings"

	"softweb/internal/database"
	"softweb/internal/parser"
)

// domesticCatalogEntry holds normalized catalog metadata collected by domestic app-store fetchers
// (qq_soft and 360_soft) before deduplication and batch SQLite persistence.
type domesticCatalogEntry struct {
	ID         string
	Name       string
	Version    string
	Size       string
	Desc       string
	IconURL    string
	Categories []string
	DetailURL  string
}

// catalogDedupeCandidate represents a domestic catalog entry participating in same-name deduplication.
type catalogDedupeCandidate struct {
	ID         string
	Name       string
	Version    string
	SizeStr    string
	Categories []string
}

func normalizeCatalogNameKey(name string) string {
	return strings.ToLower(strings.TrimSpace(name))
}

func parseSizeBytesApprox(sizeStr string) int64 {
	s := strings.ToUpper(strings.TrimSpace(sizeStr))
	if s == "" {
		return 0
	}
	var multiplier float64 = 1
	switch {
	case strings.HasSuffix(s, "GB"):
		multiplier = 1024 * 1024 * 1024
		s = strings.TrimSpace(strings.TrimSuffix(s, "GB"))
	case strings.HasSuffix(s, "G"):
		multiplier = 1024 * 1024 * 1024
		s = strings.TrimSpace(strings.TrimSuffix(s, "G"))
	case strings.HasSuffix(s, "MB"):
		multiplier = 1024 * 1024
		s = strings.TrimSpace(strings.TrimSuffix(s, "MB"))
	case strings.HasSuffix(s, "M"):
		multiplier = 1024 * 1024
		s = strings.TrimSpace(strings.TrimSuffix(s, "M"))
	case strings.HasSuffix(s, "KB"):
		multiplier = 1024
		s = strings.TrimSpace(strings.TrimSuffix(s, "KB"))
	case strings.HasSuffix(s, "K"):
		multiplier = 1024
		s = strings.TrimSpace(strings.TrimSuffix(s, "K"))
	case strings.HasSuffix(s, "B"):
		s = strings.TrimSpace(strings.TrimSuffix(s, "B"))
	}
	val, err := strconv.ParseFloat(s, 64)
	if err != nil || val <= 0 || math.IsNaN(val) || math.IsInf(val, 0) {
		return 0
	}
	return int64(val * multiplier)
}

func extractNumericCatalogID(id string) int64 {
	trimmed := strings.TrimSpace(id)
	if idx := strings.LastIndex(trimmed, "."); idx != -1 && idx+1 < len(trimmed) {
		trimmed = trimmed[idx+1:]
	}
	n, err := strconv.ParseInt(trimmed, 10, 64)
	if err != nil || n < 0 {
		return math.MaxInt64
	}
	return n
}

func hasOfficialZoneTag(cats []string) bool {
	for _, c := range cats {
		if strings.TrimSpace(c) == "腾讯专区" {
			return true
		}
	}
	return false
}

func splitTagsList(tags string) []string {
	if strings.TrimSpace(tags) == "" {
		return nil
	}
	parts := strings.Split(tags, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if t := strings.TrimSpace(p); t != "" {
			out = append(out, t)
		}
	}
	return out
}

// isBetterCatalogCandidate returns true if candidate a should win over b when both belong to the
// same domestic source and share the exact same normalized display name.
// Priority:
//  1. Non-placeholder version beats placeholder ("", "最新版", "latest")
//  2. Higher semantic version (parser.CompareVersions), or more version segments on tie
//  3. Official zone tag ("腾讯专区") beats entries without it
//  4. More category tags
//  5. Larger valid package size (prefers full x64 installer over small stubs)
//  6. Smaller numeric catalog ID (canonical legacy primary ID)
//  7. Deterministic lexicographical ID tiebreaker
func isBetterCatalogCandidate(a, b catalogDedupeCandidate) bool {
	aPlaceholder := isPlaceholderVer(a.Version)
	bPlaceholder := isPlaceholderVer(b.Version)
	if aPlaceholder != bPlaceholder {
		return !aPlaceholder
	}

	if !aPlaceholder && !bPlaceholder {
		if cmp := parser.CompareVersions(a.Version, b.Version); cmp != 0 {
			return cmp > 0
		}
		if aSeg, bSeg := countVersionSegments(a.Version), countVersionSegments(b.Version); aSeg != bSeg {
			return aSeg > bSeg
		}
	}

	aZone := hasOfficialZoneTag(a.Categories)
	bZone := hasOfficialZoneTag(b.Categories)
	if aZone != bZone {
		return aZone
	}

	if len(a.Categories) != len(b.Categories) {
		return len(a.Categories) > len(b.Categories)
	}

	aSize := parseSizeBytesApprox(a.SizeStr)
	bSize := parseSizeBytesApprox(b.SizeStr)
	if aSize != bSize {
		return aSize > bSize
	}

	aNum := extractNumericCatalogID(a.ID)
	bNum := extractNumericCatalogID(b.ID)
	if aNum != bNum {
		return aNum < bNum
	}

	return a.ID < b.ID
}

// dedupeCatalogCandidates selects one authoritative winner per normalized name group.
// Any candidate whose ID is in subscribed is always preserved alongside the winner so existing
// admin subscriptions (which hold FK ON DELETE CASCADE to tool_sync_catalog) are never removed.
func dedupeCatalogCandidates(candidates []catalogDedupeCandidate, subscribed map[string]bool) (keepIDs map[string]bool, dropIDs []string) {
	keepIDs = make(map[string]bool, len(candidates))
	winners := make(map[string]catalogDedupeCandidate, len(candidates))

	for _, c := range candidates {
		key := normalizeCatalogNameKey(c.Name)
		if key == "" {
			keepIDs[c.ID] = true
			continue
		}
		cur, exists := winners[key]
		if !exists || isBetterCatalogCandidate(c, cur) {
			winners[key] = c
		}
	}

	for _, w := range winners {
		keepIDs[w.ID] = true
	}

	for _, c := range candidates {
		if keepIDs[c.ID] {
			continue
		}
		if subscribed[c.ID] {
			keepIDs[c.ID] = true
			continue
		}
		dropIDs = append(dropIDs, c.ID)
	}
	return keepIDs, dropIDs
}

func loadSubscribedCatalogIDs(db *database.DB) map[string]bool {
	subscribed := make(map[string]bool)
	if db == nil {
		return subscribed
	}
	rows, err := db.Query(`SELECT software_id FROM tool_sync_subscription`)
	if err != nil {
		return subscribed
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		if rows.Scan(&id) == nil && id != "" {
			subscribed[id] = true
		}
	}
	return subscribed
}

// dedupeCatalogMapInPlace prunes lower-priority same-name duplicates from an in-memory catalog map
// before writing to SQLite. Returns the number of dropped duplicate entries.
func dedupeCatalogMapInPlace(catalogMap map[string]*domesticCatalogEntry, existingVers map[string]string, subscribed map[string]bool) int {
	if len(catalogMap) <= 1 {
		return 0
	}
	candidates := make([]catalogDedupeCandidate, 0, len(catalogMap))
	for _, entry := range catalogMap {
		ver := entry.Version
		if existingVers != nil {
			ver = choosePreferableVersion(existingVers[entry.ID], ver)
		}
		candidates = append(candidates, catalogDedupeCandidate{
			ID:         entry.ID,
			Name:       entry.Name,
			Version:    ver,
			SizeStr:    entry.Size,
			Categories: entry.Categories,
		})
	}
	_, dropIDs := dedupeCatalogCandidates(candidates, subscribed)
	for _, id := range dropIDs {
		delete(catalogMap, id)
	}
	return len(dropIDs)
}

func extractSizeFromRawMeta(rawMeta string) string {
	if strings.TrimSpace(rawMeta) == "" {
		return ""
	}
	var m struct {
		Size string `json:"size"`
	}
	if err := json.Unmarshal([]byte(rawMeta), &m); err != nil {
		return ""
	}
	return strings.TrimSpace(m.Size)
}

// CleanupDuplicateCatalogEntries removes stale same-name duplicate rows for a domestic source
// (qq_soft or 360_soft) from tool_sync_catalog and tool_sync_catalog_fts while preserving all
// active subscriptions.
func CleanupDuplicateCatalogEntries(db *database.DB, source string) (int, error) {
	if db == nil {
		return 0, nil
	}
	if source != "qq_soft" && source != "360_soft" {
		return 0, nil
	}

	subscribed := loadSubscribedCatalogIDs(db)

	rows, err := db.Query(`
		SELECT id, COALESCE(name, ''), COALESCE(latest_version, ''), COALESCE(tags, ''), COALESCE(raw_meta, '')
		FROM tool_sync_catalog
		WHERE source = ?
	`, source)
	if err != nil {
		return 0, fmt.Errorf("failed to query %s catalog for deduplication: %w", source, err)
	}

	var candidates []catalogDedupeCandidate
	for rows.Next() {
		var id, name, ver, tags, rawMeta string
		if scanErr := rows.Scan(&id, &name, &ver, &tags, &rawMeta); scanErr != nil {
			continue
		}
		candidates = append(candidates, catalogDedupeCandidate{
			ID:         id,
			Name:       name,
			Version:    ver,
			SizeStr:    extractSizeFromRawMeta(rawMeta),
			Categories: splitTagsList(tags),
		})
	}
	_ = rows.Close()

	_, dropIDs := dedupeCatalogCandidates(candidates, subscribed)
	if len(dropIDs) == 0 {
		return 0, nil
	}

	tx, err := db.Begin()
	if err != nil {
		return 0, fmt.Errorf("failed to begin dedupe cleanup tx for %s: %w", source, err)
	}
	defer tx.Rollback()

	delCatalogStmt, err := tx.Prepare(`DELETE FROM tool_sync_catalog WHERE id = ?`)
	if err != nil {
		return 0, fmt.Errorf("failed to prepare catalog delete stmt: %w", err)
	}
	defer delCatalogStmt.Close()

	delFtsStmt, _ := tx.Prepare(`DELETE FROM tool_sync_catalog_fts WHERE id = ?`)
	if delFtsStmt != nil {
		defer delFtsStmt.Close()
	}

	deleted := 0
	for _, id := range dropIDs {
		res, execErr := delCatalogStmt.Exec(id)
		if execErr != nil {
			log.Printf("[CatalogDedupe] Warning: failed to delete duplicate %s (%s): %v", id, source, execErr)
			continue
		}
		if n, _ := res.RowsAffected(); n > 0 {
			deleted += int(n)
		}
		if delFtsStmt != nil {
			_, _ = delFtsStmt.Exec(id)
		}
	}

	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("failed to commit dedupe cleanup tx for %s: %w", source, err)
	}

	log.Printf("[CatalogDedupe] Pruned %d duplicate same-name catalog entries for source [%s] (protected %d subscriptions).", deleted, source, len(subscribed))
	return deleted, nil
}

// CleanupDisabledBrewCatalogEntries removes Homebrew Cask catalog entries marked disabled:true
// (either passed via disabledTokens during SyncCatalog or detected inside stored raw_meta),
// syncing tool_sync_catalog_fts while strictly protecting any subscribed software_id.
func CleanupDisabledBrewCatalogEntries(db *database.DB, disabledTokens []string) (int, error) {
	if db == nil {
		return 0, nil
	}

	subscribed := loadSubscribedCatalogIDs(db)
	dropSet := make(map[string]bool, len(disabledTokens))

	for _, tok := range disabledTokens {
		t := strings.TrimSpace(tok)
		if t != "" && !subscribed[t] {
			dropSet[t] = true
		}
	}

	rows, err := db.Query(`
		SELECT id, COALESCE(raw_meta, '')
		FROM tool_sync_catalog
		WHERE source = 'brew_cask' AND raw_meta LIKE '%"disabled":true%'
	`)
	if err == nil {
		for rows.Next() {
			var id, rawMeta string
			if rows.Scan(&id, &rawMeta) != nil || id == "" || subscribed[id] {
				continue
			}
			var meta struct {
				Disabled bool `json:"disabled"`
			}
			if json.Unmarshal([]byte(rawMeta), &meta) == nil && meta.Disabled {
				dropSet[id] = true
			}
		}
		_ = rows.Close()
	}

	if len(dropSet) == 0 {
		return 0, nil
	}

	tx, err := db.Begin()
	if err != nil {
		return 0, fmt.Errorf("failed to begin disabled brew cleanup tx: %w", err)
	}
	defer tx.Rollback()

	delCatalogStmt, err := tx.Prepare(`DELETE FROM tool_sync_catalog WHERE id = ? AND source = 'brew_cask'`)
	if err != nil {
		return 0, fmt.Errorf("failed to prepare disabled brew delete stmt: %w", err)
	}
	defer delCatalogStmt.Close()

	delFtsStmt, _ := tx.Prepare(`DELETE FROM tool_sync_catalog_fts WHERE id = ?`)
	if delFtsStmt != nil {
		defer delFtsStmt.Close()
	}

	deleted := 0
	for id := range dropSet {
		res, execErr := delCatalogStmt.Exec(id)
		if execErr != nil {
			log.Printf("[BrewCaskCleanup] Warning: failed to delete disabled cask %s: %v", id, execErr)
			continue
		}
		if n, _ := res.RowsAffected(); n > 0 {
			deleted += int(n)
			if delFtsStmt != nil {
				_, _ = delFtsStmt.Exec(id)
			}
		}
	}

	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("failed to commit disabled brew cleanup tx: %w", err)
	}

	if deleted > 0 {
		log.Printf("[BrewCaskCleanup] Pruned %d disabled brew_cask catalog entries (protected %d subscriptions).", deleted, len(subscribed))
	}
	return deleted, nil
}


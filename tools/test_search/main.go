package main

import (
	"database/sql"
	"fmt"
	"log"
	"strings"

	"softweb/internal/database"
	"softweb/internal/pinyin"

	_ "modernc.org/sqlite"
)

func main() {
	db, err := sql.Open("sqlite", "./storage/db/soft.db")
	if err != nil {
		log.Fatalf("打开数据库失败: %v", err)
	}
	defer db.Close()

	// 1. 初始化 FTS5 表
	_, err = db.Exec(`
		CREATE VIRTUAL TABLE IF NOT EXISTS tool_sync_catalog_fts USING fts5(
			id UNINDEXED,
			name,
			pinyin_initials,
			pinyin_full,
			tokenize = 'unicode61'
		);
	`)
	if err != nil {
		log.Fatalf("创建 FTS5 表失败: %v", err)
	}

	// 2. 检查并全量填充 FTS5 表
	var ftsCount, catalogCount int
	db.QueryRow("SELECT COUNT(*) FROM tool_sync_catalog_fts").Scan(&ftsCount)
	db.QueryRow("SELECT COUNT(*) FROM tool_sync_catalog").Scan(&catalogCount)

	if ftsCount < catalogCount {
		fmt.Printf("开始全量同步 FTS5 索引 (%d -> %d)...\n", ftsCount, catalogCount)
		db.Exec("DELETE FROM tool_sync_catalog_fts")
		rows, _ := db.Query("SELECT id, name FROM tool_sync_catalog")
		tx, _ := db.Begin()
		stmt, _ := tx.Prepare("INSERT INTO tool_sync_catalog_fts (id, name, pinyin_initials, pinyin_full) VALUES (?, ?, ?, ?)")
		for rows.Next() {
			var id, name string
			rows.Scan(&id, &name)
			initials := pinyin.GenerateIndex(name)
			stmt.Exec(id, name, initials, strings.ToLower(name))
		}
		rows.Close()
		stmt.Close()
		tx.Commit()
		fmt.Println("🎉 FTS5 索引全量同步完毕！")
	}

	// 3. 实测检索：wyy, wx, txhy, txsp, llq, wps
	testKeywords := []string{"wyy", "wx", "txhy", "txsp", "llq", "wps", "微信", "网易云"}
	fmt.Println("\n=== SQLite FTS5 全文索引 + BM25 相关度排序真实效果 ===")
	for _, kw := range testKeywords {
		ftsQuery := kw + "*"
		rows, err := db.Query(`
			SELECT c.name, bm25(tool_sync_catalog_fts, 5.0, 10.0, 1.0) AS rank
			FROM tool_sync_catalog c
			JOIN tool_sync_catalog_fts fts ON c.id = fts.id
			WHERE tool_sync_catalog_fts MATCH ?
			ORDER BY rank ASC, c.name ASC
			LIMIT 5
		`, ftsQuery)
		if err != nil {
			fmt.Printf("Search '%s' error: %v\n", kw, err)
			continue
		}

		var results []string
		for rows.Next() {
			var name string
			var rank float64
			rows.Scan(&name, &rank)
			results = append(results, fmt.Sprintf("%s", name))
		}
		rows.Close()

		var total int
		db.QueryRow(`
			SELECT COUNT(*)
			FROM tool_sync_catalog c
			JOIN tool_sync_catalog_fts fts ON c.id = fts.id
			WHERE tool_sync_catalog_fts MATCH ?
		`, ftsQuery).Scan(&total)

		fmt.Printf("🔍 检索 [%-6s] ➔ 命中 %3d 款 | 置顶 TOP 榜: %v\n", kw, total, results)
	}

	// 清理临时测试库对象
	_ = database.InitDB
}

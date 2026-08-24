package main

import (
	"database/sql"
	"fmt"
	"log"
	"time"

	"softweb/internal/pinyin"

	_ "modernc.org/sqlite"
)

func main() {
	db, err := sql.Open("sqlite", "./storage/db/soft.db")
	if err != nil {
		log.Fatalf("打开数据库失败: %v", err)
	}
	defer db.Close()

	start := time.Now()
	rows, err := db.Query("SELECT id, name FROM tool_sync_catalog")
	if err != nil {
		log.Fatalf("查询大盘失败: %v", err)
	}

	type item struct {
		id   string
		name string
	}
	var items []item
	for rows.Next() {
		var it item
		rows.Scan(&it.id, &it.name)
		items = append(items, it)
	}
	rows.Close()

	log.Printf("读取到 %d 款全平台大盘软件，开始全量生成全拼与拼音首字母索引...", len(items))

	tx, err := db.Begin()
	if err != nil {
		log.Fatalf("开启事务失败: %v", err)
	}

	stmt, err := tx.Prepare("UPDATE tool_sync_catalog SET norm_names = ? WHERE id = ?")
	if err != nil {
		log.Fatalf("预编译失败: %v", err)
	}
	defer stmt.Close()

	count := 0
	for _, it := range items {
		pinyinIndex := pinyin.GenerateIndex(it.name)
		if pinyinIndex != "" {
			_, _ = stmt.Exec(pinyinIndex, it.id)
			count++
		}
	}

	if err := tx.Commit(); err != nil {
		log.Fatalf("提交事务失败: %v", err)
	}

	log.Printf("🎉 成功为 %d / %d 款软件写入拼音全拼与首字母检索索引，总耗时: %v！", count, len(items), time.Since(start))

	// 测试搜索 wyy、wx、txhy、txsp、llq、wps
	testKeywords := []string{"wyy", "wx", "txhy", "txsp", "llq", "wps"}
	fmt.Println("\n=== 数据库模糊搜索实测结果 ===")
	for _, kw := range testKeywords {
		var matchedCount int
		var sampleNames []string
		searchTerm := "%" + kw + "%"
		qRows, err := db.Query(`
			SELECT name FROM tool_sync_catalog 
			WHERE (LOWER(name) LIKE ? OR LOWER(id) LIKE ? OR LOWER(norm_names) LIKE ?)
			LIMIT 3
		`, searchTerm, searchTerm, searchTerm)
		if err == nil {
			for qRows.Next() {
				var name string
				qRows.Scan(&name)
				sampleNames = append(sampleNames, name)
			}
			qRows.Close()
		}
		_ = db.QueryRow(`
			SELECT COUNT(*) FROM tool_sync_catalog 
			WHERE (LOWER(name) LIKE ? OR LOWER(id) LIKE ? OR LOWER(norm_names) LIKE ?)
		`, searchTerm, searchTerm, searchTerm).Scan(&matchedCount)

		fmt.Printf("🔍 搜索 [%-4s] ➔ 命中 %4d 款 | 示例: %v\n", kw, matchedCount, sampleNames)
	}
}

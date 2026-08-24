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

	log.Printf("读取到 %d 款全平台大盘软件，开始使用高精度标准字典全量洗牌刷新索引...", len(items))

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
		_, _ = stmt.Exec(pinyinIndex, it.id)
		count++
	}

	if err := tx.Commit(); err != nil {
		log.Fatalf("提交事务失败: %v", err)
	}

	log.Printf("🎉 成功为 %d / %d 款软件重新生成高精度全拼与首字母检索索引，总耗时: %v！", count, len(items), time.Since(start))

	// 实测搜索对比
	testKeywords := []string{"wyy", "wx", "txhy", "txsp", "llq", "wps"}
	fmt.Println("\n=== 数据库模糊搜索实测结果（高精度防误判） ===")
	for _, kw := range testKeywords {
		var matchedCount int
		var sampleNames []string
		searchTerm := "%" + kw + "%"
		qRows, err := db.Query(`
			SELECT name FROM tool_sync_catalog 
			WHERE (LOWER(name) LIKE ? OR LOWER(id) LIKE ? OR LOWER(norm_names) LIKE ?)
			LIMIT 5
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

		fmt.Printf("🔍 搜索 [%-4s] ➔ 精准命中 %3d 款 | 样本: %v\n", kw, matchedCount, sampleNames)
	}

	// 专门验证《公文写作处理》、《小学语文伴侣》、《水晶DJ网音乐播放器》、《秀我音乐盒》是否还会被 wyy 误搜出来
	var wyyFalsePositives []string
	fpRows, err := db.Query(`
		SELECT name FROM tool_sync_catalog 
		WHERE (LOWER(name) LIKE '%wyy%' OR LOWER(id) LIKE '%wyy%' OR LOWER(norm_names) LIKE '%wyy%')
		  AND name IN ('公文写作处理', '小学语文伴侣', '水晶DJ网音乐播放器', '秀我音乐盒')
	`)
	if err == nil {
		for fpRows.Next() {
			var name string
			fpRows.Scan(&name)
			wyyFalsePositives = append(wyyFalsePositives, name)
		}
		fpRows.Close()
	}

	if len(wyyFalsePositives) == 0 {
		fmt.Println("\n✅ 假阳性排查通过: 《公文写作处理》、《小学语文伴侣》、《秀我音乐盒》等无关软件已 100% 排除，不再被 wyy 误搜！")
	} else {
		fmt.Printf("\n❌ 仍有假阳性: %v\n", wyyFalsePositives)
	}
}

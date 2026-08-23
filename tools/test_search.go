package main

import (
	"database/sql"
	"fmt"

	_ "modernc.org/sqlite"
)

func main() {
	db, err := sql.Open("sqlite", "./storage/db/soft.db")
	if err != nil {
		panic(err)
	}
	defer db.Close()

	testTerms := []string{"wecom", "微信输入法", "企业微信", "腾讯会议", "百度网盘", "wetype", "wechatwork", "dingtalk", "钉钉"}

	fmt.Println("=== 大盘中文名与别名多维度模糊检索测试 ===")
	for _, term := range testTerms {
		query := `
			SELECT id, name, os, latest_version 
			FROM tool_sync_catalog 
			WHERE name LIKE ? OR id LIKE ? OR description LIKE ? OR homepage LIKE ?
			LIMIT 3
		`
		searchTerm := "%" + term + "%"
		rows, err := db.Query(query, searchTerm, searchTerm, searchTerm, searchTerm)
		if err != nil {
			fmt.Printf("Search [%s] error: %v\n", term, err)
			continue
		}

		count := 0
		fmt.Printf("🔍 检索关键词: 【%s】\n", term)
		for rows.Next() {
			var id, name, osName, ver string
			_ = rows.Scan(&id, &name, &osName, &ver)
			fmt.Printf("  -> ID: %-15s | 名称: %-28s | 系统: %-8s | 版本: %s\n", id, name, osName, ver)
			count++
		}
		rows.Close()
		if count == 0 {
			fmt.Println("  (无匹配项)")
		}
		fmt.Println()
	}
}

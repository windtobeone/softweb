package main

import (
	"database/sql"
	"fmt"
	"strings"

	_ "modernc.org/sqlite"
)

func main() {
	db, err := sql.Open("sqlite", "./storage/db/soft.db")
	if err != nil {
		panic(err)
	}
	defer db.Close()

	testTerms := []string{"企业微信", "WeCom", "360", "微信键盘", "7z", "code"}

	fmt.Println("=== 微软 Winget 同款多维加权检索实测 ===")
	for _, term := range testTerms {
		query := `
			SELECT c.id, c.name, c.os, c.latest_version, coalesce(c.moniker, ''), coalesce(c.tags, ''), coalesce(c.norm_names, ''), coalesce(c.commands, '')
			FROM tool_sync_catalog c
			WHERE (
				c.name LIKE ? OR c.id LIKE ? OR c.moniker LIKE ? OR c.norm_names LIKE ? OR 
				c.tags LIKE ? OR c.commands LIKE ? OR c.publisher LIKE ? OR c.description LIKE ?
			)
			LIMIT 4
		`
		searchTerm := "%" + term + "%"
		rows, err := db.Query(query, searchTerm, searchTerm, searchTerm, searchTerm, searchTerm, searchTerm, searchTerm, searchTerm)
		if err != nil {
			fmt.Printf("Search [%s] error: %v\n", term, err)
			continue
		}

		count := 0
		fmt.Printf("🔍 检索关键词: 【%s】\n", term)
		for rows.Next() {
			var id, name, osName, ver, moniker, tags, normNames, commands string
			_ = rows.Scan(&id, &name, &osName, &ver, &moniker, &tags, &normNames, &commands)

			matchReason := "Name/ID 匹配"
			kwLower := strings.ToLower(term)
			if moniker != "" && (strings.EqualFold(moniker, term) || strings.Contains(strings.ToLower(moniker), kwLower)) {
				matchReason = fmt.Sprintf("Moniker: %s", moniker)
			} else if commands != "" && strings.Contains(strings.ToLower(commands), kwLower) {
				matchReason = fmt.Sprintf("Command: %s", term)
			} else if tags != "" && strings.Contains(strings.ToLower(tags), kwLower) {
				matchReason = fmt.Sprintf("Tag: %s", term)
			} else if normNames != "" && strings.Contains(strings.ToLower(normNames), kwLower) {
				matchReason = fmt.Sprintf("别名/ProductCode: %s", term)
			}

			fmt.Printf("  -> ID: %-25s | 名称: %-20s | 系统: %-7s | 版本: %-12s | 💡 %s\n", id, name, osName, ver, matchReason)
			count++
		}
		rows.Close()
		if count == 0 {
			fmt.Println("  (无匹配项)")
		}
		fmt.Println()
	}
}

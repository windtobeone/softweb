package main

import (
	"database/sql"
	"fmt"

	_ "modernc.org/sqlite"
)

func main() {
	db, err := sql.Open("sqlite", "./storage/db/soft.db")
	if err != nil {
		fmt.Println("打开数据库失败:", err)
		return
	}
	defer db.Close()

	// 1. 自动回填已有软件的 Logo
	res, err := db.Exec(`
		UPDATE tool_software 
		SET icon = (
			SELECT icon_url FROM tool_sync_catalog 
			WHERE (LOWER(tool_sync_catalog.name) = LOWER(tool_software.name) OR tool_sync_catalog.id = tool_software.name)
			  AND icon_url != '' 
			ORDER BY CASE WHEN source = 'qq_soft' THEN 1 ELSE 2 END 
			LIMIT 1
		)
		WHERE (icon = '' OR icon IS NULL) AND EXISTS (
			SELECT 1 FROM tool_sync_catalog 
			WHERE (LOWER(tool_sync_catalog.name) = LOWER(tool_software.name) OR tool_sync_catalog.id = tool_software.name)
			  AND icon_url != ''
		)
	`)
	if err != nil {
		fmt.Println("回填失败:", err)
		return
	}
	rowsAffected, _ := res.RowsAffected()
	fmt.Printf("成功为前台 %d 款已有软件回填官方高清 Logo 图标！\n", rowsAffected)

	// 2. 查看当前 tool_software 的软件列表及图标状态
	rows, err := db.Query("SELECT id, name, icon, latest_ver FROM tool_software")
	if err == nil {
		fmt.Println("\n=== 前台软件库当前展示清单 ===")
		for rows.Next() {
			var id int64
			var name, icon, ver string
			rows.Scan(&id, &name, &icon, &ver)
			hasIcon := "❌ (文字方块)"
			if icon != "" {
				hasIcon = fmt.Sprintf("✅ %s", icon)
			}
			fmt.Printf("ID: %-3d | %-20s | %-12s | 图标: %s\n", id, name, ver, hasIcon)
		}
		rows.Close()
	}
}

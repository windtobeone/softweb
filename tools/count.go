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

	var total, winCount, macCount, customCount int
	_ = db.QueryRow("SELECT count(1) FROM tool_sync_catalog").Scan(&total)
	_ = db.QueryRow("SELECT count(1) FROM tool_sync_catalog WHERE os='Windows' AND source='winget'").Scan(&winCount)
	_ = db.QueryRow("SELECT count(1) FROM tool_sync_catalog WHERE os='macOS'").Scan(&macCount)
	_ = db.QueryRow("SELECT count(1) FROM tool_sync_catalog WHERE source='custom'").Scan(&customCount)

	fmt.Printf("=== 自动化同步大盘总览 ===\n")
	fmt.Printf("全平台总收录: %d 款\n", total)
	fmt.Printf("- Windows (微软 Winget 全量源): %d 款\n", winCount)
	fmt.Printf("- macOS (Homebrew Cask 全量源): %d 款\n", macCount)
	fmt.Printf("- 国内官方精选源 (微信/WPS/企微): %d 款\n", customCount)
}

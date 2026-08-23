package main

import (
	"database/sql"
	"fmt"

	_ "modernc.org/sqlite"
)

func main() {
	db, err := sql.Open("sqlite", "D:/dev/index.db")
	if err != nil {
		panic(err)
	}
	defer db.Close()

	// 1. Check metadata
	fmt.Println("--- Metadata ---")
	rows, _ := db.Query("SELECT name, value FROM metadata")
	for rows.Next() {
		var k, v string
		_ = rows.Scan(&k, &v)
		fmt.Printf("%s: %s\n", k, v)
	}
	rows.Close()

	// 2. Query Tencent.WeCom
	fmt.Println("\n--- Query 'Tencent.WeCom' ---")
	var rowid int64
	var id, name, moniker, latestVer string
	err = db.QueryRow("SELECT rowid, id, name, coalesce(moniker, ''), latest_version FROM packages WHERE id LIKE '%WeCom%' OR id LIKE '%WeChat%' OR name LIKE '%微信%' LIMIT 5").
		Scan(&rowid, &id, &name, &moniker, &latestVer)
	if err != nil {
		fmt.Println("Not found in packages directly, searching norm_names2...")
	} else {
		fmt.Printf("Package: rowid=%d, id=%s, name=%s, moniker=%s, ver=%s\n", rowid, id, name, moniker, latestVer)
	}

	// 3. Search productcodes2 for '企业微信'
	fmt.Println("\n--- Search productcodes2 for '企业微信' ---")
	rows, _ = db.Query("SELECT pc.productcode, p.id, p.name FROM productcodes2 pc JOIN packages p ON pc.package = p.rowid WHERE pc.productcode LIKE '%企业微信%' OR pc.productcode LIKE '%微信%' LIMIT 10")
	for rows.Next() {
		var pc, pID, pName string
		_ = rows.Scan(&pc, &pID, &pName)
		fmt.Printf("ProductCode: [%s] -> Package [%s] (%s)\n", pc, pID, pName)
	}
	rows.Close()

	// 4. Search norm_names2 for '微信' or '360'
	fmt.Println("\n--- Search norm_names2 for '微信' ---")
	rows, _ = db.Query("SELECT nn.norm_name, p.id, p.name FROM norm_names2 nn JOIN packages p ON nn.package = p.rowid WHERE nn.norm_name LIKE '%微信%' LIMIT 10")
	for rows.Next() {
		var nn, pID, pName string
		_ = rows.Scan(&nn, &pID, &pName)
		fmt.Printf("NormName: [%s] -> Package [%s] (%s)\n", nn, pID, pName)
	}
	rows.Close()

	// 5. Search tags2 for '360'
	fmt.Println("\n--- Search tags2 for '360' ---")
	rows, _ = db.Query("SELECT t.tag, p.id, p.name FROM tags2 t JOIN tags2_map tm ON t.rowid = tm.tag JOIN packages p ON tm.package = p.rowid WHERE t.tag LIKE '%360%' LIMIT 10")
	for rows.Next() {
		var tag, pID, pName string
		_ = rows.Scan(&tag, &pID, &pName)
		fmt.Printf("Tag: [%s] -> Package [%s] (%s)\n", tag, pID, pName)
	}
	rows.Close()

	// 6. Total count of packages in index.db
	var totalPkgs int
	_ = db.QueryRow("SELECT count(*) FROM packages").Scan(&totalPkgs)
	fmt.Printf("\nTotal packages in D:/dev/index.db: %d\n", totalPkgs)
}

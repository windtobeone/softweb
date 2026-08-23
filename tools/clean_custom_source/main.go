package main

import (
	"database/sql"
	"fmt"
	"log"

	_ "modernc.org/sqlite"
)

func main() {
	db, err := sql.Open("sqlite", "./storage/db/soft.db")
	if err != nil {
		log.Fatalf("failed to open database: %v", err)
	}
	defer db.Close()

	// 1. Delete custom items from tool_sync_catalog
	res1, err := db.Exec("DELETE FROM tool_sync_catalog WHERE source = 'custom'")
	if err != nil {
		log.Printf("Error deleting from tool_sync_catalog: %v", err)
	} else {
		n, _ := res1.RowsAffected()
		fmt.Printf("Deleted %d items with source='custom' from tool_sync_catalog\n", n)
	}

	// 2. Delete any subscriptions for custom apps
	res2, err := db.Exec("DELETE FROM tool_sync_subscription WHERE software_id LIKE 'custom.%'")
	if err != nil {
		log.Printf("Error deleting from tool_sync_subscription: %v", err)
	} else {
		n, _ := res2.RowsAffected()
		fmt.Printf("Deleted %d custom subscriptions from tool_sync_subscription\n", n)
	}

	// 3. Delete any sync states for custom apps
	res3, err := db.Exec("DELETE FROM tool_sync_state WHERE software_id LIKE 'custom.%'")
	if err != nil {
		log.Printf("Error deleting from tool_sync_state: %v", err)
	} else {
		n, _ := res3.RowsAffected()
		fmt.Printf("Deleted %d custom sync state records from tool_sync_state\n", n)
	}

	fmt.Println("Custom source clean up completed successfully!")
}

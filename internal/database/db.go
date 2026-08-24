package database

import (
	"database/sql"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sync"

	"softweb/internal/config"
	"softweb/internal/model"

	_ "modernc.org/sqlite"
)

type DB struct {
	*sql.DB
	mu sync.RWMutex
}

func InitDB(cfg *config.Config) (*DB, error) {
	dbDir := filepath.Dir(cfg.Storage.DBPath)
	if err := os.MkdirAll(dbDir, 0755); err != nil {
		return nil, fmt.Errorf("failed to create db directory: %w", err)
	}

	// SQLite connection string with WAL mode and busy timeout for high concurrency
	dsn := fmt.Sprintf("%s?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_pragma=foreign_keys(ON)", cfg.Storage.DBPath)
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("failed to open sqlite database: %w", err)
	}

	// Configure pool
	db.SetMaxOpenConns(25)
	db.SetMaxIdleConns(5)

	if err := db.Ping(); err != nil {
		return nil, fmt.Errorf("failed to ping database: %w", err)
	}

	wrapped := &DB{DB: db}
	if err := wrapped.migrate(); err != nil {
		return nil, fmt.Errorf("failed to run database migration: %w", err)
	}

	if err := wrapped.seed(); err != nil {
		log.Printf("[DB] Warning: failed to seed default data: %v", err)
	}

	return wrapped, nil
}

func (d *DB) migrate() error {
	if _, err := d.Exec(model.SchemaSQL); err != nil {
		return err
	}
	// 动态迁移 tool_sync_catalog 索引与扩展列
	_, _ = d.Exec("ALTER TABLE tool_sync_catalog ADD COLUMN moniker VARCHAR(100) DEFAULT ''")
	_, _ = d.Exec("ALTER TABLE tool_sync_catalog ADD COLUMN tags TEXT DEFAULT ''")
	_, _ = d.Exec("ALTER TABLE tool_sync_catalog ADD COLUMN norm_names TEXT DEFAULT ''")
	_, _ = d.Exec("ALTER TABLE tool_sync_catalog ADD COLUMN commands TEXT DEFAULT ''")
	_, _ = d.Exec("ALTER TABLE tool_sync_catalog ADD COLUMN icon_url VARCHAR(255) DEFAULT ''")
	// 自动将大盘中的官方高清 Logo 回填至前台 tool_software
	_, _ = d.Exec(`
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

	// Normalize any invalid zero dates in existing database


	_, _ = d.Exec(`
		UPDATE tool_software 
		SET update_time = datetime('now', 'localtime') 
		WHERE update_time IS NULL OR update_time LIKE '0001%' OR update_time = ''
	`)
	_, _ = d.Exec(`
		UPDATE tool_category 
		SET create_time = datetime('now', 'localtime') 
		WHERE create_time IS NULL OR create_time LIKE '0001%' OR create_time = ''
	`)
	_, _ = d.Exec(`
		UPDATE tool_notice 
		SET create_time = datetime('now', 'localtime') 
		WHERE create_time IS NULL OR create_time LIKE '0001%' OR create_time = ''
	`)
	return nil
}

func (d *DB) seed() error {
	var count int
	err := d.QueryRow("SELECT COUNT(*) FROM tool_category").Scan(&count)
	if err != nil {
		return err
	}

	if count == 0 {
		log.Println("[DB] Seeding default categories...")
		defaultCategories := []struct {
			name string
			sort int
		}{
			{"办公工具", 10},
			{"开发工具", 20},
			{"系统运维", 30},
			{"驱动补丁", 40},
		}

		stmt, err := d.Prepare("INSERT INTO tool_category (name, sort, status) VALUES (?, ?, 1)")
		if err != nil {
			return err
		}
		defer stmt.Close()

		for _, cat := range defaultCategories {
			_, err := stmt.Exec(cat.name, cat.sort)
			if err != nil {
				log.Printf("[DB] Warning inserting category %s: %v", cat.name, err)
			}
		}
	}

	var noticeCount int
	err = d.QueryRow("SELECT COUNT(*) FROM tool_notice").Scan(&noticeCount)
	if err != nil {
		return err
	}

	if noticeCount == 0 {
		log.Println("[DB] Seeding default notice...")
		_, _ = d.Exec(`INSERT INTO tool_notice (content, status) VALUES 
			('欢迎使用局域网本地软件下载中心！所有资源均在内网服务器本地存储，支持高速直连下载与SHA256完整性校验。', 1)`)
	}

	return nil
}

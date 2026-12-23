package database

import (
	"database/sql"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"

	"softweb/internal/config"
	"softweb/internal/model"
	"softweb/internal/pinyin"

	_ "modernc.org/sqlite"


)

type DB struct {
	*sql.DB
}

func InitDB(cfg *config.Config) (*DB, error) {
	dbDir := filepath.Dir(cfg.Storage.DBPath)
	if err := os.MkdirAll(dbDir, 0755); err != nil {
		return nil, fmt.Errorf("failed to create db directory: %w", err)
	}

	// SQLite connection string with WAL mode, IMMEDIATE write locks, and generous busy timeout
	dsn := fmt.Sprintf("%s?_pragma=journal_mode(WAL)&_pragma=busy_timeout(15000)&_pragma=foreign_keys(ON)&_txlock=immediate", cfg.Storage.DBPath)
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("failed to open sqlite database: %w", err)
	}

	// Single open connection serializes writes cleanly in pure-Go SQLite without SQLITE_BUSY storms
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)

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
	// 动态迁移 tool_software 与 tool_sync_catalog 索引与扩展列
	_, _ = d.Exec("ALTER TABLE tool_software ADD COLUMN source VARCHAR(32) DEFAULT ''")
	_, _ = d.Exec("ALTER TABLE tool_software ADD COLUMN source_software_id VARCHAR(120) DEFAULT ''")
	_, _ = d.Exec("CREATE INDEX IF NOT EXISTS idx_software_source_id ON tool_software(source_software_id)")
	_, _ = d.Exec("ALTER TABLE tool_sync_catalog ADD COLUMN moniker VARCHAR(100) DEFAULT ''")
	_, _ = d.Exec("ALTER TABLE tool_sync_catalog ADD COLUMN tags TEXT DEFAULT ''")
	_, _ = d.Exec("ALTER TABLE tool_sync_catalog ADD COLUMN norm_names TEXT DEFAULT ''")
	_, _ = d.Exec("ALTER TABLE tool_sync_catalog ADD COLUMN commands TEXT DEFAULT ''")
	_, _ = d.Exec("ALTER TABLE tool_sync_catalog ADD COLUMN icon_url VARCHAR(255) DEFAULT ''")
	_, _ = d.Exec("ALTER TABLE tool_sync_catalog ADD COLUMN raw_meta TEXT DEFAULT ''")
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

	// 自动修复历史由于爬虫误匹配导致的空名称或非规范前后空格
	_, _ = d.Exec(`UPDATE tool_sync_catalog SET name = '360安全卫士' WHERE id = '360soft.1' AND (name = '' OR name IS NULL OR name = '1')`)
	_, _ = d.Exec(`UPDATE tool_sync_catalog SET name = TRIM(name) WHERE name LIKE ' %' OR name LIKE '% '`)
	_, _ = d.Exec(`UPDATE tool_software SET name = TRIM(name) WHERE name LIKE ' %' OR name LIKE '% '`)
	_, _ = d.Exec(`
		UPDATE tool_sync_catalog 
		SET name = CASE 
			WHEN id LIKE '360soft.%' THEN '360软件 ' || SUBSTR(id, 9)
			WHEN id LIKE 'qqsoft.%' THEN 'QQ软件 ' || SUBSTR(id, 8)
			ELSE id
		END
		WHERE name = '' OR name IS NULL
	`)

	// 自动为大盘中缺少拼音索引的软件全量生成拼音首字母与全拼索引
	d.populatePinyinIndex()

	// 初始化 FTS5 全文检索引擎并同步大盘索引
	d.initFTS5()

	return nil
}

func (d *DB) initFTS5() {
	_, err := d.Exec(`
		CREATE VIRTUAL TABLE IF NOT EXISTS tool_sync_catalog_fts USING fts5(
			id UNINDEXED,
			name,
			pinyin_initials,
			pinyin_full,
			tokenize = 'unicode61'
		);
	`)
	if err != nil {
		log.Printf("[DB] Warning: failed to create FTS5 virtual table: %v", err)
		return
	}

	var ftsCount int
	_ = d.QueryRow("SELECT COUNT(*) FROM tool_sync_catalog_fts").Scan(&ftsCount)

	var catalogCount int
	_ = d.QueryRow("SELECT COUNT(*) FROM tool_sync_catalog").Scan(&catalogCount)

	if ftsCount != catalogCount || ftsCount == 0 {
		log.Printf("[DB] 开始初始化并同步 FTS5 全文检索引擎 (现有: %d / 需同步: %d)...", ftsCount, catalogCount)
		type ftsRow struct {
			id   string
			name string
			norm string
		}
		var collected []ftsRow
		rows, err := d.Query("SELECT id, name, COALESCE(norm_names, '') FROM tool_sync_catalog")
		if err == nil {
			for rows.Next() {
				var r ftsRow
				if scanErr := rows.Scan(&r.id, &r.name, &r.norm); scanErr == nil {
					collected = append(collected, r)
				}
			}
			_ = rows.Close()
		}

		if tx, txErr := d.Begin(); txErr == nil {
			_, _ = tx.Exec("DELETE FROM tool_sync_catalog_fts")
			if stmt, prepErr := tx.Prepare("INSERT INTO tool_sync_catalog_fts (id, name, pinyin_initials, pinyin_full) VALUES (?, ?, ?, ?)"); prepErr == nil {
				for _, r := range collected {
					norm := r.norm
					if norm == "" {
						norm = pinyin.GenerateIndex(r.name)
					}
					_, _ = stmt.Exec(r.id, r.name, norm, strings.ToLower(r.name))
				}
				_ = stmt.Close()
			}
			_ = tx.Commit()
		}
		log.Printf("[DB] FTS5 全文检索引擎初始化完毕，共索引 %d 款软件！", len(collected))
	}
}

func (d *DB) populatePinyinIndex() {

	rows, err := d.Query("SELECT id, name FROM tool_sync_catalog WHERE norm_names = '' OR norm_names IS NULL")
	if err != nil {
		return
	}
	defer rows.Close()

	type item struct {
		id   string
		name string
	}
	var items []item
	for rows.Next() {
		var it item
		if err := rows.Scan(&it.id, &it.name); err == nil {
			items = append(items, it)
		}
	}

	if len(items) == 0 {
		return
	}

	tx, err := d.Begin()
	if err != nil {
		return
	}
	defer tx.Rollback()

	stmt, err := tx.Prepare("UPDATE tool_sync_catalog SET norm_names = ? WHERE id = ?")
	if err != nil {
		return
	}
	defer stmt.Close()

	for _, it := range items {
		norm := pinyin.GenerateIndex(it.name)
		if norm != "" {
			_, _ = stmt.Exec(norm, it.id)
		}
	}

	_ = tx.Commit()
	log.Printf("[DB] 成功为大盘 %d 款软件生成全拼与拼音首字母检索索引！", len(items))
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

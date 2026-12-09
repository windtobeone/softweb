package model

const SchemaSQL = `
CREATE TABLE IF NOT EXISTS tool_category (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    name VARCHAR(50) NOT NULL UNIQUE,
    sort INTEGER NOT NULL DEFAULT 0,
    status TINYINT NOT NULL DEFAULT 1,
    create_time DATETIME DEFAULT CURRENT_TIMESTAMP
);

CREATE TABLE IF NOT EXISTS tool_software (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    category_id INTEGER NOT NULL,
    name VARCHAR(100) NOT NULL,
    icon VARCHAR(255) DEFAULT '',
    desc VARCHAR(500) DEFAULT '',
    latest_ver VARCHAR(30) NOT NULL DEFAULT '',
    download_count INTEGER NOT NULL DEFAULT 0,
    remark VARCHAR(500) DEFAULT '',
    status TINYINT NOT NULL DEFAULT 1,
    source VARCHAR(32) DEFAULT '',
    source_software_id VARCHAR(120) DEFAULT '',
    update_time DATETIME DEFAULT CURRENT_TIMESTAMP,
    FOREIGN KEY(category_id) REFERENCES tool_category(id) ON DELETE RESTRICT
);

CREATE TABLE IF NOT EXISTS tool_package (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    software_id INTEGER NOT NULL,
    version VARCHAR(30) NOT NULL,
    os VARCHAR(20) NOT NULL,
    arch VARCHAR(20) NOT NULL,
    size VARCHAR(20) NOT NULL,
    size_bytes INTEGER NOT NULL DEFAULT 0,
    sha256 VARCHAR(255) NOT NULL,
    local_file_path VARCHAR(500) NOT NULL,
    local_file_name VARCHAR(255) NOT NULL,
    file_status TINYINT NOT NULL DEFAULT 1,
    tag_type TINYINT NOT NULL DEFAULT 1,
    changelog TEXT DEFAULT '',
    publish_time VARCHAR(20) NOT NULL,
    download_count INTEGER NOT NULL DEFAULT 0,
    FOREIGN KEY(software_id) REFERENCES tool_software(id) ON DELETE CASCADE
);

CREATE TABLE IF NOT EXISTS tool_notice (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    content VARCHAR(500) NOT NULL,
    status TINYINT NOT NULL DEFAULT 1,
    create_time DATETIME DEFAULT CURRENT_TIMESTAMP
);

CREATE TABLE IF NOT EXISTS tool_download_log (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    package_id INTEGER NOT NULL,
    software_id INTEGER NOT NULL,
    client_ip VARCHAR(50) NOT NULL,
    user_agent VARCHAR(255) DEFAULT '',
    downloaded_at DATETIME DEFAULT CURRENT_TIMESTAMP
);

CREATE TABLE IF NOT EXISTS tool_sync_catalog (
    id VARCHAR(100) PRIMARY KEY,
    name VARCHAR(100) NOT NULL,
    publisher VARCHAR(100) DEFAULT '',
    latest_version VARCHAR(50) NOT NULL DEFAULT '',
    os VARCHAR(20) NOT NULL,
    source VARCHAR(20) NOT NULL,
    description TEXT DEFAULT '',
    homepage VARCHAR(255) DEFAULT '',
    icon_url VARCHAR(255) DEFAULT '',
    moniker VARCHAR(100) DEFAULT '',
    tags TEXT DEFAULT '',
    norm_names TEXT DEFAULT '',
    commands TEXT DEFAULT '',
    raw_meta TEXT DEFAULT '',
    update_time DATETIME DEFAULT CURRENT_TIMESTAMP
);



CREATE TABLE IF NOT EXISTS tool_sync_subscription (
    software_id VARCHAR(100) PRIMARY KEY,
    enabled TINYINT NOT NULL DEFAULT 1,
    category_id INTEGER NOT NULL DEFAULT 1,
    keep_versions INTEGER NOT NULL DEFAULT 0,
    last_sync_time DATETIME,
    last_sync_status VARCHAR(20) DEFAULT 'PENDING',
    error_msg TEXT DEFAULT '',
    FOREIGN KEY(software_id) REFERENCES tool_sync_catalog(id) ON DELETE CASCADE
);

CREATE TABLE IF NOT EXISTS tool_sync_state (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    software_id VARCHAR(100) NOT NULL,
    version VARCHAR(50) NOT NULL,
    os VARCHAR(20) NOT NULL,
    arch VARCHAR(20) NOT NULL,
    sha256 VARCHAR(255) NOT NULL,
    status VARCHAR(20) NOT NULL,
    error_message TEXT DEFAULT '',
    synced_at DATETIME DEFAULT CURRENT_TIMESTAMP
);

CREATE TABLE IF NOT EXISTS tool_catalog_sync_log (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    batch_id VARCHAR(64) NOT NULL,
    source VARCHAR(64) NOT NULL,
    status VARCHAR(32) NOT NULL,
    collected_count INTEGER NOT NULL DEFAULT 0,
    duration_ms INTEGER NOT NULL DEFAULT 0,
    detail_logs TEXT NOT NULL DEFAULT '',
    error_msg TEXT NOT NULL DEFAULT '',
    created_at DATETIME DEFAULT CURRENT_TIMESTAMP
);

CREATE INDEX IF NOT EXISTS idx_software_category ON tool_software(category_id);
CREATE INDEX IF NOT EXISTS idx_software_name ON tool_software(name);
CREATE INDEX IF NOT EXISTS idx_package_software ON tool_package(software_id);
CREATE INDEX IF NOT EXISTS idx_package_os ON tool_package(os);
CREATE INDEX IF NOT EXISTS idx_package_sha256 ON tool_package(sha256);
CREATE INDEX IF NOT EXISTS idx_sync_catalog_os ON tool_sync_catalog(os);
CREATE INDEX IF NOT EXISTS idx_sync_catalog_name ON tool_sync_catalog(name);
CREATE INDEX IF NOT EXISTS idx_sync_state_soft_ver ON tool_sync_state(software_id, version);
CREATE INDEX IF NOT EXISTS idx_cat_sync_log_created ON tool_catalog_sync_log(created_at DESC);
CREATE INDEX IF NOT EXISTS idx_cat_sync_log_source ON tool_catalog_sync_log(source);
`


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

CREATE INDEX IF NOT EXISTS idx_software_category ON tool_software(category_id);
CREATE INDEX IF NOT EXISTS idx_software_name ON tool_software(name);
CREATE INDEX IF NOT EXISTS idx_package_software ON tool_package(software_id);
CREATE INDEX IF NOT EXISTS idx_package_os ON tool_package(os);
CREATE INDEX IF NOT EXISTS idx_package_sha256 ON tool_package(sha256);
`

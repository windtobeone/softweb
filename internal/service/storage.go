package service

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"mime/multipart"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"softweb/internal/config"
)

type StorageService struct {
	cfg *config.Config
}

func NewStorageService(cfg *config.Config) *StorageService {
	return &StorageService{cfg: cfg}
}

// FormatFileSize returns human-readable file size string
func FormatFileSize(bytes int64) string {
	const (
		KB = 1024
		MB = 1024 * KB
		GB = 1024 * MB
	)

	switch {
	case bytes >= GB:
		return fmt.Sprintf("%.2f GB", float64(bytes)/float64(GB))
	case bytes >= MB:
		return fmt.Sprintf("%.2f MB", float64(bytes)/float64(MB))
	case bytes >= KB:
		return fmt.Sprintf("%.2f KB", float64(bytes)/float64(KB))
	default:
		return fmt.Sprintf("%d B", bytes)
	}
}

// NormalizeOS creates folder safe name for OS
func NormalizeOS(osName string) string {
	lower := strings.ToLower(strings.TrimSpace(osName))
	switch {
	case strings.Contains(lower, "mac") || strings.Contains(lower, "darwin"):
		return "mac"
	case strings.Contains(lower, "win"):
		return "win"
	case strings.Contains(lower, "linux"):
		return "linux"
	default:
		return "common"
	}
}

// SanitizeFolderName cleans a software name so it can be safely used as a folder name across Windows/Linux
func SanitizeFolderName(name string) string {
	name = strings.TrimSpace(name)
	if name == "" {
		return "software"
	}

	// Replace illegal Windows/Linux filesystem characters: \ / : * ? " < > | and control characters
	illegalChars := []string{"\\", "/", ":", "*", "?", "\"", "<", ">", "|", "\n", "\r", "\t"}
	for _, ch := range illegalChars {
		name = strings.ReplaceAll(name, ch, "_")
	}

	// Replace spaces with underscores
	name = strings.ReplaceAll(name, " ", "_")

	// Collapse multiple consecutive underscores into one
	for strings.Contains(name, "__") {
		name = strings.ReplaceAll(name, "__", "_")
	}

	name = strings.Trim(name, "._- ")
	if name == "" {
		return "software"
	}
	return name
}

// GetSoftwareFolderName returns folder name in format: {id}_{sanitized_name} (e.g. 1_Visual_Studio_Code)
func GetSoftwareFolderName(softwareID int64, softwareName string) string {
	safeName := SanitizeFolderName(softwareName)
	return fmt.Sprintf("%d_%s", softwareID, safeName)
}

// SaveUploadedPackage saves multipart file to local disk and returns size, sha256, path, and filename
func (s *StorageService) SaveUploadedPackage(
	fileHeader *multipart.FileHeader,
	softwareID int64,
	softwareName string,
	osName string,
	version string,
	arch string,
) (int64, string, string, string, error) {
	src, err := fileHeader.Open()
	if err != nil {
		return 0, "", "", "", fmt.Errorf("failed to open uploaded file: %w", err)
	}
	defer src.Close()

	osFolder := NormalizeOS(osName)
	subDir := filepath.Join(GetSoftwareFolderName(softwareID, softwareName), osFolder)
	fullDir := filepath.Join(s.cfg.Storage.RootDir, subDir)

	if err := os.MkdirAll(fullDir, 0755); err != nil {
		return 0, "", "", "", fmt.Errorf("failed to create target storage directory: %w", err)
	}

	rawExt := filepath.Ext(filepath.Base(strings.ReplaceAll(fileHeader.Filename, "\\", "/")))
	ext := ""
	if rawExt != "" && len(rawExt) <= 20 && !strings.ContainsAny(rawExt, `/\:*?"<>|`) && !strings.Contains(rawExt, "..") {
		ext = rawExt
	}
	safeVersion := config.SanitizePathSegment(version, "latest")
	safeArch := config.SanitizePathSegment(arch, "all")
	timestamp := time.Now().Unix()

	localFileName := fmt.Sprintf("%s_%s_%d%s", safeVersion, safeArch, timestamp, ext)
	fullFilePath := filepath.Join(fullDir, localFileName)
	if !config.IsPathWithinBase(fullFilePath, s.cfg.Storage.RootDir) {
		return 0, "", "", "", fmt.Errorf("安全限制：目标存储路径越出允许边界")
	}

	dst, err := os.Create(fullFilePath)
	if err != nil {
		return 0, "", "", "", fmt.Errorf("failed to create destination file: %w", err)
	}
	defer dst.Close()

	hasher := sha256.New()
	writer := io.MultiWriter(dst, hasher)

	written, err := io.Copy(writer, src)
	if err != nil {
		_ = os.Remove(fullFilePath)
		return 0, "", "", "", fmt.Errorf("failed to write uploaded file to disk: %w", err)
	}

	calculatedSHA256 := hex.EncodeToString(hasher.Sum(nil))

	// Return relative path from storage root for portability, but ensure standard slashes
	relPath := filepath.Join(subDir, localFileName)
	relPath = filepath.ToSlash(relPath)

	return written, calculatedSHA256, relPath, localFileName, nil
}

// SaveUploadedIcon validates and atomically saves uploaded software icon into IconsDir
func (s *StorageService) SaveUploadedIcon(fileHeader *multipart.FileHeader) (string, error) {
	if fileHeader == nil {
		return "", fmt.Errorf("未提供图标文件")
	}
	if fileHeader.Size > MaxIconSizeBytes {
		return "", fmt.Errorf("图标文件体积超过 2MB 上限")
	}

	src, err := fileHeader.Open()
	if err != nil {
		return "", fmt.Errorf("failed to open icon file: %w", err)
	}
	defer src.Close()

	data, err := io.ReadAll(io.LimitReader(src, MaxIconSizeBytes+1))
	if err != nil {
		return "", fmt.Errorf("读取图标文件失败: %w", err)
	}
	if len(data) == 0 {
		return "", fmt.Errorf("图标文件内容为空")
	}
	if len(data) > MaxIconSizeBytes {
		return "", fmt.Errorf("图标文件体积超过 2MB 上限")
	}

	ext, ok := DetectValidImageExt(data, filepath.Ext(fileHeader.Filename))
	if !ok {
		return "", fmt.Errorf("不支持的图标格式，仅允许 PNG/JPG/WebP/GIF/ICO/安全 SVG 图片")
	}

	iconFileName := fmt.Sprintf("icon_%d%s", time.Now().UnixNano(), ext)
	if err := writeIconBytesAtomically(s.IconsDirPath(), iconFileName, data); err != nil {
		return "", fmt.Errorf("保存图标文件失败: %w", err)
	}

	return IconRoutePrefix + iconFileName, nil
}

// ResolveAbsolutePath resolves absolute path from stored local_file_path
func (s *StorageService) ResolveAbsolutePath(storedPath string) string {
	normalized := filepath.FromSlash(strings.ReplaceAll(storedPath, "\\", "/"))
	if filepath.IsAbs(normalized) {
		return normalized
	}
	return filepath.Join(s.cfg.Storage.RootDir, normalized)
}

// ResolveSafePath resolves storedPath to an absolute path and verifies it strictly
// stays within the configured Storage.RootDir or Storage.IncomingDir (symlink-aware).
func (s *StorageService) ResolveSafePath(storedPath string) (string, error) {
	trimmed := strings.TrimSpace(storedPath)
	if trimmed == "" {
		return "", fmt.Errorf("文件路径不能为空")
	}
	absPath := s.ResolveAbsolutePath(trimmed)
	if !s.isAllowedLocalPath(absPath) {
		return "", fmt.Errorf("安全限制：文件路径越出允许的存储目录边界")
	}
	return absPath, nil
}

// CheckFileIntegrity checks if file exists and validates SHA256
func (s *StorageService) CheckFileIntegrity(storedPath string, expectedSHA256 string) (int, error) {
	// Status: 1 = normal, 2 = missing, 3 = damaged
	absPath, err := s.ResolveSafePath(storedPath)
	if err != nil {
		return 3, err
	}
	file, err := os.Open(absPath)
	if err != nil {
		if os.IsNotExist(err) {
			return 2, nil // missing
		}
		return 3, err
	}
	defer file.Close()

	hasher := sha256.New()
	if _, err := io.Copy(hasher, file); err != nil {
		return 3, err
	}

	currentSHA := hex.EncodeToString(hasher.Sum(nil))
	if !strings.EqualFold(currentSHA, expectedSHA256) {
		return 3, nil // corrupted / checksum mismatch
	}

	return 1, nil // normal
}

// DeleteFile deletes physical file on disk
func (s *StorageService) DeleteFile(storedPath string) error {
	absPath, err := s.ResolveSafePath(storedPath)
	if err != nil {
		return err
	}
	if err := os.Remove(absPath); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

// ScannedFile represents a detected file during local scan
type ScannedFile struct {
	AbsolutePath  string `json:"absolute_path"`
	FileName      string `json:"file_name"`
	SizeBytes     int64  `json:"size_bytes"`
	SizeStr       string `json:"size_str"`
	Ext           string `json:"ext"`
	SuggestedOS   string `json:"suggested_os"`
	SuggestedArch string `json:"suggested_arch"`
	SuggestedVer  string `json:"suggested_ver"`
	SuggestedName string `json:"suggested_name"`
}

var (
	verRegex = regexp.MustCompile(`[vV]?(\d+\.\d+(\.\d+)*)`)
)

// ParseFilenameMetadata parses suggested OS, Arch, Version, and Software Name from filename
func ParseFilenameMetadata(filename string) (string, string, string, string) {
	lower := strings.ToLower(filename)
	ext := filepath.Ext(filename)
	base := strings.TrimSuffix(filename, ext)

	// 1. Detect OS
	suggestedOS := "All"
	switch {
	case strings.Contains(lower, "win") || strings.Contains(lower, "windows") || ext == ".exe" || ext == ".msi":
		suggestedOS = "Windows"
	case strings.Contains(lower, "mac") || strings.Contains(lower, "darwin") || strings.Contains(lower, "osx") || ext == ".dmg" || ext == ".pkg":
		suggestedOS = "macOS"
	case strings.Contains(lower, "linux") || strings.Contains(lower, "ubuntu") || strings.Contains(lower, "debian") || strings.Contains(lower, "centos") || ext == ".appimage" || ext == ".deb" || ext == ".rpm":
		suggestedOS = "Linux"
	}

	// 2. Detect Arch
	suggestedArch := "all"
	switch {
	case strings.Contains(lower, "arm64") || strings.Contains(lower, "aarch64"):
		suggestedArch = "arm64"
	case strings.Contains(lower, "x64") || strings.Contains(lower, "amd64") || strings.Contains(lower, "x86_64") || strings.Contains(lower, "64-bit") || strings.Contains(lower, "win64") || strings.Contains(lower, "x86-64"):
		suggestedArch = "x64"
	case strings.Contains(lower, "x86") || strings.Contains(lower, "32-bit") || strings.Contains(lower, "ia32") || strings.Contains(lower, "i386") || strings.Contains(lower, "i686"):
		suggestedArch = "x86"
	}

	// 3. Detect Version
	suggestedVer := ""
	matches := verRegex.FindStringSubmatch(base)
	if len(matches) > 1 {
		suggestedVer = matches[1]
	}

	// 4. Suggested Software Name (text before version/arch if applicable)
	suggestedName := base
	if suggestedVer != "" {
		if idx := strings.Index(base, matches[0]); idx > 0 {
			cleanName := strings.Trim(base[:idx], " -_.")
			if cleanName != "" {
				suggestedName = cleanName
			}
		}
	}

	// Sanitize suggestedName: strip replacement chars, consecutive ?, and trailing noise
	suggestedName = strings.ReplaceAll(suggestedName, "\ufffd", "")
	for strings.Contains(suggestedName, "???") {
		suggestedName = strings.ReplaceAll(suggestedName, "???", "")
	}
	suggestedName = strings.Trim(suggestedName, " -_./\\?")
	if suggestedName == "" {
		suggestedName = "Software"
	}

	return suggestedOS, suggestedArch, suggestedVer, suggestedName
}

// isAllowedLocalPath 校验本地文件/扫描路径必须严格位于允许的 IncomingDir 或 RootDir 目录之内。
func (s *StorageService) isAllowedLocalPath(targetPath string) bool {
	if s == nil || s.cfg == nil {
		return false
	}
	return config.IsPathWithinBase(targetPath, s.cfg.Storage.IncomingDir) ||
		config.IsPathWithinBase(targetPath, s.cfg.Storage.RootDir)
}

// ScanDirectory scans a local folder for candidate software package files
func (s *StorageService) ScanDirectory(scanPath string) ([]*ScannedFile, error) {
	if strings.TrimSpace(scanPath) == "" {
		scanPath = s.cfg.Storage.IncomingDir
	}

	// If scanPath is relative, resolve from current working directory
	absScanPath, err := filepath.Abs(scanPath)
	if err != nil {
		return nil, fmt.Errorf("无效的扫描路径: %w", err)
	}
	if !s.isAllowedLocalPath(absScanPath) {
		return nil, fmt.Errorf("安全限制：仅允许扫描软件存储目录或 incoming 缓存目录内的路径")
	}

	info, err := os.Stat(absScanPath)
	if err != nil {
		return nil, fmt.Errorf("指定路径不存在或无法访问: %w", err)
	}

	results := make([]*ScannedFile, 0)

	// If single file
	if !info.IsDir() {
		osName, arch, ver, name := ParseFilenameMetadata(info.Name())
		results = append(results, &ScannedFile{
			AbsolutePath:  absScanPath,
			FileName:      info.Name(),
			SizeBytes:     info.Size(),
			SizeStr:       FormatFileSize(info.Size()),
			Ext:           filepath.Ext(info.Name()),
			SuggestedOS:   osName,
			SuggestedArch: arch,
			SuggestedVer:  ver,
			SuggestedName: name,
		})
		return results, nil
	}

	// If directory, walk and collect files
	entries, err := os.ReadDir(absScanPath)
	if err != nil {
		return nil, fmt.Errorf("读取目录失败: %w", err)
	}

	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		// Filter out dotfiles or db files
		if strings.HasPrefix(name, ".") || strings.HasSuffix(name, ".db") || strings.HasSuffix(name, ".tmp") || strings.HasSuffix(name, ".log") {
			continue
		}

		fullPath := filepath.Join(absScanPath, name)
		fileInfo, err := entry.Info()
		if err != nil {
			continue
		}

		osName, arch, ver, sName := ParseFilenameMetadata(name)
		results = append(results, &ScannedFile{
			AbsolutePath:  fullPath,
			FileName:      name,
			SizeBytes:     fileInfo.Size(),
			SizeStr:       FormatFileSize(fileInfo.Size()),
			Ext:           filepath.Ext(name),
			SuggestedOS:   osName,
			SuggestedArch: arch,
			SuggestedVer:  ver,
			SuggestedName: sName,
		})
	}

	return results, nil
}

// ArchiveLocalFile moves or links local file into repository storage
func (s *StorageService) ArchiveLocalFile(
	srcAbsPath string,
	softwareID int64,
	softwareName string,
	osName string,
	version string,
	arch string,
	moveFile bool,
) (int64, string, string, string, error) {
	if !s.isAllowedLocalPath(srcAbsPath) {
		return 0, "", "", "", fmt.Errorf("安全限制：待归档文件路径越出允许存储目录边界")
	}
	srcFile, err := os.Open(srcAbsPath)
	if err != nil {
		return 0, "", "", "", fmt.Errorf("打开本地文件失败: %w", err)
	}
	defer srcFile.Close()

	srcInfo, err := srcFile.Stat()
	if err != nil {
		return 0, "", "", "", err
	}

	// Calculate SHA256
	hasher := sha256.New()

	if moveFile {
		// Move/Copy to standard storage root
		osFolder := NormalizeOS(osName)
		subDir := filepath.Join(GetSoftwareFolderName(softwareID, softwareName), osFolder)
		fullDir := filepath.Join(s.cfg.Storage.RootDir, subDir)
		if err := os.MkdirAll(fullDir, 0755); err != nil {
			return 0, "", "", "", fmt.Errorf("创建存储目标目录失败: %w", err)
		}

		rawExt := filepath.Ext(filepath.Base(srcInfo.Name()))
		ext := ""
		if rawExt != "" && len(rawExt) <= 20 && !strings.ContainsAny(rawExt, `/\:*?"<>|`) && !strings.Contains(rawExt, "..") {
			ext = rawExt
		}
		safeVersion := config.SanitizePathSegment(version, "latest")
		safeArch := config.SanitizePathSegment(arch, "all")
		timestamp := time.Now().Unix()
		localFileName := fmt.Sprintf("%s_%s_%d%s", safeVersion, safeArch, timestamp, ext)
		destFullPath := filepath.Join(fullDir, localFileName)
		if !config.IsPathWithinBase(destFullPath, s.cfg.Storage.RootDir) {
			return 0, "", "", "", fmt.Errorf("安全限制：目标归档路径越出允许存储目录边界")
		}

		dstFile, err := os.Create(destFullPath)
		if err != nil {
			return 0, "", "", "", fmt.Errorf("创建目标文件失败: %w", err)
		}
		defer dstFile.Close()

		writer := io.MultiWriter(dstFile, hasher)
		written, err := io.Copy(writer, srcFile)
		if err != nil {
			_ = os.Remove(destFullPath)
			return 0, "", "", "", fmt.Errorf("文件拷贝/落盘失败: %w", err)
		}

		// Close files before attempting to remove source if moving
		srcFile.Close()
		dstFile.Close()
		_ = os.Remove(srcAbsPath) // Remove original if move succeeds

		sha256Hex := hex.EncodeToString(hasher.Sum(nil))
		relPath := filepath.ToSlash(filepath.Join(subDir, localFileName))
		return written, sha256Hex, relPath, localFileName, nil
	}

	// If not moving, stream to calculate SHA256 in-place and reference directly
	written, err := io.Copy(hasher, srcFile)
	if err != nil {
		return 0, "", "", "", fmt.Errorf("计算文件SHA256失败: %w", err)
	}

	sha256Hex := hex.EncodeToString(hasher.Sum(nil))
	return written, sha256Hex, srcAbsPath, srcInfo.Name(), nil
}

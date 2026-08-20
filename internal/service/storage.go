package service

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"mime/multipart"
	"os"
	"path/filepath"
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
	case strings.Contains(lower, "win"):
		return "win"
	case strings.Contains(lower, "mac") || strings.Contains(lower, "darwin"):
		return "mac"
	case strings.Contains(lower, "linux"):
		return "linux"
	default:
		return "common"
	}
}

// SaveUploadedPackage saves multipart file to local disk and returns size, sha256, path, and filename
func (s *StorageService) SaveUploadedPackage(
	fileHeader *multipart.FileHeader,
	softwareID int64,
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
	subDir := filepath.Join(fmt.Sprintf("soft_%d", softwareID), osFolder)
	fullDir := filepath.Join(s.cfg.Storage.RootDir, subDir)

	if err := os.MkdirAll(fullDir, 0755); err != nil {
		return 0, "", "", "", fmt.Errorf("failed to create target storage directory: %w", err)
	}

	ext := filepath.Ext(fileHeader.Filename)
	safeVersion := strings.ReplaceAll(strings.TrimSpace(version), " ", "_")
	safeArch := strings.ReplaceAll(strings.TrimSpace(arch), " ", "_")
	timestamp := time.Now().Unix()

	localFileName := fmt.Sprintf("%s_%s_%d%s", safeVersion, safeArch, timestamp, ext)
	fullFilePath := filepath.Join(fullDir, localFileName)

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

// SaveUploadedIcon saves software icon
func (s *StorageService) SaveUploadedIcon(fileHeader *multipart.FileHeader) (string, error) {
	src, err := fileHeader.Open()
	if err != nil {
		return "", fmt.Errorf("failed to open icon file: %w", err)
	}
	defer src.Close()

	ext := filepath.Ext(fileHeader.Filename)
	if ext == "" {
		ext = ".png"
	}
	iconFileName := fmt.Sprintf("icon_%d%s", time.Now().UnixNano(), ext)
	fullPath := filepath.Join(s.cfg.Storage.IconsDir, iconFileName)

	dst, err := os.Create(fullPath)
	if err != nil {
		return "", fmt.Errorf("failed to create icon file: %w", err)
	}
	defer dst.Close()

	if _, err := io.Copy(dst, src); err != nil {
		return "", fmt.Errorf("failed to copy icon file: %w", err)
	}

	return "/api/v1/icons/" + iconFileName, nil
}

// ResolveAbsolutePath resolves absolute path from stored local_file_path
func (s *StorageService) ResolveAbsolutePath(storedPath string) string {
	if filepath.IsAbs(storedPath) {
		return storedPath
	}
	return filepath.Join(s.cfg.Storage.RootDir, storedPath)
}

// CheckFileIntegrity checks if file exists and validates SHA256
func (s *StorageService) CheckFileIntegrity(storedPath string, expectedSHA256 string) (int, error) {
	// Status: 1 = normal, 2 = missing, 3 = damaged
	absPath := s.ResolveAbsolutePath(storedPath)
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
	absPath := s.ResolveAbsolutePath(storedPath)
	if err := os.Remove(absPath); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

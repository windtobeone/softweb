package parser

import (
	"regexp"
	"strconv"
	"strings"
)

var preReleaseRegex = regexp.MustCompile(`(?i)(beta|alpha|preview|rc|insider|nightly|canary|dev|pre|test|snapshot|ea)`)

// IsStableVersion 检查版本号是否为稳定版本 (过滤 Beta/Alpha/Preview/RC 等)
func IsStableVersion(ver string) bool {
	ver = strings.TrimSpace(ver)
	if ver == "" {
		return false
	}
	return !preReleaseRegex.MatchString(ver)
}

// CleanVersion 清理版本号前缀 (如 'v1.2.3' -> '1.2.3')
func CleanVersion(ver string) string {
	ver = strings.TrimSpace(ver)
	ver = strings.TrimPrefix(ver, "v")
	ver = strings.TrimPrefix(ver, "V")
	return strings.TrimSpace(ver)
}

// CompareVersions 语义化版本比对
// 返回: 1 (v1 > v2), -1 (v1 < v2), 0 (v1 == v2)
func CompareVersions(v1, v2 string) int {
	v1Clean := CleanVersion(v1)
	v2Clean := CleanVersion(v2)

	if v1Clean == v2Clean {
		return 0
	}

	parts1 := splitVersion(v1Clean)
	parts2 := splitVersion(v2Clean)

	maxLen := len(parts1)
	if len(parts2) > maxLen {
		maxLen = len(parts2)
	}

	for i := 0; i < maxLen; i++ {
		var n1, n2 int64
		if i < len(parts1) {
			n1 = parts1[i]
		}
		if i < len(parts2) {
			n2 = parts2[i]
		}

		if n1 > n2 {
			return 1
		}
		if n1 < n2 {
			return -1
		}
	}

	return 0
}

func splitVersion(ver string) []int64 {
	// 去除可能携带的附加标识 (如 1.87.0-1 -> 1.87.0)
	if idx := strings.IndexAny(ver, "-+ _"); idx != -1 {
		ver = ver[:idx]
	}

	rawParts := strings.Split(ver, ".")
	var parts []int64
	for _, p := range rawParts {
		p = strings.TrimSpace(p)
		if n, err := strconv.ParseInt(p, 10, 64); err == nil {
			parts = append(parts, n)
		} else {
			// 如果包含非纯数字字符，提取前导数字
			numStr := ""
			for _, r := range p {
				if r >= '0' && r <= '9' {
					numStr += string(r)
				} else {
					break
				}
			}
			if num, err := strconv.ParseInt(numStr, 10, 64); err == nil {
				parts = append(parts, num)
			} else {
				parts = append(parts, 0)
			}
		}
	}
	return parts
}

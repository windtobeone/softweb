package service

import (
	"strings"
	"sync"
)

var builtinIconAliases = map[string][]string{
	"visualstudiocode": {"vscode", "visual-studio-code", "vscode"},
	"vscode":           {"visual-studio-code", "vscode"},
	"wechat":           {"微信", "weixin", "wechat"},
	"weixin":           {"微信", "wechat"},
	"微信":               {"wechat", "weixin"},
	"qq":               {"腾讯qq", "qq"},
	"wps":              {"wpsoffice", "wps office", "wps"},
	"wpsoffice":        {"wps", "wps office"},
	"7zip":             {"7-zip", "7zip"},
	"googlechrome":     {"google-chrome", "chrome", "谷歌浏览器"},
	"chrome":           {"google-chrome", "谷歌浏览器"},
	"mozillafirefox":   {"firefox", "火狐浏览器"},
	"firefox":          {"firefox", "火狐浏览器"},
	"git":              {"git"},
	"docker":           {"docker", "docker-desktop"},
	"dockerdesktop":    {"docker"},
	"obsidian":         {"obsidian"},
	"vlc":              {"vlc", "vlc-media-player"},
	"telegram":         {"telegram", "telegram-desktop"},
	"telegramdesktop":  {"telegram"},
	"discord":          {"discord"},
	"notion":           {"notion"},
	"potplayer":        {"potplayer"},
	"bandizip":         {"bandizip"},
	"everything":       {"everything"},
	"notepad":          {"notepad-plus-plus", "notepad++"},
	"notepadplusplus":  {"notepad-plus-plus", "notepad++"},
	"dingtalk":         {"钉钉", "dingtalk"},
	"钉钉":               {"dingtalk"},
	"wecom":            {"企业微信", "wxwork"},
	"企业微信":             {"wecom", "wxwork"},
	"python":           {"python"},
	"nodejs":           {"nodejs", "node"},
	"postman":          {"postman"},
	"dbeaver":          {"dbeaver"},
	"wireshark":        {"wireshark"},
	"bitwarden":        {"bitwarden"},
	"1password":        {"1password"},
	"qbittorrent":      {"qbittorrent"},
	"tailscale":        {"tailscale"},
	"putty":            {"putty"},
	"winscp":           {"winscp"},
	"filezilla":        {"filezilla"},
	"obs":              {"obs-studio", "obs"},
	"obsstudio":        {"obs-studio", "obs"},
}

func normalizeTokenKey(raw string) string {
	lower := strings.ToLower(strings.TrimSpace(raw))
	if lower == "" {
		return ""
	}
	var b strings.Builder
	for _, r := range lower {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r > 127 {
			b.WriteRune(r)
		}
	}
	return b.String()
}

var (
	aliasEquivOnce sync.Once
	aliasEquivMap  map[string][]string
)

func getAliasEquivMap() map[string][]string {
	aliasEquivOnce.Do(func() {
		// 构建基于 builtinIconAliases 的无向连通分量映射，使中英文别名（如 微信 <-> WeChat）双向互通
		adj := make(map[string]map[string]bool)
		addEdge := func(a, b string) {
			if a == "" || b == "" {
				return
			}
			if adj[a] == nil {
				adj[a] = make(map[string]bool)
			}
			if adj[b] == nil {
				adj[b] = make(map[string]bool)
			}
			adj[a][b] = true
			adj[b][a] = true
		}
		for k, vals := range builtinIconAliases {
			nk := normalizeTokenKey(k)
			for _, v := range vals {
				nv := normalizeTokenKey(v)
				addEdge(nk, nv)
			}
		}
		aliasEquivMap = make(map[string][]string, len(adj))
		for start := range adj {
			if _, done := aliasEquivMap[start]; done {
				continue
			}
			// BFS collecting full connected component
			comp := []string{start}
			visited := map[string]bool{start: true}
			for i := 0; i < len(comp); i++ {
				cur := comp[i]
				for nb := range adj[cur] {
					if !visited[nb] {
						visited[nb] = true
						comp = append(comp, nb)
					}
				}
			}
			for _, node := range comp {
				aliasEquivMap[node] = comp
			}
		}
	})
	return aliasEquivMap
}

func isGenericSegmentToken(norm string) bool {
	switch norm {
	case "", "win", "windows", "mac", "macos", "osx", "linux", "all",
		"x64", "x86", "arm64", "amd64", "32bit", "64bit", "x8664", "universal":
		return true
	default:
		return false
	}
}

// equivalentSoftwareNameKeys 生成软件名的归一化匹配键集合（含双向中英文别名），用于同平台跨源自动归并。
func equivalentSoftwareNameKeys(names ...string) map[string]bool {
	keys := make(map[string]bool)
	equiv := getAliasEquivMap()
	addKey := func(raw string) {
		norm := normalizeTokenKey(raw)
		if isGenericSegmentToken(norm) {
			return
		}
		keys[norm] = true
		if group, ok := equiv[norm]; ok {
			for _, g := range group {
				if !isGenericSegmentToken(g) {
					keys[g] = true
				}
			}
		}
	}

	for _, name := range names {
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}
		addKey(name)
		if idx := strings.Index(name, "("); idx > 0 {
			addKey(name[:idx])
			if end := strings.Index(name[idx:], ")"); end > 1 {
				addKey(name[idx+1 : idx+end])
			}
		}
		for _, part := range strings.Split(name, "/") {
			addKey(part)
		}
	}
	return keys
}

func toKebabSlug(raw string) string {
	lower := strings.ToLower(strings.TrimSpace(raw))
	var b strings.Builder
	prevDash := false
	for _, r := range lower {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			prevDash = false
		} else if !prevDash && b.Len() > 0 {
			b.WriteByte('-')
			prevDash = true
		}
	}
	return strings.Trim(b.String(), "-")
}

func buildCandidateIconTokens(softwareName, sourceSoftwareID string) []string {
	seen := make(map[string]bool)
	var ordered []string
	add := func(v string) {
		v = strings.TrimSpace(v)
		if v == "" {
			return
		}
		key := strings.ToLower(v)
		if !seen[key] {
			seen[key] = true
			ordered = append(ordered, v)
		}
	}

	add(softwareName)
	// Strip "(EnglishName)" or "A / B" segments
	if idx := strings.Index(softwareName, "("); idx > 0 {
		add(softwareName[:idx])
		if end := strings.Index(softwareName[idx:], ")"); end > 1 {
			add(softwareName[idx+1 : idx+end])
		}
	}
	for _, part := range strings.Split(softwareName, "/") {
		add(part)
	}

	if sourceSoftwareID != "" {
		cleanID := strings.TrimPrefix(strings.TrimPrefix(sourceSoftwareID, "qqsoft."), "360soft.")
		add(cleanID)
		if dot := strings.LastIndex(cleanID, "."); dot >= 0 && dot+1 < len(cleanID) {
			add(cleanID[dot+1:])
		}
	}

	// Expand normalized keys & kebab forms & builtin aliases
	snapshot := append([]string{}, ordered...)
	for _, item := range snapshot {
		if k := toKebabSlug(item); k != "" {
			add(k)
		}
		if norm := normalizeTokenKey(item); norm != "" {
			add(norm)
			if aliases, ok := builtinIconAliases[norm]; ok {
				for _, al := range aliases {
					add(al)
					if ak := toKebabSlug(al); ak != "" {
						add(ak)
					}
				}
			}
		}
	}

	return ordered
}


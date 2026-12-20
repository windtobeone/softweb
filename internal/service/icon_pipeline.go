package service

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

func (r *IconResolver) lookupCatalogIcon(softwareName, sourceSoftwareID string, tokens []string) string {
	if r.db == nil {
		return ""
	}
	var direct string
	if strings.TrimSpace(sourceSoftwareID) != "" {
		_ = r.db.QueryRow(`SELECT COALESCE(icon_url, '') FROM tool_sync_catalog WHERE id = ? AND icon_url != '' LIMIT 1`, sourceSoftwareID).Scan(&direct)
		if direct != "" {
			return direct
		}
	}

	// Build exact lower candidates
	lowerSeen := make(map[string]bool)
	var candidates []string
	for _, t := range tokens {
		lt := strings.ToLower(strings.TrimSpace(t))
		if lt != "" && !lowerSeen[lt] {
			lowerSeen[lt] = true
			candidates = append(candidates, lt)
		}
		if len(candidates) >= 12 {
			break
		}
	}
	if len(candidates) == 0 {
		return ""
	}

	placeholders := strings.Repeat("?,", len(candidates))
	placeholders = placeholders[:len(placeholders)-1]
	args := make([]interface{}, 0, len(candidates)*3)
	for _, c := range candidates {
		args = append(args, c)
	}
	for _, c := range candidates {
		args = append(args, c)
	}
	for _, c := range candidates {
		args = append(args, c)
	}

	query := fmt.Sprintf(`
		SELECT icon_url FROM tool_sync_catalog
		WHERE icon_url != '' AND (LOWER(name) IN (%s) OR LOWER(moniker) IN (%s) OR LOWER(id) IN (%s))
		ORDER BY CASE source WHEN 'qq_soft' THEN 1 WHEN '360_soft' THEN 2 ELSE 3 END
		LIMIT 1
	`, placeholders, placeholders, placeholders)

	var matched string
	if err := r.db.QueryRow(query, args...).Scan(&matched); err == nil && matched != "" {
		return matched
	}
	return ""
}

func (r *IconResolver) lookupCatalogHomepage(softwareName, sourceSoftwareID string) string {
	if r.db == nil {
		return ""
	}
	var hp string
	if strings.TrimSpace(sourceSoftwareID) != "" {
		_ = r.db.QueryRow(`SELECT COALESCE(homepage, '') FROM tool_sync_catalog WHERE id = ? AND homepage != '' LIMIT 1`, sourceSoftwareID).Scan(&hp)
		if hp != "" {
			return hp
		}
	}
	if strings.TrimSpace(softwareName) != "" {
		_ = r.db.QueryRow(`SELECT COALESCE(homepage, '') FROM tool_sync_catalog WHERE LOWER(name) = LOWER(?) AND homepage != '' LIMIT 1`, softwareName).Scan(&hp)
	}
	return strings.TrimSpace(hp)
}

type dashboardMetadataEntry struct {
	Aliases []string `json:"aliases"`
	Colors  struct {
		Dark  string `json:"dark"`
		Light string `json:"light"`
	} `json:"colors"`
	Base string `json:"base"`
}

func (r *IconResolver) ensureDashboardIndex(ctx context.Context) map[string]string {
	r.dashMu.Lock()
	if len(r.dashSlugMap) > 0 && time.Since(r.dashFetchedAt) < dashboardIndexTTL {
		copied := r.dashSlugMap
		r.dashMu.Unlock()
		return copied
	}
	r.dashMu.Unlock()

	if strings.TrimSpace(r.dashboardMetaURL) == "" {
		return nil
	}

	reqCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, r.dashboardMetaURL, nil)
	if err != nil {
		return nil
	}
	req.Header.Set("Accept", "application/json")
	resp, err := r.client.Do(req)
	if err != nil {
		log.Printf("[IconResolver] Dashboard icons index fetch failed: %v", err)
		return nil
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil
	}

	var parsed map[string]dashboardMetadataEntry
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil
	}

	slugMap := make(map[string]string, len(parsed)*2)
	for slug, entry := range parsed {
		if norm := normalizeTokenKey(slug); norm != "" {
			if _, exists := slugMap[norm]; !exists {
				slugMap[norm] = slug
			}
		}
		if kebab := toKebabSlug(slug); kebab != "" {
			if _, exists := slugMap[kebab]; !exists {
				slugMap[kebab] = slug
			}
		}
		for _, alias := range entry.Aliases {
			if norm := normalizeTokenKey(alias); norm != "" {
				if _, exists := slugMap[norm]; !exists {
					slugMap[norm] = slug
				}
			}
		}
	}

	r.dashMu.Lock()
	r.dashSlugMap = slugMap
	r.dashFetchedAt = time.Now()
	r.dashMu.Unlock()
	return slugMap
}

func (r *IconResolver) lookupDashboardIconURL(ctx context.Context, tokens []string) string {
	slugMap := r.ensureDashboardIndex(ctx)
	if len(slugMap) == 0 || strings.TrimSpace(r.dashboardPNGBaseURL) == "" {
		return ""
	}
	base := strings.TrimRight(r.dashboardPNGBaseURL, "/")
	for _, tok := range tokens {
		if slug, ok := slugMap[toKebabSlug(tok)]; ok {
			return fmt.Sprintf("%s/%s.png", base, slug)
		}
		if slug, ok := slugMap[normalizeTokenKey(tok)]; ok {
			return fmt.Sprintf("%s/%s.png", base, slug)
		}
	}
	return ""
}

type itunesSearchResponse struct {
	ResultCount int `json:"resultCount"`
	Results     []struct {
		TrackName     string `json:"trackName"`
		BundleID      string `json:"bundleId"`
		ArtworkUrl512 string `json:"artworkUrl512"`
		ArtworkUrl100 string `json:"artworkUrl100"`
	} `json:"results"`
}

func (r *IconResolver) lookupITunesIconURL(ctx context.Context, softwareName, osName, source string, tokens []string) string {
	if strings.TrimSpace(r.itunesSearchURL) == "" {
		return ""
	}
	// 仅在 macOS / brew_cask 或非纯数字内部名时查询苹果商店
	isMac := strings.EqualFold(osName, "macOS") || strings.EqualFold(source, "brew_cask")
	term := strings.TrimSpace(softwareName)
	if idx := strings.Index(term, "("); idx > 0 {
		term = strings.TrimSpace(term[:idx])
	}
	if term == "" || (!isMac && len([]rune(term)) < 2) {
		return ""
	}

	u, err := url.Parse(r.itunesSearchURL)
	if err != nil {
		return ""
	}
	q := u.Query()
	q.Set("term", term)
	if isMac {
		q.Set("entity", "macSoftware")
	} else {
		q.Set("entity", "macSoftware")
	}
	q.Set("limit", "5")
	u.RawQuery = q.Encode()

	reqCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, u.String(), nil)
	if err != nil {
		return ""
	}

	resp, err := r.client.Do(req)
	if err != nil || resp.StatusCode != http.StatusOK {
		if resp != nil {
			resp.Body.Close()
		}
		return ""
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return ""
	}
	var data itunesSearchResponse
	if err := json.Unmarshal(body, &data); err != nil {
		return ""
	}

	normTargets := make(map[string]bool)
	for _, tok := range tokens {
		if norm := normalizeTokenKey(tok); norm != "" {
			normTargets[norm] = true
		}
	}

	for _, item := range data.Results {
		trackNorm := normalizeTokenKey(item.TrackName)
		if trackNorm == "" {
			continue
		}
		matched := normTargets[trackNorm]
		if !matched {
			for nt := range normTargets {
				if len(nt) >= 3 && (strings.HasPrefix(trackNorm, nt) || strings.HasPrefix(nt, trackNorm)) {
					matched = true
					break
				}
			}
		}
		if !matched {
			continue
		}

		art := strings.TrimSpace(item.ArtworkUrl512)
		if art == "" && item.ArtworkUrl100 != "" {
			art = strings.Replace(item.ArtworkUrl100, "100x100bb", "512x512bb", 1)
		}
		if art != "" {
			return art
		}
	}
	return ""
}

var (
	htmlLinkTagRegex = regexp.MustCompile(`(?is)<link\b[^>]*>`)
	htmlAttrRegex    = regexp.MustCompile(`(?is)([a-z0-9_-]+)\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s>]+))`)
)

func (r *IconResolver) extractHomepageIconCandidates(ctx context.Context, homepage string) []string {
	baseURL, err := url.Parse(strings.TrimSpace(homepage))
	if err != nil || (baseURL.Scheme != "http" && baseURL.Scheme != "https") || baseURL.Host == "" {
		return nil
	}

	type scoredCandidate struct {
		url   string
		score int
	}
	var candidates []scoredCandidate

	reqCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, baseURL.String(), nil)
	if err == nil {
		req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36")
		req.Header.Set("Accept", "text/html,application/xhtml+xml;q=0.9,*/*;q=0.8")
		if resp, err := r.client.Do(req); err == nil {
			func() {
				defer resp.Body.Close()
				if resp.StatusCode >= 200 && resp.StatusCode < 300 {
					body, _ := io.ReadAll(io.LimitReader(resp.Body, 512*1024))
					htmlStr := string(body)
					if headEnd := strings.Index(strings.ToLower(htmlStr), "</head>"); headEnd > 0 {
						htmlStr = htmlStr[:headEnd]
					}
					for _, tag := range htmlLinkTagRegex.FindAllString(htmlStr, 50) {
						attrs := map[string]string{}
						for _, m := range htmlAttrRegex.FindAllStringSubmatch(tag, -1) {
							k := strings.ToLower(m[1])
							val := m[2]
							if val == "" {
								val = m[3]
							}
							if val == "" {
								val = m[4]
							}
							attrs[k] = strings.TrimSpace(val)
						}
						rel := strings.ToLower(attrs["rel"])
						href := attrs["href"]
						if href == "" || rel == "" || strings.Contains(rel, "mask-icon") {
							continue
						}
						score := 0
						switch {
						case strings.Contains(rel, "apple-touch-icon"):
							score = 100
						case rel == "icon" || strings.Contains(rel, "shortcut icon") || strings.Contains(rel, "fluid-icon"):
							score = 50
						default:
							continue
						}
						if sizes := strings.ToLower(attrs["sizes"]); sizes != "" {
							parts := strings.Split(sizes, "x")
							if px, err := strconv.Atoi(parts[0]); err == nil && px > 0 {
								if px > 512 {
									px = 512
								}
								score += px / 10
							}
						}
						if ref, err := url.Parse(href); err == nil {
							abs := baseURL.ResolveReference(ref).String()
							candidates = append(candidates, scoredCandidate{url: abs, score: score})
						}
					}
				}
			}()
		}
	}

	sort.SliceStable(candidates, func(i, j int) bool {
		return candidates[i].score > candidates[j].score
	})

	seen := make(map[string]bool)
	var out []string
	for _, c := range candidates {
		if !seen[c.url] {
			seen[c.url] = true
			out = append(out, c.url)
		}
	}

	defaultFavicon := fmt.Sprintf("%s://%s/favicon.ico", baseURL.Scheme, baseURL.Host)
	if !seen[defaultFavicon] {
		out = append(out, defaultFavicon)
	}
	return out
}


package main

import (
	"encoding/csv"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"regexp"
	"strings"
	"time"
)

// 360 宝库软件模型
type Soft360Item struct {
	Category    string `json:"category"`
	CatID       string `json:"cat_id"`
	SoftID      string `json:"soft_id"`
	Name        string `json:"name"`
	Size        string `json:"size"`
	LogoURL     string `json:"logo_url"`
	Desc        string `json:"desc"`
	DetailURL   string `json:"detail_url"`
	DownloadURL string `json:"download_url"`
}

// 核心正则提取器（匹配 360 宝库服务端真实 HTML 响应）
var (
	ulRegex      = regexp.MustCompile(`(?s)<ul[^>]*class="[^"]*mainList[^"]*"[^>]*data-total="([^"]*)"[^>]*data-current-page="([^"]*)"[^>]*data-type="([^"]*)"[^>]*>([\s\S]*?)</ul>`)
	itemRegex    = regexp.MustCompile(`(?s)<a[^>]*href="(/[^"]+/\d+\.html)"[^>]*>([\s\S]*?)</a>`)
	logoRegex    = regexp.MustCompile(`(?s)<img[^>]*class="[^"]*mainListIcon[^"]*"[^>]*src="([^"]+)"|<img[^>]*src="([^"]+)"[^>]*class="[^"]*mainListIcon[^"]*"`)
	h3TitleRegex = regexp.MustCompile(`(?s)<h3[^>]*title="([^"]+)"`)
	pTitleRegex  = regexp.MustCompile(`(?s)<p[^>]*title="([^"]+)"`)
	sizeRegex    = regexp.MustCompile(`(?s)<div class="sizeViewer"[^>]*>[\s\S]*?<span>([^<]+)</span>`)
	safeURLRegex = regexp.MustCompile(`(?s)safe_url="([^"]+)"`)
)

func fetchPage(client *http.Client, urlStr string) (string, error) {
	req, err := http.NewRequest("GET", urlStr, nil)
	if err != nil {
		return "", err
	}

	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/151.0.0.0 Safari/537.36")
	req.Header.Set("Accept", "text/html,application/xhtml+xml,application/xml;q=0.9,image/avif,image/webp,*/*;q=0.8")
	req.Header.Set("Accept-Language", "zh-CN,zh;q=0.9")
	req.Header.Set("Referer", "https://baoku.360.cn/")

	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("HTTP status %d", resp.StatusCode)
	}

	bodyBytes, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", err
	}

	return string(bodyBytes), nil
}

func parseSoftItems(htmlContent string, defaultCategory string) ([]Soft360Item, string, string, string) {
	var items []Soft360Item
	totalCount := ""
	currentPage := ""
	catType := ""

	ulMatches := ulRegex.FindStringSubmatch(htmlContent)
	var ulBody string
	if len(ulMatches) >= 5 {
		totalCount = ulMatches[1]
		currentPage = ulMatches[2]
		catType = ulMatches[3]
		ulBody = ulMatches[4]
	} else {
		ulBody = htmlContent
	}

	itemMatches := itemRegex.FindAllStringSubmatch(ulBody, -1)
	for _, match := range itemMatches {
		if len(match) < 3 {
			continue
		}
		rawHref := strings.TrimSpace(match[1])
		cardContent := match[2]

		detailURL := rawHref
		if !strings.HasPrefix(detailURL, "http") {
			detailURL = "https://baoku.360.cn" + detailURL
		}

		// 提取 ID (例如 /yxyl/2000004978.html -> 2000004978)
		softID := ""
		if idx := strings.LastIndex(rawHref, "/"); idx != -1 {
			idPart := rawHref[idx+1:]
			softID = strings.TrimSuffix(idPart, ".html")
		}

		// 提取 Logo
		logoURL := ""
		if m := logoRegex.FindStringSubmatch(cardContent); len(m) >= 3 {
			if m[1] != "" {
				logoURL = m[1]
			} else {
				logoURL = m[2]
			}
		}
		if strings.HasPrefix(logoURL, "//") {
			logoURL = "https:" + logoURL
		}

		// 提取名称
		name := ""
		if m := h3TitleRegex.FindStringSubmatch(cardContent); len(m) >= 2 {
			name = m[1]
		}

		// 提取简介
		desc := ""
		if m := pTitleRegex.FindStringSubmatch(cardContent); len(m) >= 2 {
			desc = m[1]
		}

		// 提取大小
		size := ""
		if m := sizeRegex.FindStringSubmatch(cardContent); len(m) >= 2 {
			size = strings.TrimSpace(m[1])
		}

		// 提取官方直链
		downloadURL := ""
		if m := safeURLRegex.FindStringSubmatch(cardContent); len(m) >= 2 {
			downloadURL = strings.TrimSpace(m[1])
		}

		name = strings.TrimSpace(name)
		desc = strings.TrimSpace(desc)

		if name != "" || softID != "" {
			items = append(items, Soft360Item{
				Category:    defaultCategory,
				CatID:       catType,
				SoftID:      softID,
				Name:        name,
				Size:        size,
				LogoURL:     logoURL,
				Desc:        desc,
				DetailURL:   detailURL,
				DownloadURL: downloadURL,
			})
		}
	}

	return items, totalCount, currentPage, catType
}

func main() {
	client := &http.Client{Timeout: 15 * time.Second}

	outputCSVPath := "360_soft_list.csv"
	file, err := os.Create(outputCSVPath)
	if err != nil {
		log.Fatalf("创建 CSV 文件失败: %v", err)
	}
	defer file.Close()

	// 写入 UTF-8 BOM 标头（确保 Excel 打开中文 100% 不乱码）
	file.WriteString("\xEF\xBB\xBF")

	writer := csv.NewWriter(file)
	defer writer.Flush()

	// 写入 CSV 表头
	writer.Write([]string{
		"分类",
		"分类标识",
		"软件ID",
		"软件名称",
		"文件大小",
		"软件Logo图标",
		"软件简介",
		"360宝库详情页链接",
		"官方下载直链",
	})

	log.Println("==========================================================")
	log.Println("  360 软件宝库数据采集工具 - 批量提取与 CSV 导出  ")
	log.Println("==========================================================")

	// 360 宝库精选 19 个高价值纯净办公分类 (排除游戏与股票网银)
	categories := []struct {
		ID   string
		Name string
	}{
		{"bgrj", "办公软件"},
		{"llq", "浏览器"},
		{"ltgj", "聊天工具"},
		{"txtx", "图形图像"},
		{"sprj", "视频软件"},
		{"yyrj", "音乐软件"},
		{"srf", "输入法"},
		{"aqsd", "安全杀毒"},
		{"xzgj", "下载工具"},
		{"ydfy", "阅读翻译"},
		{"yskl", "压缩刻录"},
		{"xtgj", "系统工具"},
		{"wlyy", "网络应用"},
		{"bckf", "编程开发"},
		{"jyxx", "教育学习"},
		{"sjsm", "手机数码"},
		{"ztbz", "主题壁纸"},
		{"qtfl", "其他分类"},
		{"zjbb", "装机必备"},
	}

	var totalExtracted int

	for _, cat := range categories {
		targetBase := fmt.Sprintf("https://baoku.360.cn/%s", cat.ID)
		maxPages := 3 // 每个分类默认提取前 3 页 (~150 款/分类)

		for page := 1; page <= maxPages; page++ {
			pageURL := fmt.Sprintf("%s/", targetBase)
			if page > 1 {
				pageURL = fmt.Sprintf("%s_%d/", targetBase, page)
			}

			log.Printf("⏳ [%s 第 %02d/%02d 页] 正在爬取: %s ...", cat.Name, page, maxPages, pageURL)

			htmlContent, err := fetchPage(client, pageURL)
			if err != nil {
				log.Printf("❌ 获取 [%s 第 %d 页] 失败: %v", cat.Name, page, err)
				continue
			}

			items, catTotal, curPage, _ := parseSoftItems(htmlContent, cat.Name)
			if len(items) == 0 {
				log.Printf("⚠️ [%s 第 %d 页] 未解析到软件列表，该分类已到底", cat.Name, page)
				break
			}

			log.Printf("✅ [%s 第 %s 页 / 库总计 %s 款] 本页解析 %d 款", cat.Name, curPage, catTotal, len(items))

			for _, item := range items {
				writer.Write([]string{
					item.Category,
					item.CatID,
					item.SoftID,
					item.Name,
					item.Size,
					item.LogoURL,
					item.Desc,
					item.DetailURL,
					item.DownloadURL,
				})
				totalExtracted++
			}

			writer.Flush()
			time.Sleep(300 * time.Millisecond) // 防频控平滑间隔
		}
	}

	log.Println("==========================================================")
	log.Printf("🎉 采集完成！全部分类共成功提取 %d 款软件并导出到 CSV: %s", totalExtracted, outputCSVPath)
	log.Println("==========================================================")
}

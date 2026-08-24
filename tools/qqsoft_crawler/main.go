package main

import (
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"log"

	"math/rand"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// SoftItem 单个软件元数据模型
type SoftItem struct {
	CatName     string `json:"cat_name"`
	CatID       string `json:"cat_id"`
	SoftName    string `json:"soft_name"`
	SoftID      string `json:"soft_id"`
	Version     string `json:"version"`
	Size        string `json:"size"`
	Desc        string `json:"desc"`
	DetailURL   string `json:"detail_url"`
	DownloadURL string `json:"download_url"`
}

// CategoryCompareRow 分类统计模型
type CategoryCompareRow struct {
	CatName          string `json:"cat_name"`
	CatID            string `json:"cat_id"`
	FrontStaticTotal string `json:"front_static_total"`
	BackendAPITotal  int    `json:"backend_api_total"`
	RealFetchCount   int    `json:"real_fetch_count"`
}

// RawSoftListPage 原始列表接口响应模型
type RawSoftListPage struct {
	Code  int             `json:"code"`
	Msg   string          `json:"msg"`
	Total int             `json:"total"`
	List  []RawSoftDetail `json:"list"`
}

type RawSoftDetail struct {
	S         interface{} `json:"s"`         // soft_id (可能为 int 或 string)
	Sn        string      `json:"sn"`        // soft_name
	Ver       string      `json:"ver"`       // version
	Fs        string      `json:"fs"`        // file_size
	Fe        string      `json:"fe"`        // feature / desc
	DetailURL string      `json:"detailUrl"` // detail url
}

// RawProxyResp 原始下载链接接口响应模型
type RawProxyResp struct {
	Code int `json:"code"`
	Resp struct {
		SoftList []struct {
			SoftID           interface{} `json:"soft_id"`
			SoftName         string      `json:"soft_name"`
			DownloadHTTPSURL string      `json:"download_https_url"`
			DownloadURL      string      `json:"download_url"`
		} `json:"soft_list"`
	} `json:"resp"`
}

var client = &http.Client{
	Timeout: 30 * time.Second,
}

var jsonpRegex = regexp.MustCompile(`loadList\(([\s\S]*)\)`)

func setCommonHeaders(req *http.Request) {
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/151.0.0.0 Safari/537.36")
	req.Header.Set("Referer", "https://pc.qq.com/")
	req.Header.Set("Accept", "*/*")
	req.Header.Set("Accept-Language", "zh-CN,zh;q=0.9")
	req.Header.Set("Cookie", "RK=4Sq6YHcw5A; ptcz=bc9a526697c5fa73b1ff65832ce51346e3c31e31a7786337193f70f1ad36832c; qq_domain_video_guid_verify=3967101534882ddd; _qimei_uuid42=1a7160c1f38100a9a43130542e56f82f4479d9b4b5; pgv_pvid=8896279058; _qimei_fingerprint=8a9b8edf89986c0756bfa88fc1881d54; _qimei_h38=fded9489a43130542e56f82f0200000e41a716; pgv_info=ssid=s1818069044;")
}

func getSoftPage(catID string, offset, limit, retry int) (*RawSoftListPage, error) {
	reqURL := fmt.Sprintf("https://luban.m.qq.com/api/public/softReportApi/getSoftList?callback=loadList&c=%s&sort=0&offset=%d&limit=%d&noplugin=0",
		catID, offset, limit)

	for attempt := 1; attempt <= retry; attempt++ {
		req, err := http.NewRequest("GET", reqURL, nil)
		if err != nil {
			return nil, err
		}
		setCommonHeaders(req)

		resp, err := client.Do(req)
		if err != nil {
			log.Printf("[重试 %d/%d] 请求列表异常 catid=%s, offset=%d: %v", attempt, retry, catID, offset, err)
			time.Sleep(time.Duration(1500+rand.Intn(1000)) * time.Millisecond)
			continue
		}

		bodyBytes, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if err != nil {
			log.Printf("[重试 %d/%d] 读取响应失败: %v", attempt, retry, err)
			continue
		}

		// 正则提取 JSONP 内的 JSON 内容
		matches := jsonpRegex.FindSubmatch(bodyBytes)
		if len(matches) > 1 {
			var pageData RawSoftListPage
			if err := json.Unmarshal(matches[1], &pageData); err == nil {
				return &pageData, nil
			} else {
				log.Printf("[重试 %d/%d] 反序列化 JSON 失败: %v", attempt, retry, err)
			}
		} else {
			log.Printf("[重试 %d/%d] JSONP 未匹配到数据, 响应截取: %s", attempt, retry, string(bodyBytes[:min(len(bodyBytes), 150)]))
		}

		time.Sleep(time.Duration(1500+rand.Intn(1000)) * time.Millisecond)
	}

	return nil, fmt.Errorf("列表接口连续失败 catid=%s, offset=%d", catID, offset)
}

func fetchAllSoftByCat(catID string) (int, []RawSoftDetail, error) {
	var allSoft []RawSoftDetail
	total := 0
	offset := 0
	limit := 28

	for {
		pageData, err := getSoftPage(catID, offset, limit, 3)
		if err != nil {
			return total, allSoft, err
		}

		total = pageData.Total
		if len(pageData.List) == 0 {
			break
		}

		allSoft = append(allSoft, pageData.List...)
		offset += limit
		log.Printf("  -> 已加载列表进度: %d/%d 款软件...", len(allSoft), total)

		if len(allSoft) >= total {
			break
		}
		time.Sleep(time.Duration(800+rand.Intn(600)) * time.Millisecond)
	}

	return total, allSoft, nil
}

func getDownloadURL(softID string, retry int) string {
	apiURL := "https://luban.m.qq.com/api/public/software-manager/softwareProxy"

	formData := url.Values{}
	formData.Set("cmdid", "3318")
	formData.Set("jprxReq[req][soft_id_list][]", softID)

	for attempt := 1; attempt <= retry; attempt++ {
		req, err := http.NewRequest("POST", apiURL, strings.NewReader(formData.Encode()))
		if err != nil {
			return ""
		}
		setCommonHeaders(req)
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded; charset=UTF-8")

		resp, err := client.Do(req)
		if err != nil {
			time.Sleep(time.Duration(600+rand.Intn(600)) * time.Millisecond)
			continue
		}

		bodyBytes, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if err != nil {
			continue
		}

		var proxyResp RawProxyResp
		if err := json.Unmarshal(bodyBytes, &proxyResp); err == nil {
			if len(proxyResp.Resp.SoftList) > 0 {
				dlURL := proxyResp.Resp.SoftList[0].DownloadHTTPSURL
				if dlURL == "" {
					dlURL = proxyResp.Resp.SoftList[0].DownloadURL
				}
				if dlURL != "" {
					return dlURL
				}
			}
		}
		time.Sleep(time.Duration(600+rand.Intn(600)) * time.Millisecond)
	}

	return ""
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func main() {
	fmt.Println("==================================================================")
	fmt.Println("  腾讯软件中心 Go 语言全能爬取引擎 (QQSoft Go Crawler v1.0.0)")
	fmt.Println("==================================================================")

	catList := []struct {
		CatID      string
		CatName    string
		FrontTotal string
	}{
		{CatID: "7", CatName: "图片", FrontTotal: "507"},
	}

	var catCompareRows []CategoryCompareRow
	var softRows []SoftItem

	for _, cat := range catList {
		cid := cat.CatID
		cname := cat.CatName
		frontTotal := cat.FrontTotal
		fmt.Printf("\n🚀 正在采集分类：【%s】(catid=%s, 前端标记总数=%s)...\n", cname, cid, frontTotal)

		backendTotal, rawList, err := fetchAllSoftByCat(cid)
		if err != nil {
			log.Printf("采集分类 %s 发生错误: %v", cname, err)
			continue
		}

		realCount := len(rawList)
		catCompareRows = append(catCompareRows, CategoryCompareRow{
			CatName:          cname,
			CatID:            cid,
			FrontStaticTotal: frontTotal,
			BackendAPITotal:  backendTotal,
			RealFetchCount:   realCount,
		})

		fmt.Printf("✅ 列表抓取完毕！后端共返回 %d 款软件，正在逐一提取官方直链...\n", realCount)

		for i, soft := range rawList {
			softIDStr := fmt.Sprintf("%v", soft.S)
			dlURL := ""
			if softIDStr != "" && softIDStr != "<nil>" {
				dlURL = getDownloadURL(softIDStr, 2)
			}

			item := SoftItem{
				CatName:     cname,
				CatID:       cid,
				SoftName:    soft.Sn,
				SoftID:      softIDStr,
				Version:     soft.Ver,
				Size:        soft.Fs,
				Desc:        soft.Fe,
				DetailURL:   fmt.Sprintf("https://soft.qq.com%s", soft.DetailURL),
				DownloadURL: dlURL,
			}
			softRows = append(softRows, item)

			if (i+1)%10 == 0 || i+1 == realCount {
				fmt.Printf("  -> 直链解析进度: %d/%d (当前软件: %s | 直链: %t)\n", i+1, realCount, soft.Sn, dlURL != "")
			}
			time.Sleep(time.Duration(300+rand.Intn(400)) * time.Millisecond)
		}

		fmt.Printf("🎉 【%s】全部软件解析完成！前端标记: %s | 后端返回: %d | 实际采集: %d\n", cname, frontTotal, backendTotal, len(softRows))
	}

	// 1. 导出 soft_list.csv (带 UTF-8 BOM，Excel 100% 兼容)
	csvFile, err := os.Create("soft_list.csv")
	if err != nil {
		log.Fatalf("创建 soft_list.csv 失败: %v", err)
	}
	defer csvFile.Close()

	// 写入 UTF-8 BOM
	csvFile.Write([]byte{0xEF, 0xBB, 0xBF})
	csvWriter := csv.NewWriter(csvFile)
	_ = csvWriter.Write([]string{"分类名称", "分类ID", "软件名称", "腾讯软件ID", "最新版本", "文件大小", "软件简介", "腾讯详情页", "官方下载直链"})

	for _, s := range softRows {
		_ = csvWriter.Write([]string{
			s.CatName, s.CatID, s.SoftName, s.SoftID, s.Version, s.Size, s.Desc, s.DetailURL, s.DownloadURL,
		})
	}
	csvWriter.Flush()

	// 2. 导出 soft_list.json (格式化 JSON)
	jsonData, err := json.MarshalIndent(softRows, "", "  ")
	if err == nil {
		_ = os.WriteFile("soft_list.json", jsonData, 0644)
	}

	// 3. 导出 category_compare.csv
	compFile, err := os.Create("category_compare.csv")
	if err == nil {
		defer compFile.Close()
		compFile.Write([]byte{0xEF, 0xBB, 0xBF})
		compWriter := csv.NewWriter(compFile)
		_ = compWriter.Write([]string{"分类名称", "分类ID", "前端静态总数", "后端API总数", "实际抓取数量"})
		for _, c := range catCompareRows {
			_ = compWriter.Write([]string{
				c.CatName, c.CatID, c.FrontStaticTotal, strconv.Itoa(c.BackendAPITotal), strconv.Itoa(c.RealFetchCount),
			})
		}
		compWriter.Flush()
	}

	validDownload := 0
	for _, s := range softRows {
		if s.DownloadURL != "" {
			validDownload++
		}
	}

	fmt.Println("\n==================================================================")
	fmt.Println("  ✅ 全部采集完成！已成功导出：")
	fmt.Println("    1. soft_list.csv (包含 UTF-8 BOM)")
	fmt.Println("    2. soft_list.json (完整 JSON 结构)")
	fmt.Println("    3. category_compare.csv (分类数据对比)")
	fmt.Printf("  📊 统计: 共采集 %d 款软件，其中 %d 款成功获取到官方高速直链 (成功率: %.1f%%)\n",
		len(softRows), validDownload, float64(validDownload)/float64(len(softRows))*100)
	fmt.Println("==================================================================")
}

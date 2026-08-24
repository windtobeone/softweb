package main

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	_ "modernc.org/sqlite"
)

type softwareProxyResp struct {
	TrpcRetCode int `json:"trpcRetCode"`
	Resp        struct {
		SoftList []struct {
			SoftID     int    `json:"soft_id"`
			SoftName   string `json:"soft_name"`
			VerName    string `json:"ver_name"`
			Logo48File string `json:"Logo48File"`
			FileSize   string `json:"file_size"`
			FileName   string `json:"file_name"`
			URL        string `json:"url"`
		} `json:"soft_list"`
	} `json:"resp"`
}

func main() {
	db, err := sql.Open("sqlite", "./storage/db/soft.db")
	if err != nil {
		log.Fatalf("打开数据库失败: %v", err)
	}
	defer db.Close()

	// 1. 读取所有 qq_soft 的软件 ID
	rows, err := db.Query("SELECT id, name FROM tool_sync_catalog WHERE source = 'qq_soft'")
	if err != nil {
		log.Fatalf("查询大盘失败: %v", err)
	}

	type itemInfo struct {
		ID   string
		Name string
	}
	var allItems []itemInfo
	for rows.Next() {
		var item itemInfo
		rows.Scan(&item.ID, &item.Name)
		allItems = append(allItems, item)
	}
	rows.Close()

	log.Printf("开始精细化校准大盘，共需校准 %d 款腾讯源软件...", len(allItems))

	// 2. 将 ID 分批（每批 30 个）
	chunkSize := 30
	var chunks [][]string
	for i := 0; i < len(allItems); i += chunkSize {
		end := i + chunkSize
		if end > len(allItems) {
			end = len(allItems)
		}
		var chunkIDs []string
		for _, it := range allItems[i:end] {
			pureID := strings.TrimPrefix(it.ID, "qqsoft.")
			chunkIDs = append(chunkIDs, pureID)
		}
		chunks = append(chunks, chunkIDs)
	}

	log.Printf("分批完成，共 %d 批次，开启 8 个并发协程高速校准...", len(chunks))

	var successCount int64
	var updatedVersionCount int64
	var updatedLogoCount int64

	client := &http.Client{Timeout: 15 * time.Second}
	chunkChan := make(chan []string, len(chunks))
	for _, ch := range chunks {
		chunkChan <- ch
	}
	close(chunkChan)

	var wg sync.WaitGroup
	workers := 8

	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func(workerID int) {
			defer wg.Done()
			for chunk := range chunkChan {
				refined := fetchBatchDetail(client, chunk)
				if len(refined) == 0 {
					continue
				}

				// 批量写库
				tx, err := db.Begin()
				if err != nil {
					continue
				}

				stmtCatalog, _ := tx.Prepare(`
					UPDATE tool_sync_catalog 
					SET latest_version = CASE WHEN ? != '' THEN ? ELSE latest_version END,
					    icon_url = CASE WHEN ? != '' THEN ? ELSE icon_url END
					WHERE id = ?
				`)
				stmtSoftware, _ := tx.Prepare(`
					UPDATE tool_software 
					SET icon = CASE WHEN (icon = '' OR icon IS NULL) AND ? != '' THEN ? ELSE icon END
					WHERE name = (SELECT name FROM tool_sync_catalog WHERE id = ?)
				`)

				for _, s := range refined {
					catalogID := fmt.Sprintf("qqsoft.%d", s.SoftID)
					verName := strings.TrimSpace(s.VerName)
					logoURL := strings.TrimSpace(s.Logo48File)
					if logoURL != "" {
						if strings.HasPrefix(logoURL, "//") {
							logoURL = "https:" + logoURL
						} else if !strings.HasPrefix(logoURL, "http") {
							logoURL = "https://pc3.gtimg.com/" + strings.TrimPrefix(logoURL, "/")
						}
					}

					if stmtCatalog != nil {
						_, _ = stmtCatalog.Exec(verName, verName, logoURL, logoURL, catalogID)
					}
					if stmtSoftware != nil && logoURL != "" {
						_, _ = stmtSoftware.Exec(logoURL, logoURL, catalogID)
					}

					atomic.AddInt64(&successCount, 1)
					if verName != "" {
						atomic.AddInt64(&updatedVersionCount, 1)
					}
					if logoURL != "" {
						atomic.AddInt64(&updatedLogoCount, 1)
					}
				}

				if stmtCatalog != nil {
					stmtCatalog.Close()
				}
				if stmtSoftware != nil {
					stmtSoftware.Close()
				}
				_ = tx.Commit()
			}
		}(w)
	}

	wg.Wait()

	log.Printf("🎉 大盘全量精细化校准完成！总校准软件: %d 款, 升级四段版本: %d 款, 精准匹配官方Logo: %d 款",
		successCount, updatedVersionCount, updatedLogoCount)
}

func fetchBatchDetail(client *http.Client, ids []string) []struct {
	SoftID     int    `json:"soft_id"`
	SoftName   string `json:"soft_name"`
	VerName    string `json:"ver_name"`
	Logo48File string `json:"Logo48File"`
	FileSize   string `json:"file_size"`
	FileName   string `json:"file_name"`
	URL        string `json:"url"`
} {
	apiURL := "https://luban.m.qq.com/api/public/software-manager/softwareProxy"
	formData := url.Values{}
	formData.Set("cmdid", "3318")
	for _, id := range ids {
		formData.Add("jprxReq[req][soft_id_list][]", id)
	}

	for retry := 0; retry < 3; retry++ {
		req, err := http.NewRequest("POST", apiURL, strings.NewReader(formData.Encode()))
		if err != nil {
			return nil
		}
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded; charset=UTF-8")
		req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36")
		req.Header.Set("Referer", "https://pc.qq.com/")

		resp, err := client.Do(req)
		if err != nil {
			time.Sleep(time.Duration(retry+1) * 300 * time.Millisecond)
			continue
		}

		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()

		var result softwareProxyResp
		if err := json.Unmarshal(body, &result); err != nil {
			time.Sleep(time.Duration(retry+1) * 300 * time.Millisecond)
			continue
		}

		return result.Resp.SoftList
	}
	return nil
}

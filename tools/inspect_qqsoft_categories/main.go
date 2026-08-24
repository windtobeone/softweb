package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"time"
)

var QQSoftCategories = map[int]string{
	1:  "聊天",
	2:  "输入法",
	3:  "浏览器",
	4:  "下载",
	5:  "视频",
	6:  "音乐",
	7:  "图片",
	8:  "安全",
	9:  "解压刻录",
	10: "系统",
	11: "驱动",
	12: "办公",
	13: "编程",
	15: "剪辑",
	17: "网络",
	18: "桌面",
	99: "腾讯专区",
}

var client = &http.Client{Timeout: 10 * time.Second}
var qqJsonpRegex = regexp.MustCompile(`loadList\(([\s\S]*)\)`)

func main() {
	fmt.Println("=== 检查腾讯软件中心 17 个分类官方实际返回总数 ===")
	totalSum := 0

	for cid, cname := range QQSoftCategories {
		url := fmt.Sprintf("https://luban.m.qq.com/api/public/softReportApi/getSoftList?callback=loadList&c=%d&sort=0&offset=0&limit=1&noplugin=0", cid)
		req, _ := http.NewRequest("GET", url, nil)
		req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) Chrome/151.0.0.0 Safari/537.36")
		req.Header.Set("Referer", "https://pc.qq.com/")

		resp, err := client.Do(req)
		if err != nil {
			fmt.Printf("分类 [%2d %s]: 请求失败 %v\n", cid, cname, err)
			continue
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()

		matches := qqJsonpRegex.FindSubmatch(body)
		if len(matches) < 2 {
			fmt.Printf("分类 [%2d %s]: 未匹配到 JSONP, 响应: %s\n", cid, cname, string(body))
			continue
		}

		var data struct {
			Code  int `json:"code"`
			Total int `json:"total"`
		}
		if err := json.Unmarshal(matches[1], &data); err != nil {
			fmt.Printf("分类 [%2d %s]: JSON 解析失败 %v\n", cid, cname, err)
			continue
		}

		fmt.Printf("分类 [%2d %-6s]: 官方标记总数 = %4d 款\n", cid, cname, data.Total)
		totalSum += data.Total
		time.Sleep(200 * time.Millisecond)
	}

	fmt.Printf("\n>>> 17 个分类官方累计总数（未去重）: %d 款 <<<\n", totalSum)
}

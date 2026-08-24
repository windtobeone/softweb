package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
)

func main() {
	// 查询 13407 (WPS) 在 3318 接口返回的完整数据
	apiURL := "https://luban.m.qq.com/api/public/software-manager/softwareProxy"
	formData := url.Values{}
	formData.Set("cmdid", "3318")
	formData.Set("jprxReq[req][soft_id_list][]", "13407")

	req, _ := http.NewRequest("POST", apiURL, strings.NewReader(formData.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded; charset=UTF-8")
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) Chrome/151.0.0.0 Safari/537.36")
	req.Header.Set("Referer", "https://pc.qq.com/")

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		fmt.Println("Error:", err)
		return
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(resp.Body)
	var result map[string]interface{}
	json.Unmarshal(body, &result)
	pretty, _ := json.MarshalIndent(result, "", "  ")
	fmt.Println("=== softwareProxy (cmdid 3318) for WPS (13407) ===")
	fmt.Println(string(pretty))
}

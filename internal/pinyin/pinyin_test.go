package pinyin

import (
	"strings"
	"testing"
)

func TestGenerateIndex(t *testing.T) {
	cases := []struct {
		name         string
		mustContain  []string
		mustNotMatch []string
	}{
		{
			name:         "网易云音乐 (NetEase cloud music)",
			mustContain:  []string{"wyy", "wyyyy"},
			mustNotMatch: []string{"gwxzcl"},
		},
		{
			name:         "公文写作处理",
			mustContain:  []string{"gw"},
			mustNotMatch: []string{"wyy"}, // 严禁误匹配 wyy!
		},
		{
			name:         "小学语文伴侣",
			mustContain:  []string{"xxyw"},
			mustNotMatch: []string{"wyy"}, // 严禁误匹配 wyy!
		},
		{
			name:         "微信 Mac 版 (WeChat for Mac)",
			mustContain:  []string{"wx"},
			mustNotMatch: []string{"wyy"},
		},
		{
			name:         "企业微信 (WeChat Work)",
			mustContain:  []string{"qywx", "wx"},
			mustNotMatch: []string{"wyy"},
		},
		{
			name:         "腾讯会议",
			mustContain:  []string{"txhy"},
			mustNotMatch: []string{"wyy"},
		},
		{
			name:         "360安全浏览器",
			mustContain:  []string{"llq"},
			mustNotMatch: []string{"wyy"},
		},
	}

	for _, c := range cases {
		idx := GenerateIndex(c.name)
		for _, req := range c.mustContain {
			if !strings.Contains(idx, req) {
				t.Fatalf("GenerateIndex(%q) = %q, expected to contain %q", c.name, idx, req)
			}
		}
		for _, avoid := range c.mustNotMatch {
			if strings.Contains(idx, avoid) {
				t.Fatalf("GenerateIndex(%q) = %q, should NOT contain false-positive %q", c.name, idx, avoid)
			}
		}
	}
}

package pinyin

import (
	"strings"
	"testing"
)

func TestGenerateIndex(t *testing.T) {
	cases := []struct {
		name     string
		contains []string
	}{
		{"网易云音乐 (NetEase cloud music)", []string{"wyy", "wangyiyunyinyue"}},
		{"微信 Mac 版 (WeChat for Mac)", []string{"wx", "weixin"}},
		{"企业微信 (WeChat Work)", []string{"qywx", "wx"}},
		{"腾讯会议", []string{"txhy", "tengxunhuiyi"}},
		{"111安全浏览器", []string{"llq", "anquan"}},
	}

	for _, c := range cases {
		idx := GenerateIndex(c.name)
		for _, kw := range c.contains {
			if !strings.Contains(idx, kw) {
				t.Fatalf("GenerateIndex(%q) = %q, expected to contain %q", c.name, idx, kw)
			}
		}
	}
}

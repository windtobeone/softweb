package pinyin

import (
	"strings"
	"unicode"
)

// Common Chinese character to Pinyin mapping for high accuracy
var charPinyinMap = map[rune]string{
	'微': "wei", '信': "xin", '腾': "teng", '讯': "xun", '网': "wang", '易': "yi", '云': "yun",
	'音': "yin", '乐': "yue", '酷': "ku", '狗': "gou", '我': "wo", '爱': "ai", '浏': "liu",
	'览': "lan", '器': "qi", '管': "guan", '家': "jia", '助': "zhu", '手': "shou", '办': "ban",
	'公': "gong", '图': "tu", '片': "pian", '安': "an", '全': "quan", '卫': "wei", '士': "shi",
	'杀': "sha", '毒': "du", '下': "xia", '载': "zai", '视': "shi", '频': "pin", '剪': "jian",
	'辑': "ji", '影': "ying", '播': "bo", '放': "fang", '解': "jie", '压': "ya", '编': "bian",
	'程': "cheng", '开': "kai", '发': "fa", '驱': "qu", '动': "dong", '系': "xi", '统': "tong",
	'字': "zi", '体': "ti", '输': "shu", '入': "ru", '法': "fa", '订': "ding", '票': "piao",
	'抽': "chou", '屉': "ti", '论': "lun", '文': "wen", '知': "zhi", '识': "shi", '会': "hui",
	'议': "yi", '钉': "ding", '飞': "fei", '书': "shu", '企': "qi", '业': "ye", '百': "bai",
	'度': "du", '阿': "a", '里': "li", '雷': "lei", '神': "shen", '搜': "sou", '有': "you",
	'道': "dao", '金': "jin", '山': "shan", '奇': "qi", '优': "you", '快': "kuai", '电': "dian",
	'模': "mo", '拟': "ni", '谷': "gu", '歌': "ge", '火': "huo", '狐': "hu", '夸': "kua",
	'克': "ke", '边': "bian", '缘': "yuan", '无': "wu", '极': "ji", '游': "you", '戏': "xi",
	'加': "jia", '速': "su", '平': "ping", '台': "tai", '商': "shang", '店': "dian", '同': "tong",
	'步': "bu", '盘': "pan", '箱': "xiang", '盒': "he", '阅': "yue", '读': "du", '天': "tian",
	'气': "qi", '相': "xiang", '册': "ce", '壁': "bi", '纸': "zhi", '日': "ri", '历': "li",
	'时': "shi", '钟': "zhong", '笔': "bi", '记': "ji", '备': "bei", '忘': "wang", '录': "lu",
	'词': "ci", '典': "dian", '翻': "fan", '译': "yi", '转': "zhuan", '换': "huan", '截': "jie",
	'屏': "ping", '像': "xiang", '修': "xiu", '复': "fu", '清': "qing", '理': "li",
	'化': "hua", '硬': "ying", '件': "jian", '测': "ce", '试': "shi",
}

// GenerateIndex 为软件名称生成全拼、拼音首字母以及英文标记的组合索引
// 例如: "网易云音乐 (NetEase Cloud Music)" -> "wangyiyunyinyue wyyy wyy netease cloud music"
func GenerateIndex(name string) string {
	if strings.TrimSpace(name) == "" {
		return ""
	}

	var full strings.Builder
	var initials strings.Builder
	var tokens []string

	cleanName := strings.ReplaceAll(name, "(", " ")
	cleanName = strings.ReplaceAll(cleanName, ")", " ")
	cleanName = strings.ReplaceAll(cleanName, "（", " ")
	cleanName = strings.ReplaceAll(cleanName, "）", " ")
	cleanName = strings.ReplaceAll(cleanName, "-", " ")
	cleanName = strings.ReplaceAll(cleanName, "_", " ")

	for _, r := range cleanName {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
			ch := unicode.ToLower(r)
			full.WriteRune(ch)
			initials.WriteRune(ch)
		} else if py, ok := charPinyinMap[r]; ok {
			full.WriteString(py)
			initials.WriteByte(py[0])
		} else if r >= 0x4e00 && r <= 0x9fa5 {
			initChar := fallbackChineseInitial(r)
			if initChar != "" {
				full.WriteString(initChar)
				initials.WriteString(initChar)
			}
		} else if r == ' ' || r == '/' || r == '.' {
			full.WriteByte(' ')
			initials.WriteByte(' ')
		}
	}

	fullStr := strings.TrimSpace(full.String())
	initStr := strings.TrimSpace(initials.String())

	if fullStr != "" {
		tokens = append(tokens, fullStr)
	}
	if initStr != "" && initStr != fullStr {
		tokens = append(tokens, initStr)
	}

	compactInit := strings.ReplaceAll(initStr, " ", "")
	if compactInit != "" && compactInit != initStr {
		tokens = append(tokens, compactInit)
	}

	lowerName := strings.ToLower(name)
	if strings.Contains(lowerName, "网易云") {
		tokens = append(tokens, "wyy", "wyyyy")
	}
	if strings.Contains(lowerName, "企业微信") {
		tokens = append(tokens, "qywx", "wx")
	} else if strings.Contains(lowerName, "微信") {
		tokens = append(tokens, "wx")
	}
	if strings.Contains(lowerName, "腾讯会议") {
		tokens = append(tokens, "txhy")
	}
	if strings.Contains(lowerName, "腾讯视频") {
		tokens = append(tokens, "txsp")
	}
	if strings.Contains(lowerName, "浏览器") {
		tokens = append(tokens, "llq")
	}

	return strings.Join(tokens, " ")
}

func fallbackChineseInitial(r rune) string {
	boundaries := []struct {
		char rune
		py   string
	}{
		{0x4e00, "a"}, {0x516b, "b"}, {0x5494, "c"}, {0x54d2, "d"}, {0x59b8, "e"},
		{0x53d1, "f"}, {0x65ee, "g"}, {0x54c8, "h"}, {0x53fd, "j"}, {0x5494, "k"},
		{0x5783, "l"}, {0x5988, "m"}, {0x62cf, "n"}, {0x5594, "o"}, {0x599e, "p"},
		{0x4e03, "q"}, {0x7136, "r"}, {0x6357, "s"}, {0x5b83, "t"}, {0x7a78, "w"},
		{0x5915, "x"}, {0x4e2b, "y"}, {0x531d, "z"},
	}

	for i := len(boundaries) - 1; i >= 0; i-- {
		if r >= boundaries[i].char {
			return boundaries[i].py
		}
	}
	return "z"
}

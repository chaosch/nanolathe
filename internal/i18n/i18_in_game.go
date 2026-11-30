package i18n

import (
	"unicode"
)

func HasCJK(s string) bool {
	for _, r := range s {
		switch {
		case unicode.Is(unicode.Han, r):
			return true
		case r >= 0x3000 && r <= 0x303F: // CJK 符号和标点
			return true
		case r >= 0x3040 && r <= 0x309F: // 平假名
			return true
		case r >= 0x30A0 && r <= 0x30FF: // 片假名
			return true
		case r >= 0xAC00 && r <= 0xD7AF: // 韩文音节
			return true
		case r >= 0x1100 && r <= 0x11FF: // 韩文字母
			return true
		case r >= 0xFF00 && r <= 0xFFEF: // 全角字符
			return true
		case r >= 0x2E80 && r <= 0x2EFF: // CJK 部首补充
			return true
		case r >= 0x31C0 && r <= 0x31EF: // CJK 笔画
			return true
		case r >= 0xFE10 && r <= 0xFE1F: // 竖排标点
			return true
		case r >= 0xFE30 && r <= 0xFE4F: // CJK 兼容形式
			return true
		case r >= 0x2F800 && r <= 0x2FA1F: // CJK 兼容表意补充
			return true
		}
	}
	return false
}

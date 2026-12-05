package main

import (
	"regexp"
	"strconv"
	"time"
)

// 文件名日期解析：兼容多种常见格式。
var filenameDatePatterns = []*regexp.Regexp{
	// 2024年03月15日 / 2024年3月5日
	regexp.MustCompile(`(\d{4})年(\d{1,2})月(\d{1,2})日?`),
	// 2024-03-15 / 2024.03.15 / 2024_03_15 / 2024/03/15
	regexp.MustCompile(`(\d{4})[-_./](\d{1,2})[-_./](\d{1,2})`),
	// 20240315（8 位紧凑数字，前后不能是数字）
	regexp.MustCompile(`(?:^|[^0-9])(\d{4})(0[1-9]|1[0-2])(0[1-9]|[12]\d|3[01])(?:[^0-9]|$)`),
}

// parseFilenameDate 从文件名解析日期；解析不出返回 nil。
// 支持：IMG_20240315_1000.jpg、2024-03-15.jpg、photo-2024.03.15.jpg、2024年03月15日.jpg 等。
func parseFilenameDate(name string) *time.Time {
	// 去掉扩展名，避免扩展名数字干扰
	base := name
	if i := lastDot(base); i > 0 {
		base = base[:i]
	}
	for _, re := range filenameDatePatterns {
		m := re.FindStringSubmatch(base)
		if m == nil {
			continue
		}
		year, err := strconv.Atoi(m[1])
		if err != nil || year < 1000 || year > 9999 {
			continue
		}
		// 8 位紧凑格式需额外校验年份范围（minValidYear），避免把 1980 年代前的
		// 编号（如 19850101）当成有效拍摄日期。
		if re == filenameDatePatterns[2] && year < minValidYear {
			continue
		}
		month, err := strconv.Atoi(m[2])
		if err != nil || month < 1 || month > 12 {
			continue
		}
		day, err := strconv.Atoi(m[3])
		if err != nil || day < 1 || day > 31 {
			continue
		}
		dt := time.Date(year, time.Month(month), day, 0, 0, 0, 0, time.Local)
		if dt.Year() != year || dt.Month() != time.Month(month) || dt.Day() != day {
			continue // 如 2月30日 这类非法日期
		}
		return &dt
	}
	return nil
}

func lastDot(s string) int {
	for i := len(s) - 1; i >= 0; i-- {
		if s[i] == '.' {
			return i
		}
	}
	return -1
}

package main

import (
	"path/filepath"
	"testing"
	"time"
)

func TestFormatDateDirTokens(t *testing.T) {
	d := time.Date(2026, 10, 5, 13, 0, 0, 0, time.Local)
	cases := []struct{ pattern, want string }{
		{"{yyyy}-{mm}", "2026-10"},
		{"{yyyy}/{mm}/{dd}", "2026/10/05"},
		{"{yyyy}年{mm}月", "2026年10月"},
		{"{yyyy}年{m}月{d}日", "2026年10月5日"},
		{"{yy}", "26"},
		{"{YYYY}-{MM}", "2026-10"},   // 占位符大小写不敏感
		{"照片-{yyyy}", "照片-2026"},     // 固定文字不受影响
		{"{yyyy}-{mm}", "2026-10"},   // 同名占位符重复出现
		{"{周}", "{周}"},               // 未识别的占位符原样保留
		{"", "2026-10"},              // 空 = 默认年-月
		{"   ", "2026-10"},           // 全空白同理
		{"2026-01", "2026-10"},       // 旧版设置值按年-月归一化
		{"2026/01/15", "2026/10/05"}, // 旧版 年/月/日 归一化
	}
	for _, c := range cases {
		if got := formatDateDir(d, c.pattern); got != c.want {
			t.Errorf("formatDateDir(%q) = %q, want %q", c.pattern, got, c.want)
		}
	}
}

// 自定义格式不能把照片写出目标目录：绝对路径、上跳、".." 都要被吃掉。
func TestDateDirSegmentsSanitize(t *testing.T) {
	cases := []struct {
		in   string
		want []string
	}{
		{"2026/10", []string{"2026", "10"}},
		{"2026\\10", []string{"2026", "10"}},
		{"//2026//10//", []string{"2026", "10"}},
		{"../2026", []string{"2026"}},
		{"2026/./10", []string{"2026", "10"}},
		{"C:/2026", []string{"C-", "2026"}}, // 冒号是 Windows 非法字符
		{"2026:10", []string{"2026-10"}},
		{"10月.", []string{"10月"}}, // 目录名不能以点结尾
		{"", nil},
	}
	for _, c := range cases {
		got := dateDirSegments(c.in)
		if len(got) != len(c.want) {
			t.Fatalf("dateDirSegments(%q) = %v, want %v", c.in, got, c.want)
		}
		for i := range got {
			if got[i] != c.want[i] {
				t.Fatalf("dateDirSegments(%q) = %v, want %v", c.in, got, c.want)
			}
		}
	}
}

func TestBuildTargetCustomDateFmt(t *testing.T) {
	dt := time.Date(2026, 10, 5, 9, 0, 0, 0, time.Local)
	p := PhotoItem{Path: `C:\src\a.jpg`, ResolvedDate: dt, DateSource: "EXIF"}

	cases := []struct {
		fmt    string
		byType bool
		want   string
	}{
		{"{yyyy}-{mm}", false, filepath.Join("dest", "2026-10", "a.jpg")},
		{"{yyyy}/{mm}/{dd}", false, filepath.Join("dest", "2026", "10", "05", "a.jpg")},
		{"{yyyy}年{mm}月", true, filepath.Join("dest", "2026年10月", "jpg", "a.jpg")},
		{"2026-01", false, filepath.Join("dest", "2026-10", "a.jpg")}, // 旧版设置值
	}
	for _, c := range cases {
		if got := BuildTarget(p, "dest", c.fmt, c.byType); got != c.want {
			t.Errorf("BuildTarget(%q, byType=%t) = %q, want %q", c.fmt, c.byType, got, c.want)
		}
	}
}

// 格式整段非法时退回默认年-月，不能把所有照片平铺在目标根目录。
func TestBuildTargetFallsBackWhenFmtEmpty(t *testing.T) {
	dt := time.Date(2026, 10, 5, 9, 0, 0, 0, time.Local)
	p := PhotoItem{Path: "a.jpg", ResolvedDate: dt, DateSource: "EXIF"}
	if got := BuildTarget(p, "dest", "../..", false); got != filepath.Join("dest", "2026-10", "a.jpg") {
		t.Errorf("非法格式目标 = %q，应退回 2026-10", got)
	}
}

// 重复照片与无日期照片的固定去向不受自定义格式影响。
func TestBuildTargetSpecialDirsIgnoreFmt(t *testing.T) {
	dt := time.Date(2026, 10, 5, 9, 0, 0, 0, time.Local)
	dup := PhotoItem{Path: "dup.jpg", ResolvedDate: dt, DateSource: "EXIF", IsDuplicate: true}
	if got := BuildTarget(dup, "dest", "{yyyy}/{mm}", false); got != filepath.Join("dest", duplicateDir, "dup.jpg") {
		t.Errorf("重复照片目标 = %q", got)
	}
	noDate := PhotoItem{Path: "x.jpg", DateSource: "无"}
	if got := BuildTarget(noDate, "dest", "{yyyy}/{mm}", false); got != filepath.Join("dest", noDateDir, "x.jpg") {
		t.Errorf("无日期照片目标 = %q", got)
	}
}

func TestPreviewDateFmt(t *testing.T) {
	if got := previewDateFmt("{yyyy}/{mm}", "2024-03-15"); got != "2024/03" {
		t.Errorf("previewDateFmt = %q, want 2024/03", got)
	}
	// 日期非法时用今天，不能返回空串把界面变成"格式无效"。
	if got := previewDateFmt("{yyyy}", "not-a-date"); got == "" {
		t.Error("非法日期时应回退到今天")
	}
	// 与 BuildTarget 同样回退：整段非法时显示默认年月。
	if got := previewDateFmt("///", "2024-03-15"); got != "2024-03" {
		t.Errorf("previewDateFmt 非法格式 = %q, want 2024-03", got)
	}
}

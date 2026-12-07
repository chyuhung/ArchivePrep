package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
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
		{"10月.", []string{"10月"}},   // 目录名不能以点结尾
		{"con", []string{"con_"}},   // Windows 保留设备名
		{"NUL", []string{"NUL_"}},   // 保留名不区分大小写
		{"COM1", []string{"COM1_"}}, // 保留名加后缀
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

// 扩展占位符：季度、ISO 周、月份英文、星期、时分秒。
// 基准日期 2026-12-07 是周一、第 4 季度。
func TestFormatDateDirExtendedTokens(t *testing.T) {
	d := time.Date(2026, 12, 7, 14, 5, 9, 0, time.Local)
	_, isoWeek := d.ISOWeek()
	week2 := fmt.Sprintf("%02d", isoWeek)

	cases := []struct{ pattern, want string }{
		{"{yyyy}-{mm}", "2026-12"}, // 默认模板
		{"{q}", "4"},
		{"{qq}", "Q4"},
		{"{ww}", week2},
		{"{w}", strconv.Itoa(isoWeek)},
		{"{mon}", "Dec"},
		{"{month}", "December"},
		{"{weekday}", "周一"},
		{"{hh}:{nn}:{ss}", "14:05:09"},
		{"{yyyy}-W{ww}", "2026-W" + week2},
		{"{yyyy}年{mm}月{dd}日 {weekday}", "2026年12月07日 周一"},
		{"照片-{yyyy}-{mm}", "照片-2026-12"}, // 固定文字原样保留
		{"{mmm}", "{mmm}"},               // 未知占位符保留，交给界面提示
		{"{MM}", "12"},                   // 大小写不敏感
	}
	for _, c := range cases {
		if got := formatDateDir(d, c.pattern); got != c.want {
			t.Errorf("formatDateDir(%q) = %q, want %q", c.pattern, got, c.want)
		}
	}
}

// 自定义模板同样要产出合法目录名：超长截断、保留名加后缀、结尾空格点清除。
func TestDateDirSegmentsEnforceWindowsRules(t *testing.T) {
	long := strings.Repeat("照", 200)
	segs := dateDirSegments(long)
	if len(segs) != 1 {
		t.Fatalf("超长段应保留为一段，实际 %d 段", len(segs))
	}
	if n := utf8.RuneCountInString(segs[0]); n != maxDirSegmentRunes {
		t.Errorf("超长段截断到 %d 个字符，期望 %d", n, maxDirSegmentRunes)
	}

	cases := []struct{ in, want string }{
		{"CON.txt", "CON.txt_"}, // 带扩展名的保留名同样非法
		{"2026. ", "2026"},      // 结尾的空格与点要去掉
		{" .. ", ""},            // 只剩点，整段丢弃
	}
	for _, c := range cases {
		got := dateDirSegments(c.in)
		if c.want == "" {
			if len(got) != 0 {
				t.Errorf("dateDirSegments(%q) = %v, want 空", c.in, got)
			}
			continue
		}
		if len(got) != 1 || got[0] != c.want {
			t.Errorf("dateDirSegments(%q) = %v, want [%s]", c.in, got, c.want)
		}
	}
}

// changed 只表示"名字被改写过"，供界面提示非法字符，不应把正常模板标成有问题。
func TestSplitDateDirSegmentsChangeFlag(t *testing.T) {
	cases := []struct {
		in   string
		want bool
	}{
		{"2026-12", false},
		{"2026/12", false},
		{"2026:12", true}, // 冒号被换成短横
		{"CON", true},     // 保留名被加后缀
		{"../2026", false},
	}
	for _, c := range cases {
		if _, changed := splitDateDirSegments(c.in); changed != c.want {
			t.Errorf("splitDateDirSegments(%q) changed = %t, want %t", c.in, changed, c.want)
		}
	}
}

// inspectDateFmt 是界面预览的唯一数据源，落盘路径必须与它一致。
func TestInspectDateFmt(t *testing.T) {
	const day = "2026-12-07"

	def := inspectDateFmt("", day)
	if def.Dir != "2026-12" || def.Fallback || def.Empty || def.Sanitized || len(def.Unknown) != 0 {
		t.Errorf("默认模板 = %+v，期望 2026-12 且无任何告警", def)
	}

	bad := inspectDateFmt("{yyyy}-{mmm}", day)
	if len(bad.Unknown) != 1 || bad.Unknown[0] != "{mmm}" {
		t.Errorf("未知占位符 = %v，期望 [{mmm}]", bad.Unknown)
	}

	fb := inspectDateFmt("///", day)
	if !fb.Fallback || fb.Dir != "2026-12" {
		t.Errorf("非法模板 = %+v，应回退 2026-12 并标记 fallback", fb)
	}

	flat := inspectDateFmt("照片", day)
	if !flat.Empty || flat.Dir != "照片" {
		t.Errorf("无占位符模板 = %+v，应标记 empty 且目录为「照片」", flat)
	}

	san := inspectDateFmt("{yyyy}:{mm}", day)
	if !san.Sanitized || san.Dir != "2026-12" {
		t.Errorf("含非法字符模板 = %+v，应标记 sanitized 且目录为 2026-12", san)
	}
}

// 界面靠 JSON.parse 读体检结果，字段名必须与前端约定一致。
func TestInspectDateFmtJSONShape(t *testing.T) {
	b, err := json.Marshal(inspectDateFmt("{yyyy}/{mm}", "2026-12-07"))
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatalf("JSON 不合法: %v (%s)", err, b)
	}
	if m["dir"] != "2026/12" {
		t.Errorf("dir = %v, want 2026/12", m["dir"])
	}
	for _, k := range []string{"segments", "unknown", "fallback", "empty", "sanitized"} {
		if _, ok := m[k]; !ok {
			t.Errorf("缺少字段 %q: %s", k, b)
		}
	}
}

// 复制模式下归档副本必须保留原文件的时间：否则以后重新扫描归档目录时，
// 这批照片会被当成“今天创建”的新文件，日期全错。
func TestCopyFilePreservesTimes(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "a.jpg")
	if err := os.WriteFile(src, []byte("hello"), 0644); err != nil {
		t.Fatal(err)
	}
	old := time.Date(2019, 5, 6, 7, 8, 9, 0, time.Local)
	if err := os.Chtimes(src, old, old); err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(dir, "b.jpg")
	if err := copyFile(src, dst); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(dst)
	if err != nil {
		t.Fatal(err)
	}
	if d := fi.ModTime().Sub(old); d > 2*time.Second || d < -2*time.Second {
		t.Fatalf("目标修改时间 = %v, 期望接近 %v", fi.ModTime(), old)
	}
	data, err := os.ReadFile(dst)
	if err != nil || string(data) != "hello" {
		t.Fatalf("复制内容不正确: %q, %v", data, err)
	}
}

// 取消整理：只在文件之间检查取消标志，已处理的保留、未处理的原样不动。
func TestExecuteMovesWithCancelStopsEarly(t *testing.T) {
	srcDir := t.TempDir()
	dstDir := t.TempDir()
	plan := make([]MoveResult, 0, 5)
	for i := 0; i < 5; i++ {
		name := "p" + strconv.Itoa(i) + ".jpg"
		src := filepath.Join(srcDir, name)
		if err := os.WriteFile(src, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		plan = append(plan, MoveResult{Item: PhotoItem{Path: src}, Target: filepath.Join(dstDir, name)})
	}

	done := 0
	results, failures, stopped := ExecuteMovesWithCancel(plan, false, func(d, total int) {
		done = d
	}, func() bool { return done >= 2 })

	if !stopped {
		t.Fatal("应在处理完 2 个后停下，stopped 却为 false")
	}
	if len(results) != 2 || len(failures) != 0 {
		t.Fatalf("结果 = %d 成功 / %d 失败，期望 2 / 0", len(results), len(failures))
	}
	if done != 2 {
		t.Fatalf("进度回调停在 %d，期望 2", done)
	}
	// 未处理的 3 个必须还在源目录，否则“取消”等于丢文件。
	for i := 2; i < 5; i++ {
		if _, err := os.Stat(plan[i].Item.Path); err != nil {
			t.Fatalf("未处理的文件不该消失：%s: %v", plan[i].Item.Path, err)
		}
		if _, err := os.Stat(plan[i].Target); err == nil {
			t.Fatalf("未处理的文件不该出现在目标目录：%s", plan[i].Target)
		}
	}
}

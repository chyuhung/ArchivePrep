package main

import (
	"image"
	"image/color"
	"image/jpeg"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func appendU16(b []byte, v uint16) []byte { return append(b, byte(v), byte(v>>8)) }
func appendU32(b []byte, v uint32) []byte {
	return append(b, byte(v), byte(v>>8), byte(v>>16), byte(v>>24))
}

// writeExifJPEG 写入带指定 EXIF 日期的 JPEG（EXIF 解析只依赖文件头）。
func writeExifJPEG(t *testing.T, path, date string) {
	t.Helper()
	exif := makeExifTIFFWithDate(date)
	payload := append([]byte("Exif\x00\x00"), exif...)
	buf := make([]byte, 0, 512)
	buf = append(buf, 0xFF, 0xD8) // SOI
	// JPEG 段长度包含长度字段自身的 2 字节。
	segLen := len(payload) + 2
	buf = append(buf, 0xFF, 0xE1, byte(segLen>>8), byte(segLen))
	buf = append(buf, payload...)
	buf = append(buf, 0xFF, 0xD9) // EOI
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, buf, 0o644); err != nil {
		t.Fatal(err)
	}
}

// writeExifJPEGWithAPP0 写入 APP0(JFIF) 在前的 JPEG，验证 EXIF 段扫描不依赖固定位置。
func writeExifJPEGWithAPP0(t *testing.T, path, date string) {
	t.Helper()
	payload := append([]byte("Exif\x00\x00"), makeExifTIFFWithDate(date)...)
	segLen := len(payload) + 2 // JPEG 段长度包含长度字段自身
	app0 := []byte{0xFF, 0xE0, 0x00, 0x10, 'J', 'F', 'I', 'F', 0x00, 0x01, 0x01, 0x00, 0x00, 0x01, 0x00, 0x01, 0x00, 0x00}
	buf := []byte{0xFF, 0xD8}
	buf = append(buf, app0...)
	buf = append(buf, 0xFF, 0xE1, byte(segLen>>8), byte(segLen))
	buf = append(buf, payload...)
	buf = append(buf, 0xFF, 0xD9)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, buf, 0o644); err != nil {
		t.Fatal(err)
	}
}

// makeExifTIFFWithDate 构造带指定日期的 TIFF。
func makeExifTIFFWithDate(date string) []byte {
	tiff := make([]byte, 0, 64)
	tiff = append(tiff, 'I', 'I', 0x2A, 0x00)
	tiff = appendU32(tiff, 8)
	tiff = appendU16(tiff, 1)
	tiff = appendU16(tiff, 0x8769)
	tiff = appendU16(tiff, 4)
	tiff = appendU32(tiff, 1)
	tiff = appendU32(tiff, 26)
	tiff = appendU32(tiff, 0)
	tiff = appendU16(tiff, 1)
	tiff = appendU16(tiff, 0x9003)
	tiff = appendU16(tiff, 2)
	str := date + "\x00"
	tiff = appendU32(tiff, uint32(len(str)))
	tiff = appendU32(tiff, 44)
	tiff = appendU32(tiff, 0)
	tiff = append(tiff, []byte(str)...)
	return tiff
}

func writePlainJPEG(t *testing.T, path string, rgb [3]byte) {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 60, 40))
	for y := 0; y < 40; y++ {
		for x := 0; x < 60; x++ {
			img.Set(x, y, color.RGBA{R: rgb[0], G: rgb[1], B: rgb[2], A: 255})
		}
	}
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := jpeg.Encode(f, img, nil); err != nil {
		t.Fatal(err)
	}
}

func TestScanDedupeOrganizeReport(t *testing.T) {
	base := t.TempDir()
	src := filepath.Join(base, "src")
	dest := filepath.Join(base, "dest")
	os.MkdirAll(src, 0o755)

	writeExifJPEG(t, filepath.Join(src, "a.jpg"), "2024:03:15 10:00:00")
	writePlainJPEG(t, filepath.Join(src, "b.jpg"), [3]byte{255, 0, 0})
	writeExifJPEG(t, filepath.Join(src, "dup.jpg"), "2024:03:15 10:00:00") // 与 a.jpg 内容一致
	writeExifJPEG(t, filepath.Join(src, "old.jpg"), "1970:01:01 00:00:00") // 无效 EXIF
	writePlainJPEG(t, filepath.Join(src, "IMG_20240315_1000.jpg"), [3]byte{0, 0, 255})
	os.WriteFile(filepath.Join(src, "notes.txt"), []byte("ignore"), 0o644)

	// 1) 扫描 + 日期解析策略
	items, err := ScanFolder(src, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 5 {
		t.Fatalf("扫描到 %d 张，期望 5", len(items))
	}
	byName := map[string]PhotoItem{}
	for _, it := range items {
		byName[filepath.Base(it.Path)] = it
	}
	if byName["a.jpg"].DateSource != "EXIF" {
		t.Errorf("a.jpg 来源 = %s，期望 EXIF", byName["a.jpg"].DateSource)
	}
	if byName["a.jpg"].ResolvedDate.Format("2006-01-02") != "2024-03-15" {
		t.Errorf("a.jpg 日期 = %v", byName["a.jpg"].ResolvedDate)
	}
	// b.jpg 无 EXIF：创建/修改时间为现在（2026），取最早
	if byName["b.jpg"].DateSource != "创建时间" && byName["b.jpg"].DateSource != "修改时间" {
		t.Errorf("b.jpg 来源 = %s，期望 创建时间/修改时间", byName["b.jpg"].DateSource)
	}
	if byName["b.jpg"].ResolvedDate.IsZero() || byName["b.jpg"].ResolvedDate.Year() < minValidYear {
		t.Errorf("b.jpg 日期无效：%v", byName["b.jpg"].ResolvedDate)
	}
	// old.jpg：EXIF 1970 无效，回退创建/修改时间
	if byName["old.jpg"].ResolvedDate.Year() < minValidYear {
		t.Errorf("old.jpg 应过滤 1970 无效日期，实际 %v", byName["old.jpg"].ResolvedDate)
	}
	if byName["old.jpg"].DateSource == "EXIF" {
		t.Error("old.jpg 不应使用 EXIF 1970 日期")
	}
	// 文件名日期：2024 早于创建/修改时间(2026)
	if byName["IMG_20240315_1000.jpg"].DateSource != "文件名" {
		t.Errorf("文件名照片来源 = %s，期望 文件名", byName["IMG_20240315_1000.jpg"].DateSource)
	}
	if byName["IMG_20240315_1000.jpg"].ResolvedDate.Format("2006-01-02") != "2024-03-15" {
		t.Errorf("文件名日期解析错误：%v", byName["IMG_20240315_1000.jpg"].ResolvedDate)
	}

	// 2) 去重
	groups := ComputeHashes(items, nil)
	if groups != 1 {
		t.Fatalf("重复组数 = %d，期望 1", groups)
	}
	dupCount := 0
	for _, it := range items {
		if it.IsDuplicate {
			dupCount++
		}
	}
	if dupCount != 1 {
		t.Fatalf("重复照片 %d 张，期望 1", dupCount)
	}

	// 3) 整理计划与执行
	plan := PlanMoves(items, dest, "2026-01", false)
	targets := map[string]string{}
	for _, r := range plan {
		targets[filepath.Base(r.Item.Path)] = r.Target
	}
	if filepath.Dir(targets["a.jpg"]) != filepath.Join(dest, "2024-03") {
		t.Errorf("a.jpg 目标 = %s（应为 2024-03 年月目录）", targets["a.jpg"])
	}
	if filepath.Dir(targets["dup.jpg"]) != filepath.Join(dest, "重复照片") {
		t.Errorf("dup.jpg 目标 = %s", targets["dup.jpg"])
	}
	if filepath.Dir(targets["IMG_20240315_1000.jpg"]) != filepath.Join(dest, "2024-03") {
		t.Errorf("文件名日期照片目标 = %s", targets["IMG_20240315_1000.jpg"])
	}

	results := ExecuteMoves(plan, false, nil)
	if len(results) != 5 {
		t.Fatalf("整理 %d 张，期望 5", len(results))
	}
	if _, err := os.Stat(filepath.Join(dest, "2024-03", "a.jpg")); err != nil {
		t.Error("a.jpg 未归档到 2024-03")
	}
	if _, err := os.Stat(filepath.Join(dest, "重复照片", "dup.jpg")); err != nil {
		t.Error("dup.jpg 未移入重复照片")
	}
	if _, err := os.Stat(filepath.Join(src, "a.jpg")); err == nil {
		t.Error("a.jpg 仍留在源文件夹（应为移动）")
	}

	// 4) 同名冲突自动加序号
	os.MkdirAll(filepath.Join(dest, "2024-01"), 0o755)
	os.WriteFile(filepath.Join(dest, "2024-01", "a.jpg"), []byte("old"), 0o644)
	if UniqueTarget(filepath.Join(dest, "2024-01", "a.jpg")) == filepath.Join(dest, "2024-01", "a.jpg") {
		t.Error("重名文件应生成带序号的名称")
	}

	// 5) 报告（含待修复日期与来源统计）
	reportPath := filepath.Join(dest, "report.xlsx")
	if err := WriteReport(results, GroupDuplicates(items), 5, reportPath); err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Stat(reportPath); err != nil || fi.Size() == 0 {
		t.Error("报告未生成")
	}
}

func TestResolveDateNoValid(t *testing.T) {
	// 全部候选无效（1970 EXIF + 零值创建/修改 + 无文件名日期）→ 待修复
	p := PhotoItem{
		Path:     "x.jpg",
		ExifDate: mustParse("1970:01:01 00:00:00"),
	}
	p.resolveDate()
	if !p.IsNoDate() {
		t.Error("全无效日期应标记为无日期")
	}
	target := BuildTarget(p, "dest", "2026-01", false)
	if filepath.Dir(target) != filepath.Join("dest", "待修复日期") {
		t.Errorf("无日期照片目标 = %s", target)
	}
}

func mustParse(s string) *time.Time {
	dt, err := time.Parse("2006:01:02 15:04:05", s)
	if err != nil {
		panic(err)
	}
	return &dt
}

func TestFilenameDateFormats(t *testing.T) {
	cases := []struct {
		name string
		want string // "YYYY-MM-DD"，空表示解析失败
	}{
		{"IMG_20240315_1000.jpg", "2024-03-15"},
		{"2024-03-15.jpg", "2024-03-15"},
		{"photo-2024.03.15.jpg", "2024-03-15"},
		{"2024_03_15.png", "2024-03-15"},
		{"2024/03/15.jpg", "2024-03-15"},
		{"2024年03月15日.jpg", "2024-03-15"},
		{"2024年3月5日.jpg", "2024-03-05"},
		{"IMG_20240315.jpg", "2024-03-15"},
		{"19950315.jpg", "1995-03-15"}, // 1990-1999 年的 8 位紧凑日期
		{"photo.jpg", ""},
		{"IMG_20241399.jpg", ""}, // 非法日期
		{"IMG_20240230.jpg", ""}, // 2月30日
	}
	for _, c := range cases {
		got := parseFilenameDate(c.name)
		if c.want == "" {
			if got != nil {
				t.Errorf("%s: 不应解析出日期，实际 %v", c.name, got)
			}
			continue
		}
		if got == nil || got.Format("2006-01-02") != c.want {
			t.Errorf("%s: 得到 %v，期望 %s", c.name, got, c.want)
		}
	}
}

// EXIF APP1 前有 APP0/JFIF 时仍应读到拍摄时间。
func TestExifDateTimeWithAPP0Prefix(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "photo.jpg")
	writeExifJPEGWithAPP0(t, p, "2024:05:06 07:08:09")
	dt, ok := exifDateTime(p)
	if !ok {
		t.Fatal("应解析出 EXIF 时间")
	}
	if got := dt.Format("2006-01-02 15:04:05"); got != "2024-05-06 07:08:09" {
		t.Fatalf("EXIF 时间 = %s", got)
	}
}

// 递归扫描也必须按归档日期排序，而不是按文件路径顺序。
func TestScanFolderRecursiveSortedByDate(t *testing.T) {
	base := t.TempDir()
	// 路径顺序 a/zz.jpg < b/aa.jpg，但日期顺序相反。
	writeExifJPEG(t, filepath.Join(base, "a", "zz.jpg"), "2025:01:01 00:00:00")
	writeExifJPEG(t, filepath.Join(base, "b", "aa.jpg"), "2023:01:01 00:00:00")
	items, err := ScanFolder(base, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 2 {
		t.Fatalf("扫描到 %d 张，期望 2", len(items))
	}
	if items[0].ResolvedDate.Year() != 2023 || items[1].ResolvedDate.Year() != 2025 {
		t.Fatalf("排序错误: %v / %v", items[0].ResolvedDate, items[1].ResolvedDate)
	}
}

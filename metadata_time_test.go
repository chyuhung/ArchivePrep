package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// 拍摄时间解析：JPEG 的 EXIF DateTimeOriginal 应该被读出来。
func TestShootTimeOfReadsExifOriginal(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "shot.jpg")
	writeExifJPEG(t, src, "2024:03:15 10:00:00")

	got, ok := shootTimeOf(src, kindImage)
	if !ok {
		t.Fatal("应能解析出拍摄时间")
	}
	want := time.Date(2024, 3, 15, 10, 0, 0, 0, time.Local)
	if !got.Equal(want) {
		t.Fatalf("拍摄时间 = %v, want %v", got, want)
	}
}

// 没有 EXIF 的文件不应该硬编一个时间出来。
func TestShootTimeOfMissingExif(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "plain.jpg")
	if err := os.WriteFile(src, []byte{0xFF, 0xD8, 0xFF, 0xD9}, 0o644); err != nil {
		t.Fatal(err)
	}
	if got, ok := shootTimeOf(src, kindImage); ok {
		t.Fatalf("无 EXIF 不该返回时间，实际 %v", got)
	}
}

// 时间判定策略：
//   - 源文件时间比拍摄时间晚 24h 以上 → 用拍摄时间（拷贝来的照片）；
//   - 相差在 24h 内 → 保留源时间（就是拍摄时间，别动）；
//   - 两项策略都关 → 输出保持自己的创建时刻。
func TestCopyMetadataTimePolicy(t *testing.T) {
	shoot := time.Date(2024, 3, 15, 10, 0, 0, 0, time.Local)
	copied := time.Date(2025, 6, 1, 8, 30, 0, 0, time.Local) // 典型“拷贝时间”
	near := shoot.Add(2 * time.Hour)                         // 与拍摄时间同一天

	cases := []struct {
		name        string
		srcTime     time.Time
		cfg         Config
		wantModify  time.Time
		wantExif    bool
		wantNowTime bool // 不写时间：输出应保留自己的创建时刻
	}{
		{
			name:       "源时间明显更晚则按拍摄时间校正",
			srcTime:    copied,
			cfg:        Config{KeepShootInfo: true, KeepFileTimes: true, UseShootTime: true},
			wantModify: shoot,
			wantExif:   true,
		},
		{
			name:       "源时间接近拍摄时间则原样保留",
			srcTime:    near,
			cfg:        Config{KeepShootInfo: true, KeepFileTimes: true, UseShootTime: true},
			wantModify: near,
			wantExif:   true,
		},
		{
			name:        "不保留时间也不校准时保持输出自身时间",
			srcTime:     copied,
			cfg:         Config{KeepShootInfo: false, KeepFileTimes: false, UseShootTime: false},
			wantExif:    false,
			wantNowTime: true,
		},
		{
			name:       "只保留文件时间时不改拍摄信息",
			srcTime:    copied,
			cfg:        Config{KeepShootInfo: false, KeepFileTimes: true},
			wantModify: copied,
			wantExif:   false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			src := filepath.Join(dir, "src.jpg")
			writeExifJPEG(t, src, "2024:03:15 10:00:00")
			// 用真实照片的形态：创建/修改/访问三者一致（os.Chtimes 改不了创建时间）。
			stamp := fileTimes{Create: tc.srcTime, Access: tc.srcTime, Modify: tc.srcTime}
			if err := writeFileTimes(src, stamp); err != nil {
				t.Fatal(err)
			}
			dst := filepath.Join(dir, "out.jpg")
			// 输出按真实链路的样子准备：刚编码出来的 JPEG，没有 EXIF。
			if err := os.WriteFile(dst, []byte{0xFF, 0xD8, 0xFF, 0xD9}, 0o644); err != nil {
				t.Fatal(err)
			}
			before := time.Now().Add(-time.Minute)

			if err := copyMetadata(src, dst, kindImage, tc.cfg); err != nil {
				t.Fatal(err)
			}

			data, err := os.ReadFile(dst)
			if err != nil {
				t.Fatal(err)
			}
			hasExif := len(jpegExifSegment(data)) > 0
			if hasExif != tc.wantExif {
				t.Fatalf("EXIF 存在 = %v, want %v", hasExif, tc.wantExif)
			}
			if tc.wantExif {
				got, ok := shootTimeOf(dst, kindImage)
				if !ok || !got.Equal(shoot) {
					t.Fatalf("输出的拍摄时间 = %v (ok=%v), want %v", got, ok, shoot)
				}
			}

			ft, err := readFileTimes(dst)
			if err != nil {
				t.Fatal(err)
			}
			if tc.wantNowTime {
				if ft.Modify.Before(before) {
					t.Fatalf("输出时间被改成了 %v，应保持自身创建时刻", ft.Modify)
				}
				return
			}
			if !sameSecond(ft.Modify, tc.wantModify) {
				t.Fatalf("修改时间 = %v, want %v", ft.Modify, tc.wantModify)
			}
			// 创建时间必须一起保留：“始终保留真实拍摄时间和创建时间”。
			wantCreate := tc.wantModify
			if !sameSecond(ft.Create, wantCreate) {
				t.Fatalf("创建时间 = %v, want %v", ft.Create, wantCreate)
			}
		})
	}
}

func sameSecond(a, b time.Time) bool {
	d := a.Sub(b)
	if d < 0 {
		d = -d
	}
	return d < time.Second
}

// writeFileTimes 必须真的把创建时间写进去（Windows 上 os.Chtimes 只改两个时间）。
func TestWriteFileTimesSetsCreationTime(t *testing.T) {
	dir := t.TempDir()
	dst := filepath.Join(dir, "f.bin")
	if err := os.WriteFile(dst, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	want := time.Date(2018, 7, 1, 12, 0, 0, 0, time.Local)
	if err := writeFileTimes(dst, fileTimes{Create: want, Access: want, Modify: want}); err != nil {
		t.Fatal(err)
	}
	got, err := readFileTimes(dst)
	if err != nil {
		t.Fatal(err)
	}
	if !sameSecond(got.Create, want) || !sameSecond(got.Modify, want) {
		t.Fatalf("时间 = create %v / modify %v, want %v", got.Create, got.Modify, want)
	}
}

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// 前端每次改设置都会整份重写 settings.ini；窗口几何是原生侧单独写的，
// 不能被这次重写抹掉，否则用户改一个复选框就丢了窗口大小。
func TestSaveSettingsKeepsWindowGeometry(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("ARCHIVEPREP_STATE_DIR", dir)
	ini := filepath.Join(dir, "settings.ini")
	if err := os.WriteFile(ini, []byte("window_max=1\nwindow_w=1200\nwindow_h=800\nratio_pct=60\n"), 0644); err != nil {
		t.Fatal(err)
	}

	saveSettings("ratio_pct=80\nquality=85")

	data, err := os.ReadFile(ini)
	if err != nil {
		t.Fatal(err)
	}
	got := string(data)
	for _, want := range []string{"window_max=1", "window_w=1200", "window_h=800", "ratio_pct=80", "quality=85"} {
		if !strings.Contains(got, want) {
			t.Fatalf("重写后缺少 %q：\n%s", want, got)
		}
	}
	if strings.Count(got, "ratio_pct") != 1 {
		t.Fatalf("ratio_pct 出现了多次（应被新值覆盖而不是追加）：\n%s", got)
	}
}

// 设置读写都落在数据目录，不再依赖 exe 所在目录是否可写。
func TestSettingsPathInAppData(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("ARCHIVEPREP_STATE_DIR", dir)
	if got, want := settingsPath(), filepath.Join(dir, "settings.ini"); got != want {
		t.Fatalf("settingsPath = %q，期望 %q", got, want)
	}
	saveSettings("close_to_tray=1")
	if v := settingValue("close_to_tray"); v != "1" {
		t.Fatalf("settingValue = %q，期望 1", v)
	}
}

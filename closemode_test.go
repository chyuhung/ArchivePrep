package main

import "testing"

func TestDecideClose(t *testing.T) {
	cases := []struct {
		name     string
		running  bool
		trayMode bool
		want     closeAction
	}{
		{"空闲且未开托盘：直接退出", false, false, closeActionExit},
		{"任务在跑：最小化，别杀任务", true, false, closeActionMinimize},
		{"开了托盘：一律缩到托盘（空闲）", false, true, closeActionTray},
		{"开了托盘：一律缩到托盘（有任务）", true, true, closeActionTray},
	}
	for _, c := range cases {
		if got := decideClose(c.running, c.trayMode); got != c.want {
			t.Errorf("%s: decideClose(%v, %v) = %v, 期望 %v", c.name, c.running, c.trayMode, got, c.want)
		}
	}
}

func TestUpsertSettingLine(t *testing.T) {
	base := "quality=80\nsources=D:\\照片\n"

	// 新键：追加到末尾，原有行一字不动。
	got := upsertSettingLine(base, "close_to_tray", "1")
	want := "quality=80\nsources=D:\\照片\nclose_to_tray=1\n"
	if got != want {
		t.Fatalf("追加结果不符:\n%q\n期望:\n%q", got, want)
	}

	// 已有键：原地替换，位置不变，也不会追加第二行。
	got = upsertSettingLine("quality=80\nclose_to_tray=0\nsources=x\n", "close_to_tray", "1")
	if got != "quality=80\nclose_to_tray=1\nsources=x\n" {
		t.Fatalf("替换结果不符: %q", got)
	}

	// 重复键只留一处，避免老配置里越积越多。
	got = upsertSettingLine("close_to_tray=0\nclose_to_tray=0\n", "close_to_tray", "1")
	if got != "close_to_tray=1\n" {
		t.Fatalf("去重结果不符: %q", got)
	}

	// CRLF 与空文件：读写都要保持稳定，不能每改一次多一行空行。
	got = upsertSettingLine("quality=80\r\n", "close_to_tray", "1")
	if got != "quality=80\nclose_to_tray=1\n" {
		t.Fatalf("CRLF 处理不符: %q", got)
	}
	if got := upsertSettingLine("", "close_to_tray", "1"); got != "close_to_tray=1\n" {
		t.Fatalf("空文件结果不符: %q", got)
	}

	// 前缀相同的键不能被误伤（close_to_tray 与 close_to_tray2）。
	got = upsertSettingLine("close_to_tray2=9\nclose_to_tray=0\n", "close_to_tray", "1")
	if got != "close_to_tray2=9\nclose_to_tray=1\n" {
		t.Fatalf("前缀键被误改: %q", got)
	}
}

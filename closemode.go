package main

import "strings"

// closeAction 是「点了窗口右上角的 ×，接下来该做什么」的判定结果。
type closeAction int

const (
	// closeActionExit 真正退出：窗口销毁、进程结束。
	closeActionExit closeAction = iota
	// closeActionMinimize 最小化到任务栏，任务继续在后台跑。
	closeActionMinimize
	// closeActionTray 隐藏到系统托盘，任务继续在后台跑。
	closeActionTray
)

// decideClose 决定关闭按钮的行为。
//
// 判定顺序是有讲究的：
//  1. 开了「关闭时收到托盘」就一律缩到托盘——用户显式选了这种收场方式，
//     哪怕没任务在跑也照办，退出走托盘图标的右键菜单；
//  2. 否则任务在跑就只最小化：这时候退出等于把正在压的文件砍一半，
//     是最容易让人白等一小时的失误；
//  3. 都没有才退出——空闲时关闭窗口本来就是“不用了”，没必要硬留一个空壳进程。
func decideClose(running, trayMode bool) closeAction {
	if trayMode {
		return closeActionTray
	}
	if running {
		return closeActionMinimize
	}
	return closeActionExit
}

// upsertSettingLine 在 ini 文本里写入 key=val：已有该键就原地替换（重复的
// 只留第一处），没有就追加。其余行一字不动——settings.ini 里有路径、有
// 扩展名勾选，重排或丢失任意一行都会让用户回到“设置全没了”的状态。
func upsertSettingLine(text, key, val string) string {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	lines := strings.Split(text, "\n")
	out := make([]string, 0, len(lines)+1)
	done := false
	for _, ln := range lines {
		k, _, ok := strings.Cut(ln, "=")
		if ok && strings.TrimSpace(k) == key {
			if done {
				continue
			}
			out = append(out, key+"="+val)
			done = true
			continue
		}
		out = append(out, ln)
	}
	if !done {
		// 末尾的空行（包括原始文件本来就带的那个换行）先收掉，再补一行，
		// 否则每改一次开关就多一个空行。
		for len(out) > 0 && strings.TrimSpace(out[len(out)-1]) == "" {
			out = out[:len(out)-1]
		}
		out = append(out, key+"="+val, "")
	}
	return strings.Join(out, "\n")
}

package main

import (
	"fmt"
	"time"
)

type Stats struct {
	Total   int
	OK      int
	Skipped int
	Failed  int
	Saved   int64
	Elapsed time.Duration

	// 实际处理（成功项）的源文件总量与输出总量。只统计 success，
	// 跳过/失败没有可信的输出尺寸，混进来会让“压缩率”失真。
	InputBytes  int64
	OutputBytes int64

	// RAW 处理方式统计
	RawFull    int // 外部工具完整解码的数量
	RawPreview int // 回退到内嵌预览的数量
}

type Reporter interface {
	OnStart(total int)
	OnResult(done, total int, r jobResult)
	OnFinish(stats Stats)
}

// warnReporter 是 Reporter 的可选扩展：输出一条提示，不计入失败。
type warnReporter interface {
	OnWarn(msg string)
}

func reportWarn(rep Reporter, msg string) {
	if r, ok := rep.(warnReporter); ok {
		r.OnWarn(msg)
	}
}

// humanDuration 把剩余时长写成界面能读的一行字。
// 超过一小时只给“约 N 分钟”，避免进度条每帧都在跳秒。
func humanDuration(d time.Duration) string {
	if d < time.Second {
		return "不到 1 秒"
	}
	sec := int(d.Round(time.Second).Seconds())
	switch {
	case sec < 60:
		return fmt.Sprintf("%d 秒", sec)
	case sec < 3600:
		return fmt.Sprintf("%d 分 %d 秒", sec/60, sec%60)
	default:
		return fmt.Sprintf("%d 小时 %d 分", sec/3600, sec%3600/60)
	}
}

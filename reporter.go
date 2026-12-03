package main

import "time"

type Stats struct {
	Total   int
	OK      int
	Skipped int
	Failed  int
	Saved   int64
	Elapsed time.Duration

	// RAW 处理方式统计
	RawFull    int // 外部工具完整解码的数量
	RawPreview int // 回退到内嵌预览的数量
}

type Reporter interface {
	OnStart(total int)
	OnResult(done, total int, r jobResult)
	OnFinish(stats Stats)
}

package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
)

// cacheInfo 是设置页「存储」要显示的概况。
type cacheInfo struct {
	Dir      string `json:"dir"`
	Files    int    `json:"files"`
	Bytes    int64  `json:"bytes"`
	Settings string `json:"settings"`
}

// appInfo 是设置页「关于」要显示的构建信息。
type appInfo struct {
	Version string `json:"version"`
	Build   string `json:"build"`
}

// dirUsage 统计目录下的文件数与总字节。读不到就按已读到的部分返回：
// 缓存目录异常不该让设置页整块空白。
func dirUsage(dir string) (files int, bytes int64) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return 0, 0
	}
	for _, e := range entries {
		if e.IsDir() {
			f, b := dirUsage(filepath.Join(dir, e.Name()))
			files += f
			bytes += b
			continue
		}
		if info, err := e.Info(); err == nil {
			files++
			bytes += info.Size()
		}
	}
	return files, bytes
}

func cacheInfoJSON() string {
	f1, b1 := dirUsage(thumbCacheDir())
	f2, b2 := dirUsage(liveCacheDir())
	b, _ := json.Marshal(cacheInfo{
		Dir:      appDataDir(),
		Files:    f1 + f2,
		Bytes:    b1 + b2,
		Settings: settingsPath(),
	})
	return string(b)
}

func appInfoJSON() string {
	build := "dev"
	if exe, err := os.Executable(); err == nil {
		if st, err := os.Stat(exe); err == nil {
			build = st.ModTime().Format("2006-01-02 15:04") + " · " + runtime.GOARCH
		}
	}
	b, _ := json.Marshal(appInfo{Version: version, Build: build})
	return string(b)
}

// cleanCaches 只删本程序自己的缓存目录，不碰任何用户文件。
// 返回一句可以直接写进运行记录的结果说明。
func cleanCaches() string {
	var total int64
	for _, dir := range []string{thumbCacheDir(), liveCacheDir()} {
		_, b := dirUsage(dir)
		total += b
		if err := os.RemoveAll(dir); err != nil {
			return "清空失败：" + err.Error()
		}
	}
	if total == 0 {
		return "缓存本来就是空的"
	}
	return "已清空缓存，释放 " + humanBytes(total) + "；下次打开会重新生成"
}

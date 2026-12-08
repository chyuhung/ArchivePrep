package main

import (
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// 断点续跑：把“哪些文件已经处理完”记在本地日志里。
//
// 为什么值得单独做一份日志：输出原子化只能保证“不留半个坏文件”，
// 但一次几万张的任务被关机/取消打断后，重跑仍会从头扫、从头压一遍。
// 日志记录 源路径 + 源大小 + 源修改时间 + 输出大小，重跑时对得上才跳过，
// 源文件改过（重拍/换图）会自动失效，绝不会把旧结果当成已完成。
//
// 日志按“配置指纹”分文件：改了质量/尺寸/输出目录就是另一个任务，互不干扰。

const taskJournalVersion = 1

// taskDone 一项已完成记录。
type taskDone struct {
	Src     string `json:"src"`
	Dst     string `json:"dst"`
	SrcSize int64  `json:"srcSize"`
	SrcMod  int64  `json:"srcModNano"`
	OutSize int64  `json:"outSize"`
}

// taskJournal 是一次压缩任务的进度日志。
type taskJournal struct {
	Version     int                 `json:"version"`
	Created     time.Time           `json:"created"`
	Updated     time.Time           `json:"updated"`
	Fingerprint string              `json:"fingerprint"`
	Done        map[string]taskDone `json:"done"`

	path string
	mu   sync.Mutex
}

// appDataDir 程序的本地数据目录（%LOCALAPPDATA%\ArchivePrep）。
// 断点日志、实况转码缓存都放这里。
// ARCHIVEPREP_STATE_DIR 可整体重定向（便携使用/自动化测试都靠它，测试不会写进真实用户目录）。
func appDataDir() string {
	if d := os.Getenv("ARCHIVEPREP_STATE_DIR"); d != "" {
		_ = os.MkdirAll(d, 0755)
		return d
	}
	base := os.Getenv("LOCALAPPDATA")
	if base == "" {
		base = os.TempDir()
	}
	dir := filepath.Join(base, "ArchivePrep")
	_ = os.MkdirAll(dir, 0755)
	return dir
}

// taskStateDir 断点日志目录。放这里而不是输出目录：
// “输出到源文件旁”模式下没有统一目录可写。
func taskStateDir() string {
	dir := filepath.Join(appDataDir(), "tasks")
	_ = os.MkdirAll(dir, 0755)
	return dir
}

func taskJournalPath(fingerprint string) string {
	return filepath.Join(taskStateDir(), "task-"+fingerprint+".json")
}

// taskFingerprint 给配置算指纹。时间字段先清零：time.Time 的内部表示含时区指针，
// 直接格式化会带地址，导致同一组设置在两次运行里算出不同指纹。
// 内容只求“同一份配置得到同一个值”，不需要跨版本稳定。
func taskFingerprint(c Config) string {
	c.ModifiedAfter = time.Time{}
	c.ModifiedBefore = time.Time{}
	raw := fmt.Sprintf("%#v", c)
	h := sha1.Sum([]byte(raw))
	return hex.EncodeToString(h[:12])
}

// loadTaskJournal 读取某配置的进度日志；不存在时返回一个空日志（不会写盘）。
func loadTaskJournal(fingerprint string) *taskJournal {
	j := &taskJournal{
		Version:     taskJournalVersion,
		Fingerprint: fingerprint,
		Done:        map[string]taskDone{},
		path:        taskJournalPath(fingerprint),
	}
	data, err := os.ReadFile(j.path)
	if err != nil {
		return j
	}
	var old taskJournal
	if err := json.Unmarshal(data, &old); err != nil || old.Version != taskJournalVersion {
		return j
	}
	if old.Done != nil {
		j.Done = old.Done
	}
	j.Created = old.Created
	return j
}

// finished 判断某个源文件是否已经处理完：源大小/修改时间对得上，
// 且输出文件仍在、大小与记录一致（用户手动删了输出就要重做）。
func (j *taskJournal) finished(src string, size, modNano int64) bool {
	j.mu.Lock()
	rec, ok := j.Done[src]
	j.mu.Unlock()
	if !ok || rec.SrcSize != size || rec.SrcMod != modNano {
		return false
	}
	fi, err := os.Stat(rec.Dst)
	return err == nil && fi.Size() == rec.OutSize && fi.Size() > 0
}

// mark 记录一项完成，并周期性落盘（每 5 项写一次，兼顾实时性与磁盘写入）。
func (j *taskJournal) mark(src, dst string, srcSize, srcMod, outSize int64) {
	j.mu.Lock()
	if j.Created.IsZero() {
		j.Created = time.Now()
	}
	j.Done[src] = taskDone{Src: src, Dst: dst, SrcSize: srcSize, SrcMod: srcMod, OutSize: outSize}
	n := len(j.Done)
	j.mu.Unlock()
	if n%5 == 0 {
		_ = j.save()
	}
}

// save 原子写日志：先写 .tmp 再改名，进程被杀也不会留下半截 JSON。
func (j *taskJournal) save() error {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.Updated = time.Now()
	if j.Created.IsZero() {
		j.Created = j.Updated
	}
	data, err := json.MarshalIndent(j, "", "  ")
	if err != nil {
		return err
	}
	tmp := j.path + ".tmp"
	if err := os.WriteFile(tmp, data, 0644); err != nil {
		return err
	}
	if err := os.Rename(tmp, j.path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

// remove 任务全部成功后删掉日志：下次是全新任务，不会误跳过。
func (j *taskJournal) remove() {
	j.mu.Lock()
	defer j.mu.Unlock()
	_ = os.Remove(j.path)
	j.Done = map[string]taskDone{}
}

// count 返回已记录条数（不受锁外修改影响）。
func (j *taskJournal) count() int {
	j.mu.Lock()
	defer j.mu.Unlock()
	return len(j.Done)
}

package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type warnCollector struct {
	msgs  []string
	total int
}

func (w *warnCollector) OnStart(total int)                     { w.total = total }
func (w *warnCollector) OnResult(done, total int, r jobResult) {}
func (w *warnCollector) OnFinish(stats Stats)                  {}
func (w *warnCollector) OnWarn(msg string)                     { w.msgs = append(w.msgs, msg) }
func (w *warnCollector) has(sub string) bool {
	for _, m := range w.msgs {
		if strings.Contains(m, sub) {
			return true
		}
	}
	return false
}

// 断点日志要能原子落盘、原样读回，并按版本拒绝旧格式。
func TestTaskJournalRoundTrip(t *testing.T) {
	t.Setenv("ARCHIVEPREP_STATE_DIR", t.TempDir())
	j := loadTaskJournal("fp-test")
	if j.count() != 0 {
		t.Fatalf("新日志应为空，实际 %d", j.count())
	}
	j.mark(`C:\p\a.jpg`, `C:\o\a.jpg`, 100, 111, 60)
	if err := j.save(); err != nil {
		t.Fatal(err)
	}
	back := loadTaskJournal("fp-test")
	if back.count() != 1 {
		t.Fatalf("读回应有 1 条，实际 %d", back.count())
	}
	if !back.finished(`C:\p\a.jpg`, 100, 111) {
		// 输出文件不存在（测试里没造）→ 视为未完成，这是预期行为
		if back.Done[`C:\p\a.jpg`].SrcSize != 100 {
			t.Fatal("记录的源大小不对")
		}
	}
	back.remove()
	if loadTaskJournal("fp-test").count() != 0 {
		t.Fatal("remove 后应清空")
	}
}

// 源文件改过（大小/时间变化）或输出被删，就不能算“已完成”。
func TestTaskJournalFinishedInvalidation(t *testing.T) {
	t.Setenv("ARCHIVEPREP_STATE_DIR", t.TempDir())
	out := filepath.Join(t.TempDir(), "a.jpg")
	if err := os.WriteFile(out, make([]byte, 40), 0644); err != nil {
		t.Fatal(err)
	}
	j := loadTaskJournal("fp2")
	j.mark(`C:\p\a.jpg`, out, 100, 111, 40)
	if !j.finished(`C:\p\a.jpg`, 100, 111) {
		t.Fatal("源未变、输出存在且大小一致，应视为已完成")
	}
	if j.finished(`C:\p\a.jpg`, 101, 111) {
		t.Fatal("源大小变化应作废")
	}
	if j.finished(`C:\p\a.jpg`, 100, 222) {
		t.Fatal("源修改时间变化应作废")
	}
	if err := os.Remove(out); err != nil {
		t.Fatal(err)
	}
	if j.finished(`C:\p\a.jpg`, 100, 111) {
		t.Fatal("输出被删应作废")
	}
}

// 指纹必须对同一份配置稳定，并且对“改了关键参数”敏感。
// 尤其不能把 time.Time 的内部表示算进去（含时区指针，跨次运行会变）。
func TestTaskFingerprintStableAndSensitive(t *testing.T) {
	now := time.Now()
	a := Config{SrcPaths: []string{"C:/p"}, DstPath: "C:/o", Ratio: 0.5, Quality: 80,
		ModifiedAfter: now, EnableImage: true}
	b := Config{SrcPaths: []string{"C:/p"}, DstPath: "C:/o", Ratio: 0.5, Quality: 80,
		ModifiedAfter: now.Add(time.Hour), EnableImage: true}
	if taskFingerprint(a) != taskFingerprint(b) {
		t.Fatal("时间过滤不应影响指纹（只做续跑匹配，不参与输出内容）")
	}
	c := b
	c.Quality = 70
	if taskFingerprint(a) == taskFingerprint(c) {
		t.Fatal("质量变化必须换指纹")
	}
	d := b
	d.DstPath = "C:/o2"
	if taskFingerprint(a) == taskFingerprint(d) {
		t.Fatal("输出目录变化必须换指纹")
	}
}

// 端到端：上次只做完一半，重跑时只处理剩下的项，并给出续跑提示。
func TestCompressResumeSkipsFinished(t *testing.T) {
	stateDir := t.TempDir()
	t.Setenv("ARCHIVEPREP_STATE_DIR", stateDir)

	src := t.TempDir()
	dst := t.TempDir()
	writeTestImage(t, filepath.Join(src, "a.jpg"))
	writeTestImage(t, filepath.Join(src, "b.jpg"))

	cfg := Config{SrcPaths: []string{src}, DstPath: dst, Ratio: 1, Quality: 80,
		Workers: 1, EnableImage: true}
	if err := compressImage(context.Background(), cfg, nil); err != nil {
		t.Fatalf("首轮应成功: %v", err)
	}
	// 首轮成功后日志会被清掉，手工补一条“a 已完成”，模拟上次跑到一半断电。
	j := loadTaskJournal(taskFingerprint(cfg))
	srcA := filepath.Join(src, "a.jpg")
	dstA := filepath.Join(dst, "a.jpg")
	sfi, err := os.Stat(srcA)
	if err != nil {
		t.Fatal(err)
	}
	ofi, err := os.Stat(dstA)
	if err != nil {
		t.Fatal(err)
	}
	j.mark(srcA, dstA, sfi.Size(), sfi.ModTime().UnixNano(), ofi.Size())
	if err := j.save(); err != nil {
		t.Fatal(err)
	}

	rec := &warnCollector{}
	if err := compressImage(context.Background(), cfg, rec); err != nil {
		t.Fatalf("续跑应成功: %v", err)
	}
	if rec.total != 1 {
		t.Fatalf("续跑应只剩 1 项，实际 %d", rec.total)
	}
	if !rec.has("续跑") {
		t.Fatalf("应给出续跑提示，实际 %v", rec.msgs)
	}
	if loadTaskJournal(taskFingerprint(cfg)).count() != 0 {
		t.Fatal("全部成功后续跑日志应被清除")
	}

	// 勾「覆盖」＝要全部重做：日志作废，两项都会处理。
	j2 := loadTaskJournal(taskFingerprint(cfg))
	j2.mark(srcA, dstA, sfi.Size(), sfi.ModTime().UnixNano(), ofi.Size())
	_ = j2.save()
	cfg.Overwrite = true
	rec2 := &warnCollector{}
	if err := compressImage(context.Background(), cfg, rec2); err != nil {
		t.Fatalf("覆盖模式应成功: %v", err)
	}
	if rec2.total != 2 {
		t.Fatalf("覆盖模式应重做 2 项，实际 %d", rec2.total)
	}
	if rec2.has("续跑") {
		t.Fatal("覆盖模式不应提示续跑")
	}
}

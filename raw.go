package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// rawMode 记录 RAW 文件最终采用的解码方式，便于在日志中告知用户。
type rawMode int

const (
	rawModeNone    rawMode = iota
	rawModeFull            // 外部工具完整解码（dcraw / ImageMagick）
	rawModePreview         // 回退到内嵌预览 JPEG（分辨率可能较低）
)

func processRaw(ctx context.Context, srcFile, dstFile string, cfg Config, tools Tools, rep Reporter, fi os.FileInfo) jobResult {
	res := jobResult{src: srcFile, dst: dstFile}

	if !cfg.Overwrite {
		if _, err := os.Stat(dstFile); err == nil {
			res.skipped = true
			return res
		}
	}
	srcInfo := fi
	if srcInfo == nil {
		var err error
		srcInfo, err = os.Stat(srcFile)
		if err != nil {
			res.err = fmt.Errorf("读取源文件失败: %v", err)
			return res
		}
	}
	origSize := srcInfo.Size()
	if err := os.MkdirAll(filepath.Dir(dstFile), 0755); err != nil {
		res.err = fmt.Errorf("创建输出目录失败: %v", err)
		return res
	}

	tmpDir, err := os.MkdirTemp("", "rawconv")
	if err != nil {
		res.err = fmt.Errorf("创建临时目录失败: %v", err)
		return res
	}
	defer os.RemoveAll(tmpDir)

	decoded, decoder, derr := decodeRaw(ctx, srcFile, tools, tmpDir)
	if derr == nil {
		if eerr := encodeImage(decoded, dstFile, cfg); eerr != nil {
			res.err = eerr
			return res
		}
		if err := copyMetadata(srcFile, dstFile, kindRaw, cfg); err != nil {
			reportWarn(rep, err.Error())
		}
		// 节省量以"原始 RAW 大小"为基准，而非解码中间文件，避免高估。
		res.saved = savedBytes(origSize, dstFile)
		res.raw = rawModeFull
		res.note = "RAW 全解码（" + decoder + "）"
		return res
	}

	// 回退：提取内嵌预览 JPEG。
	preview, perr := extractEmbeddedJPEG(srcFile)
	if perr != nil {
		res.err = fmt.Errorf("无法处理 RAW（外部解码：%v；内嵌预览：%v）", derr, perr)
		return res
	}
	tmp := filepath.Join(tmpDir, "preview.jpg")
	if werr := os.WriteFile(tmp, preview, 0644); werr != nil {
		res.err = fmt.Errorf("写入临时预览失败: %v", werr)
		return res
	}
	if eerr := encodeImage(tmp, dstFile, cfg); eerr != nil {
		res.err = eerr
		return res
	}
	if err := copyMetadata(srcFile, dstFile, kindRaw, cfg); err != nil {
		reportWarn(rep, err.Error())
	}
	res.saved = savedBytes(origSize, dstFile)
	res.raw = rawModePreview
	res.note = fmt.Sprintf("RAW 内嵌预览，分辨率可能较低（%v）", derr)
	return res
}

// decodeRaw 优先使用 dcraw 解码为 TIFF，其次使用 ImageMagick；成功时返回所用解码器名称，
// 否则返回失败原因（无工具 / 工具解码失败）。
func decodeRaw(ctx context.Context, srcFile string, tools Tools, tmpDir string) (string, string, error) {
	var reasons []string
	if tools.DCraw != "" {
		out := filepath.Join(tmpDir, "decoded.tiff")
		cmd := exec.CommandContext(ctx, tools.DCraw, "-w", "-T", "-c", srcFile)
		hideConsole(cmd)
		f, err := os.Create(out)
		if err != nil {
			reasons = append(reasons, "dcraw: "+err.Error())
		} else {
			cmd.Stdout = f
			var errBuf bytes.Buffer
			cmd.Stderr = &errBuf
			runErr := cmd.Run()
			f.Close()
			if runErr == nil {
				if fi, serr := os.Stat(out); serr == nil && fi.Size() > 0 {
					return out, "dcraw", nil
				}
			}
			reasons = append(reasons, "dcraw 解码失败")
		}
	}
	if tools.Magick != "" {
		out := filepath.Join(tmpDir, "decoded.png")
		cmd := exec.CommandContext(ctx, tools.Magick, srcFile, "-auto-orient", out)
		hideConsole(cmd)
		var errBuf bytes.Buffer
		cmd.Stderr = &errBuf
		if err := cmd.Run(); err == nil {
			if fi, serr := os.Stat(out); serr == nil && fi.Size() > 0 {
				return out, "ImageMagick", nil
			}
		}
		reasons = append(reasons, "ImageMagick 解码失败")
	}
	if len(reasons) == 0 {
		return "", "", errors.New("未找到 dcraw / ImageMagick")
	}
	return "", "", errors.New(strings.Join(reasons, "；"))
}

// extractEmbeddedJPEG 从 RAW 中提取最大的内嵌 JPEG 预览。
// 先按 TIFF IFD 结构精确提取，失败则全文件扫描 SOI/EOI。
//
// 注意：只读文件头可能只看到 IFD1 里的小缩略图（约 160×120），而相机存的大预览
// 往往在几百 KB 之后。因此头部结果“被截断”或“明显偏小”时必须重读全文件再比一次，
// 否则 RAW 回退出来的图会小到没法看。
func extractEmbeddedJPEG(path string) ([]byte, error) {
	const minPreview = 128 * 1024 // 低于这个体积基本可以断定是缩略图而不是预览

	head, herr := readFileHead(path, exifReadLimit)
	var (
		headBest  []byte
		headTrunc bool
	)
	if herr == nil {
		headBest, headTrunc = tiffEmbeddedJPEGInfo(head)
		if headBest != nil && !headTrunc && len(headBest) >= minPreview {
			return headBest, nil
		}
	}

	// 需要全量数据：正则容器（CR3/RAF）或头部只给出了缩略图 / 被截断的候选。
	// 限制读取量为 10MB：绝大多数 RAW 的内嵌预览在前 10MB 以内，避免大文件全量读入内存。
	st, serr := os.Stat(path)
	needFull := serr != nil || st.Size() > int64(len(head))
	if !needFull {
		if headBest != nil {
			return headBest, nil
		}
		return nil, errors.New("未找到内嵌预览")
	}

	data, err := readLimitedFile(path, fullReadLimit)
	if err != nil {
		if headBest != nil {
			return headBest, nil // 全读失败时至少给出头部找到的那张
		}
		return nil, err
	}
	if j, _ := tiffEmbeddedJPEGInfo(data); j != nil {
		return j, nil
	}
	if j := scanLargestJPEG(data); j != nil {
		return j, nil
	}
	if headBest != nil {
		return headBest, nil
	}
	return nil, errors.New("未找到内嵌预览")
}

func isJPEG(b []byte) bool {
	return len(b) >= 2 && b[0] == 0xFF && b[1] == 0xD8
}

// tiffEmbeddedJPEG 遍历 TIFF IFD（含 SubIFD），取最大且以 SOI 开头的 JPEGInterchangeFormat 数据。
func tiffEmbeddedJPEG(data []byte) []byte {
	best, _ := tiffEmbeddedJPEGInfo(data)
	return best
}

// tiffEmbeddedJPEGInfo 与 tiffEmbeddedJPEG 相同，另返回“数据看起来被截断”的标记：
// 遇到过完整落在 data 之外的预览区间，说明调用方只读到了文件的一部分，
// 应该用全量数据重试，否则可能只拿到更小的缩略图。
func tiffEmbeddedJPEGInfo(data []byte) (best []byte, truncated bool) {
	if len(data) < 8 {
		return nil, false
	}
	var order binary.ByteOrder
	switch {
	case data[0] == 'I' && data[1] == 'I':
		order = binary.LittleEndian
	case data[0] == 'M' && data[1] == 'M':
		order = binary.BigEndian
	default:
		return nil, false
	}

	first := order.Uint32(data[4:8])
	if first == 0 || int(first) >= len(data) {
		return nil, false
	}

	stack := []uint32{first}
	visited := map[uint32]bool{}

	for len(stack) > 0 {
		ifd := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if ifd == 0 || int(ifd)+2 > len(data) || visited[ifd] {
			continue
		}
		visited[ifd] = true

		n := int(order.Uint16(data[ifd:]))
		base := int(ifd) + 2
		var jpegOff, jpegLen uint32

		for i := 0; i < n; i++ {
			e := base + i*12
			if e+12 > len(data) {
				truncated = true
				break
			}
			tag := order.Uint16(data[e:])
			typ := order.Uint16(data[e+2:])
			count := order.Uint32(data[e+4:])
			val := data[e+8 : e+12]
			switch tag {
			case 0x0201: // JPEGInterchangeFormat
				jpegOff = order.Uint32(val)
			case 0x0202: // JPEGInterchangeFormatLength
				jpegLen = order.Uint32(val)
			case 0x014A, 0x0190, 0x0191: // SubIFDs 变体
				for _, v := range readOffsetList(order, typ, count, val, data) {
					stack = append(stack, v)
				}
			}
		}

		if jpegOff > 0 && jpegLen > 0 {
			end := int(jpegOff) + int(jpegLen)
			if end > len(data) {
				// 区间越过已读窗口：可能是更完整的大预览，需要全量数据再判定。
				truncated = true
			} else if jpegLen > uint32(len(best)) {
				if c := data[jpegOff:end]; isJPEG(c) {
					best = c
				}
			}
		}

		next := base + n*12
		if next+4 > len(data) {
			truncated = true
			continue
		}
		if nxt := order.Uint32(data[next:]); nxt != 0 {
			stack = append(stack, nxt)
		}
	}
	return best, truncated
}

// readOffsetList 读取 IFD 中一个偏移量数组（如 SubIFDs）。
func readOffsetList(order binary.ByteOrder, typ uint16, count uint32, val []byte, data []byte) []uint32 {
	if count == 0 {
		return nil
	}
	if count == 1 {
		return []uint32{order.Uint32(val)}
	}
	off := int(order.Uint32(val))
	var res []uint32
	for i := 0; i < int(count); i++ {
		p := off + i*4
		if p+4 > len(data) {
			break
		}
		res = append(res, order.Uint32(data[p:]))
	}
	return res
}

// scanLargestJPEG 全文件扫描，返回最大的完整 JPEG 流（SOI..EOI），适配 CR3/RAF 等非 TIFF 容器。
// 单次线性扫描：记录 SOI 位置，遇到 EOI 时计算长度并更新最大区间。
func scanLargestJPEG(data []byte) []byte {
	var best []byte
	soiStart := -1
	for i := 0; i+1 < len(data); i++ {
		if data[i] == 0xFF && data[i+1] == 0xD8 {
			soiStart = i
			i++ // 跳过 D8
			continue
		}
		if data[i] == 0xFF && data[i+1] == 0xD9 && soiStart >= 0 {
			end := i + 2
			if end-soiStart > len(best) {
				best = data[soiStart:end]
			}
			soiStart = -1
			i++ // 跳过 D9
		}
	}
	return best
}

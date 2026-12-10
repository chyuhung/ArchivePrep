package main

import (
	"bytes"
	"fmt"
	"image"
	"image/jpeg"
	"path/filepath"
	"strings"
)

// 缩略图的“秒出”通道：照片文件里本来就带着一张小图（JPEG 的 EXIF 缩略图、
// RAW 的内嵌预览）。解它只要几毫秒，不需要解码整张两千万像素的原图。
// 这条路走不通时才回退到完整解码。

// isRawPath 判断是否是相机 RAW。
func isRawPath(path string) bool {
	return rawExts[strings.ToLower(filepath.Ext(path))]
}

// embeddedThumbJPEG 返回文件内嵌的 JPEG 缩略图/预览，找不到时返回 false。
// JPEG：EXIF IFD1 里的缩略图（多为 160×120，部分机型带 1024px 预览）。
// RAW：内嵌的预览 JPEG（通常 1600px 以上，见 raw.go 的 extractEmbeddedJPEG）。
func embeddedThumbJPEG(path string) ([]byte, bool) {
	switch {
	case isJPEGPath(path):
		head, err := readFileHead(path, exifReadLimit)
		if err != nil {
			return nil, false
		}
		return embeddedJPEGFromHead(head)
	case isRawPath(path):
		b, err := extractEmbeddedJPEG(path)
		if err != nil || len(b) == 0 {
			return nil, false
		}
		return b, true
	}
	return nil, false
}

// embeddedJPEGFromHead 与 embeddedThumbJPEG 的 JPEG 分支相同，但直接吃已经读好的
// 文件头：缩略图渲染本来就要读一次头，方向判定也要用同一份，别读两遍。
func embeddedJPEGFromHead(head []byte) ([]byte, bool) {
	seg := jpegExifSegment(head)
	if len(seg) <= 10 {
		return nil, false
	}
	best, truncated := tiffEmbeddedJPEGInfo(seg[10:])
	if len(best) == 0 || truncated {
		return nil, false
	}
	return best, true
}

// decodeJPEGBytes 解一张内存里的 JPEG（内嵌缩略图）。
func decodeJPEGBytes(b []byte) (image.Image, error) {
	if len(b) == 0 {
		return nil, fmt.Errorf("空的缩略图数据")
	}
	return jpeg.Decode(bytes.NewReader(b))
}

// jpegBytesOrientation 读内嵌 JPEG 自身的 EXIF 方向。
// 内嵌缩略图通常已经摆正（IFD1 里往往没有 Orientation），拿不到就按 1 处理，
// 否则会把“已摆正”的图再转一次。
func jpegBytesOrientation(b []byte) int {
	if seg := jpegExifSegment(b); len(seg) > 10 {
		return exifOrientationFromTIFF(seg[10:])
	}
	return 1
}

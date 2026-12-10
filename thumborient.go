package main

import (
	"encoding/binary"
	"image"
	"math"
)

// 内嵌缩略图的方向判定。
//
// 缩略图有两条来源，方向却各算各的：
//   - 内嵌图（JPEG 的 EXIF IFD1 缩略图、RAW 的内嵌预览）：以前按「内嵌 JPEG 自己的
//     EXIF」取方向，而 IFD1 缩略图绝大多数不带自己的 APP1，拿到的是 1（不转）。
//   - 完整解码：按主文件的 EXIF Orientation 摆正。
//
// 于是同一张竖拍照片，网格里是躺着的、大图是立着的——这正是「小图看着是横的」。
// 这里把两条路统一成同一个判定，并且只在文件头里多读几个字节，不增加任何解码成本。

// jpegStoredSize 从 JPEG 文件头读出「存储像素」的宽高（不做任何旋转）。
// 只扫段头，不解码：SOF 段在文件前几 KB 内，开销可以忽略。
func jpegStoredSize(data []byte) (int, int, bool) {
	if len(data) < 4 || data[0] != 0xFF || data[1] != 0xD8 {
		return 0, 0, false
	}
	i := 2
	for i+3 < len(data) {
		if data[i] != 0xFF {
			break
		}
		marker := data[i+1]
		if marker == 0xD8 || marker == 0x01 || (marker >= 0xD0 && marker <= 0xD7) {
			i += 2
			continue
		}
		if marker == 0xDA { // SOS：之后是压缩数据
			break
		}
		if i+4 > len(data) {
			break
		}
		segLen := int(binary.BigEndian.Uint16(data[i+2 : i+4]))
		if segLen < 2 {
			break
		}
		end := i + 2 + segLen
		if end > len(data) {
			break
		}
		// SOF0..SOF15，排除 DHT(C4)/JPG(C8)/DAC(CC)。
		if marker >= 0xC0 && marker <= 0xCF && marker != 0xC4 && marker != 0xC8 && marker != 0xCC {
			if end-i < 9 {
				return 0, 0, false
			}
			h := int(binary.BigEndian.Uint16(data[i+5 : i+7]))
			w := int(binary.BigEndian.Uint16(data[i+7 : i+9]))
			return w, h, true
		}
		i = end
	}
	return 0, 0, false
}

// tiffTagUint 在指定 IFD 里找一个标签的整数值（SHORT / LONG）。
func tiffTagUint(bo binary.ByteOrder, data []byte, ifd int, tag uint16) (uint32, bool) {
	if ifd <= 0 || ifd+2 > len(data) {
		return 0, false
	}
	n := int(bo.Uint16(data[ifd:]))
	for i := 0; i < n; i++ {
		e := ifd + 2 + i*12
		if e+12 > len(data) {
			break
		}
		if bo.Uint16(data[e:]) != tag {
			continue
		}
		switch bo.Uint16(data[e+2:]) {
		case 3: // SHORT
			return uint32(bo.Uint16(data[e+8:])), true
		case 4: // LONG
			return bo.Uint32(data[e+8:]), true
		}
		return 0, false
	}
	return 0, false
}

// tiffStoredSize 读 TIFF 家族（RAW / DNG / TIFF）的存储宽高：
// 先看 IFD0 的 ImageWidth/ImageLength，没有再走 Exif SubIFD 的 PixelXDimension/Y。
func tiffStoredSize(data []byte) (int, int, bool) {
	bo, ok := tiffByteOrder(data)
	if !ok || len(data) < 8 || bo.Uint16(data[2:4]) != 0x002A {
		return 0, 0, false
	}
	ifd0 := int(bo.Uint32(data[4:8]))
	w, okW := tiffTagUint(bo, data, ifd0, 0x0100)
	h, okH := tiffTagUint(bo, data, ifd0, 0x0101)
	if okW && okH && w > 0 && h > 0 {
		return int(w), int(h), true
	}
	if ptr, ok := tiffTagUint(bo, data, ifd0, 0x8769); ok { // ExifIFD
		sub := int(ptr)
		w, okW = tiffTagUint(bo, data, sub, 0xA002)
		h, okH = tiffTagUint(bo, data, sub, 0xA003)
		if okW && okH && w > 0 && h > 0 {
			return int(w), int(h), true
		}
	}
	return 0, 0, false
}

// storedImageSize 返回主图「存储像素」的宽高。JPEG 走 SOF，其余按 TIFF 头解析；
// 都读不出来时返回 false（调用方据此放弃启发式判断）。
func storedImageSize(head []byte) (int, int, bool) {
	if len(head) >= 2 && head[0] == 0xFF && head[1] == 0xD8 {
		return jpegStoredSize(head)
	}
	return tiffStoredSize(head)
}

// ifd1Orientation 读 EXIF IFD1（缩略图目录）自己的 Orientation。
// 规范上内嵌缩略图的方向由它自己这一份标签决定，多数机型不写。
func ifd1Orientation(tiff []byte) int {
	bo, ok := tiffByteOrder(tiff)
	if !ok || len(tiff) < 8 || bo.Uint16(tiff[2:4]) != 0x002A {
		return 1
	}
	ifd0 := int(bo.Uint32(tiff[4:8]))
	if ifd0 <= 0 || ifd0+2 > len(tiff) {
		return 1
	}
	n := int(bo.Uint16(tiff[ifd0:]))
	next := ifd0 + 2 + n*12
	if next+4 > len(tiff) {
		return 1
	}
	ifd1 := int(bo.Uint32(tiff[next:]))
	if ifd1 <= 0 || ifd1+2 > len(tiff) {
		return 1
	}
	if v, ok := tiffTagUint(bo, tiff, ifd1, 0x0112); ok && v >= 1 && v <= 8 {
		return int(v)
	}
	return 1
}

// aspectNear 判断两个宽高比是否接近（4% 以内）。
func aspectNear(a, b float64) bool {
	if a <= 0 || b <= 0 {
		return false
	}
	m := math.Max(a, b)
	return math.Abs(a-b)/m <= 0.04
}

// embeddedThumbOrientation 决定内嵌缩略图还要不要按 EXIF 摆正。
//
// 判定顺序：
//  1. 内嵌 JPEG 自带的 EXIF 标签（规范上最权威）；
//  2. 主文件 IFD1 自己的 Orientation；
//  3. 主图是 90° 系（5..8）时，用宽高比反推内嵌图存的是传感器方向还是已经摆正：
//     与「存储宽高」同比例 → 还要转；与「摆正后宽高」同比例 → 已经正了。
//
// 第二个返回值表示「方向是否判得出来」。判不出来且主图是 90° 系时返回 false，
// 调用方应放弃内嵌图、改走完整解码——完整解码永远按主文件 EXIF 摆正，
// 慢一点，但保证网格和大图方向一致。
func embeddedThumbOrientation(embed []byte, embedImg image.Image, head []byte, mainOrient int) (int, bool) {
	tagOrient := jpegBytesOrientation(embed)
	if tagOrient == 1 {
		if seg := jpegExifSegment(head); len(seg) > 10 {
			tagOrient = ifd1Orientation(seg[10:])
		}
	}

	// 只有 90° 系会让宽高互换，2/3/4（镜像、180°）量不出来，只能信标签。
	if mainOrient < 5 || mainOrient > 8 || embedImg == nil {
		return tagOrient, true
	}
	w, h, ok := storedImageSize(head)
	if !ok || w <= 0 || h <= 0 {
		return tagOrient, tagOrient != 1
	}
	b := embedImg.Bounds()
	ew, eh := b.Dx(), b.Dy()
	if ew <= 0 || eh <= 0 {
		return tagOrient, tagOrient != 1
	}
	rThumb := float64(ew) / float64(eh)
	rStored := float64(w) / float64(h)
	rUpright := float64(h) / float64(w)

	// 接近正方形时两个比例一样，量不出差别。
	if aspectNear(rStored, rUpright) {
		return tagOrient, tagOrient != 1
	}
	switch {
	case aspectNear(rThumb, rStored):
		// 内嵌图还是传感器方向：按标签转；标签缺失就跟着主图转。
		if tagOrient != 1 {
			return tagOrient, true
		}
		return mainOrient, true
	case aspectNear(rThumb, rUpright):
		// 已经摆正，再转就躺下了。
		return 1, true
	}
	// 内嵌图被裁过，比例两头都对不上：没有标签就判不出来。
	return tagOrient, tagOrient != 1
}

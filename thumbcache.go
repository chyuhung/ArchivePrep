package main

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"math"
	"sync"

	"github.com/disintegration/imaging"

	// 缩略图解码除 JPEG/PNG/GIF 外，也支持 BMP/TIFF/WebP。
	// HEIC/AVIF 无纯 Go 解码器，仍会显示“无法预览”。
	_ "golang.org/x/image/bmp"
	_ "golang.org/x/image/tiff"
	_ "golang.org/x/image/webp"
)

const (
	thumbCacheEntries   = 300 // 网格缩略图的 LRU 上限（base64 字符串）
	previewCacheEntries = 10  // 大图预览更大，留几张够来回看
	previewThreshold    = 400 // 超过这个边长就走高质量重采样（大图预览）

	// thumbUndecodable 是无法解码图片的缓存标记，避免重复请求时反复尝试解码。
	thumbUndecodable = "__undecodable__"
)

// ThumbCache 后台线程批量解码缩略图，输出 base64 JPEG data URL 供 HTML 渲染。
type ThumbCache struct {
	mu         sync.Mutex
	cache      map[string]string
	order      []string
	pending    map[string]bool
	reqs       chan string
	size       int
	maxEntries int
	hq         bool // 高质量重采样（大图预览用，网格缩略图用快速采样）
}

// NewThumbCache 启动后台解码 worker。maxEntries <= 0 时用默认上限。
func NewThumbCache(size, maxEntries int) *ThumbCache {
	if maxEntries <= 0 {
		maxEntries = thumbCacheEntries
	}
	tc := &ThumbCache{
		cache:      map[string]string{},
		pending:    map[string]bool{},
		reqs:       make(chan string, 64),
		size:       size,
		maxEntries: maxEntries,
		hq:         size >= previewThreshold,
	}
	// 多 worker 并行解码：缩略图解码是 I/O + CPU 密集，单 worker 串行
	// 会导致大库首张缩略图等待前一张完成。2 个 worker 在不显著增加
	// 内存的前提下将吞吐翻倍。
	for i := 0; i < 2; i++ {
		go tc.worker()
	}
	return tc
}

// Request 请求一张缩略图；已缓存或已在队列中则忽略。
func (tc *ThumbCache) Request(path string) {
	tc.mu.Lock()
	if v, ok := tc.cache[path]; ok && v != thumbUndecodable {
		tc.mu.Unlock()
		return
	}
	if tc.pending[path] {
		tc.mu.Unlock()
		return
	}
	tc.pending[path] = true
	tc.mu.Unlock()
	tc.reqs <- path
}

func (tc *ThumbCache) worker() {
	for path := range tc.reqs {
		url := ""
		orient := fileOrientation(path)
		// decodeAnyImage 在 HEIC/AVIF 上会改用外部后端（ImageMagick 等）；
		// 方向由 scaleThumb 统一处理，因此这里不让解码器再旋一次。
		if img, err := decodeAnyImage(path, false); err == nil {
			var thumb image.Image
			quality := 80
			if tc.hq {
				thumb = hqScaleThumb(img, tc.size, orient)
				quality = 88
			} else {
				thumb = scaleThumb(img, tc.size, orient)
			}
			var buf bytes.Buffer
			if err := jpeg.Encode(&buf, thumb, &jpeg.Options{Quality: quality}); err == nil {
				url = "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(buf.Bytes())
			}
		}
		tc.mu.Lock()
		delete(tc.pending, path)
		// 无法解码的图片缓存 "error" 标记，避免重复请求时反复尝试解码。
		if url == "" {
			tc.cache[path] = thumbUndecodable
		} else {
			tc.cache[path] = url
		}
		tc.order = append(tc.order, path)
		for len(tc.order) > tc.maxEntries {
			old := tc.order[0]
			tc.order = tc.order[1:]
			delete(tc.cache, old)
		}
		tc.mu.Unlock()
	}
}

// Get 返回缩略图 data URL；未就绪或无法解码返回空串。
func (tc *ThumbCache) Get(path string) string {
	tc.mu.Lock()
	url := tc.cache[path]
	tc.mu.Unlock()
	if url == thumbUndecodable {
		return ""
	}
	return url
}

// orientedSize 返回按 EXIF 方向摆正后的宽高；5..8 会交换宽高。
func orientedSize(w, h, orient int) (int, int) {
	if orient >= 5 && orient <= 8 {
		return h, w
	}
	return w, h
}

// unorient 把“摆正后”的坐标 (ox,oy) 反查回原始（传感器）像素坐标。
// w/h 是原始宽高。EXIF 定义的是「读取方如何把存储像素摆正」，
// 这里用它的逆变换，这样既能正确显示，又不必真的旋转一遍整张图。
func unorient(ox, oy, w, h, orient int) (int, int) {
	switch orient {
	case 2: // 水平镜像
		return w - 1 - ox, oy
	case 3: // 旋转 180°
		return w - 1 - ox, h - 1 - oy
	case 4: // 垂直镜像
		return ox, h - 1 - oy
	case 5: // 沿主对角线置换
		return oy, ox
	case 6: // 顺时针 90°
		return oy, h - 1 - ox
	case 7: // 沿副对角线置换
		return w - 1 - oy, h - 1 - ox
	case 8: // 逆时针 90°
		return w - 1 - oy, ox
	}
	return ox, oy
}

func clampInt(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// scaleThumb 等比缩放到 maxSize 以内并垫白底（透明图）。
// orient 为 EXIF Orientation(1..8)：在采样阶段就按方向取源像素，
// 旋转与缩放并为一次遍历，避免为 4000 万像素的照片多做一轮全图旋转。
func scaleThumb(img image.Image, maxSize, orient int) *image.RGBA {
	b := img.Bounds()
	sw, sh := b.Dx(), b.Dy()
	if sw <= 0 || sh <= 0 {
		return image.NewRGBA(image.Rect(0, 0, 1, 1))
	}
	ow, oh := orientedSize(sw, sh, orient)

	scale := 1.0
	dw, dh := ow, oh
	if ow > maxSize || oh > maxSize {
		scale = float64(maxSize) / math.Max(float64(ow), float64(oh))
		dw = max(1, int(math.Round(float64(ow)*scale)))
		dh = max(1, int(math.Round(float64(oh)*scale)))
	}

	dst := image.NewRGBA(image.Rect(0, 0, dw, dh))
	draw.Draw(dst, dst.Bounds(), image.NewUniform(color.RGBA{255, 255, 255, 255}), image.Point{}, draw.Src)

	// 无需缩放也无需旋转时走快路径，避免逐像素 At()。
	if orient == 1 && scale == 1 {
		draw.Draw(dst, dst.Bounds(), img, b.Min, draw.Over)
		return dst
	}

	for y := 0; y < dh; y++ {
		oy := clampInt(int(float64(y)/scale), 0, oh-1)
		for x := 0; x < dw; x++ {
			ox := clampInt(int(float64(x)/scale), 0, ow-1)
			sx, sy := unorient(ox, oy, sw, sh, orient)
			dst.Set(x, y, img.At(b.Min.X+sx, b.Min.Y+sy))
		}
	}
	return dst
}

// orientRGBA 按 EXIF 方向把图像摆正并统一成 RGBA。
// 先用 draw.Draw 转 RGBA（对 YCbCr 有快速路径），再按方向做整块像素搬运；
// 高质量重采样要求像素已摆正，否则核缩放无法表达旋转。
func orientRGBA(img image.Image, orient int) *image.RGBA {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	src := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.Draw(src, src.Bounds(), image.NewUniform(color.RGBA{255, 255, 255, 255}), image.Point{}, draw.Src)
	draw.Draw(src, src.Bounds(), img, b.Min, draw.Over)
	if orient <= 1 || orient > 8 {
		return src
	}
	ow, oh := orientedSize(w, h, orient)
	dst := image.NewRGBA(image.Rect(0, 0, ow, oh))
	for y := 0; y < oh; y++ {
		for x := 0; x < ow; x++ {
			sx, sy := unorient(x, y, w, h, orient)
			si := sy*src.Stride + sx*4
			di := y*dst.Stride + x*4
			copy(dst.Pix[di:di+4], src.Pix[si:si+4])
		}
	}
	return dst
}

// hqScaleThumb 大图预览用：先按 EXIF 摆正，再用 Lanczos 重采样。
// 网格缩略图只求快（最近邻），这里要还原细节：缩小到 1/N 时先做盒式预降采样
// 再 Lanczos，既没有摩尔纹，也比直接上核缩放快一个数量级。
func hqScaleThumb(img image.Image, maxSize, orient int) image.Image {
	src := orientRGBA(img, orient)
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 {
		return image.NewRGBA(image.Rect(0, 0, 1, 1))
	}
	// 比预览上限还小的图不放大：放大只会变糊，还白占内存。
	if w <= maxSize && h <= maxSize {
		return src
	}
	return imaging.Fit(src, maxSize, maxSize, imaging.Lanczos)
}

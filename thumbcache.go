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

	// 缩略图解码除 JPEG/PNG/GIF 外，也支持 BMP/TIFF/WebP。
	// HEIC/AVIF 无纯 Go 解码器，仍会显示“无法预览”。
	_ "golang.org/x/image/bmp"
	_ "golang.org/x/image/tiff"
	_ "golang.org/x/image/webp"
)

const maxCacheEntries = 300 // 缩略图 LRU 缓存上限（base64 字符串）

// ThumbCache 后台线程批量解码缩略图，输出 base64 JPEG data URL 供 HTML 渲染。
type ThumbCache struct {
	mu      sync.Mutex
	cache   map[string]string
	order   []string
	pending map[string]bool
	reqs    chan string
	size    int
}

// NewThumbCache 启动后台解码 worker。
func NewThumbCache(size int) *ThumbCache {
	tc := &ThumbCache{
		cache:   map[string]string{},
		pending: map[string]bool{},
		reqs:    make(chan string, 64),
		size:    size,
	}
	go tc.worker()
	return tc
}

// Request 请求一张缩略图；已缓存或已在队列中则忽略。
func (tc *ThumbCache) Request(path string) {
	tc.mu.Lock()
	if _, ok := tc.cache[path]; ok {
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
		if img, err := decodeImageFile(path); err == nil {
			thumb := scaleThumb(img, tc.size)
			var buf bytes.Buffer
			if err := jpeg.Encode(&buf, thumb, &jpeg.Options{Quality: 80}); err == nil {
				url = "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(buf.Bytes())
			}
		}
		tc.mu.Lock()
		delete(tc.pending, path)
		tc.cache[path] = url
		tc.order = append(tc.order, path)
		for len(tc.order) > maxCacheEntries {
			old := tc.order[0]
			tc.order = tc.order[1:]
			delete(tc.cache, old)
		}
		tc.mu.Unlock()
	}
}

// Get 返回缩略图 data URL；未就绪返回空串。
func (tc *ThumbCache) Get(path string) string {
	tc.mu.Lock()
	url := tc.cache[path]
	tc.mu.Unlock()
	return url
}

// scaleThumb 等比缩放到 maxSize 以内并垫白底（透明图）。
func scaleThumb(img image.Image, maxSize int) *image.RGBA {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w > maxSize || h > maxSize {
		scale := float64(maxSize) / math.Max(float64(w), float64(h))
		nw := max(1, int(math.Round(float64(w)*scale)))
		nh := max(1, int(math.Round(float64(h)*scale)))
		dst := image.NewRGBA(image.Rect(0, 0, nw, nh))
		draw.Draw(dst, dst.Bounds(), image.NewUniform(color.RGBA{255, 255, 255, 255}), image.Point{}, draw.Src)
		for y := 0; y < nh; y++ {
			for x := 0; x < nw; x++ {
				srcX := b.Min.X + int(float64(x)/scale)
				srcY := b.Min.Y + int(float64(y)/scale)
				dst.Set(x, y, img.At(srcX, srcY))
			}
		}
		return dst
	}
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.Draw(dst, dst.Bounds(), image.NewUniform(color.RGBA{255, 255, 255, 255}), image.Point{}, draw.Src)
	draw.Draw(dst, b, img, b.Min, draw.Over)
	return dst
}

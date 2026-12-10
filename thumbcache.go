package main

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"math"
	"runtime"
	"strings"
	"sync"

	"github.com/disintegration/imaging"

	// 缩略图解码除 JPEG/PNG/GIF 外，也支持 BMP/TIFF/WebP。
	// HEIC/AVIF 无纯 Go 解码器，走 extdecode.go 的外部后端。
	_ "golang.org/x/image/bmp"
	_ "golang.org/x/image/tiff"
	_ "golang.org/x/image/webp"
)

const (
	thumbCacheEntries   = 300 // 网格缩略图的 LRU 上限（base64 字符串）
	previewCacheEntries = 20  // 大图预览更大，留够来回翻页的量
	previewThreshold    = 400 // 超过这个边长就走高质量重采样（大图预览）

	// thumbUndecodable 是无法解码图片的缓存标记，避免重复请求时反复尝试解码。
	thumbUndecodable = "__undecodable__"
)

// thumbEntry 是缓存中的一项。coarse 表示它来自文件内嵌缩略图（几毫秒拿到，
// 但分辨率有限），清晰版解码完成后会被替换。
type thumbEntry struct {
	url    string
	coarse bool
}

// ThumbCache 后台线程批量解码缩略图，输出 base64 JPEG data URL 供 HTML 渲染。
//
// 三级缓存：内存 LRU → 磁盘（%LOCALAPPDATA%\ArchivePrep\thumbs）→ 现场解码。
// 磁盘这一级是重点：一张 2400 万像素 JPEG 解码约 0.6 秒，一页 24 张就是十几秒；
// 落盘后同一张图再次出现（翻页回看、重开程序）只剩读文件 + base64，约 1~5 毫秒。
type ThumbCache struct {
	mu         sync.Mutex
	cache      map[string]thumbEntry
	order      []string
	pending    map[string]bool
	reqs       chan string
	size       int
	maxEntries int
	hq         bool            // 高质量重采样（大图预览用，网格缩略图用快速采样）
	active     map[string]bool // 当前可见集合；nil 表示不过滤（见 SetActive）
}

// NewThumbCache 启动后台解码 worker。maxEntries <= 0 时用默认上限。
func NewThumbCache(size, maxEntries int) *ThumbCache {
	if maxEntries <= 0 {
		maxEntries = thumbCacheEntries
	}
	tc := &ThumbCache{
		cache:      map[string]thumbEntry{},
		pending:    map[string]bool{},
		reqs:       make(chan string, 256),
		size:       size,
		maxEntries: maxEntries,
		hq:         size >= previewThreshold,
	}
	// 解码是纯 CPU 密集：单 worker 在 24 张一页的网格上要排队十几秒。
	// 取 CPU 数的一半（留出余量给界面与其它后台任务），下限 2、上限 6。
	n := runtime.NumCPU() / 2
	if n < 2 {
		n = 2
	}
	if n > 6 {
		n = 6
	}
	for i := 0; i < n; i++ {
		go tc.worker()
	}
	// 磁盘缓存的容量清理放在后台做，不阻塞首屏。
	go func() { pruneThumbDisk() }()
	return tc
}

// SetActive 声明“当前界面上真正可见的文件集合”。切换分页时调用：
// 队列里属于上一页的解码任务会被直接丢弃，避免快速翻页后还在后台
// 空转几秒钟（用户已经不看了）。空列表表示取消过滤。
func (tc *ThumbCache) SetActive(paths []string) {
	tc.mu.Lock()
	defer tc.mu.Unlock()
	if len(paths) == 0 {
		tc.active = nil
		return
	}
	m := make(map[string]bool, len(paths))
	for _, p := range paths {
		if p != "" {
			m[p] = true
		}
	}
	tc.active = m
}

// Request 请求一张缩略图；已缓存或已在队列中则忽略。
func (tc *ThumbCache) Request(path string) {
	if strings.TrimSpace(path) == "" {
		return
	}
	tc.mu.Lock()
	// 命中即返回——包括“无法解码”的结果：之前把它当未命中，导致每次
	// 前端轮询都重新解码一遍，失败文件反而成了最耗 CPU 的。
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

	// 磁盘命中：不必解码，直接进内存缓存。
	if url, ok := loadThumbDisk(path, tc.size); ok {
		tc.mu.Lock()
		delete(tc.pending, path)
		tc.storeLocked(path, thumbEntry{url: url})
		tc.mu.Unlock()
		return
	}
	tc.reqs <- path
}

func (tc *ThumbCache) worker() {
	for path := range tc.reqs {
		tc.mu.Lock()
		want := tc.active == nil || tc.active[path]
		if !want {
			delete(tc.pending, path)
		}
		tc.mu.Unlock()
		if !want {
			continue
		}
		tc.render(path)
	}
}

// render 生成一张缩略图：先给内嵌预览（毫秒级，先让界面有东西），
// 再走完整解码换成清晰版。
func (tc *ThumbCache) render(path string) {
	// 文件头只读一次：内嵌图、主图方向、存储宽高都从这一份里取。
	head, headErr := readFileHead(path, exifReadLimit)
	mainOrient := 1
	if headErr == nil {
		mainOrient = orientationFromHead(head)
	}

	// 内嵌缩略图：JPEG 的 EXIF 缩略图、RAW 的内嵌预览。
	// 网格图只要 120px，内嵌图通常一次就够，不必再解整张原图。
	var (
		embedImg    image.Image
		hasEmbedImg bool
		embedOrient = 1
	)
	embed, hasEmbed := embeddedThumbJPEG(path)
	if isJPEGPath(path) && headErr == nil {
		// JPEG 的内嵌图就在刚读的头里，别再读一遍文件。
		if b, ok := embeddedJPEGFromHead(head); ok {
			embed, hasEmbed = b, true
		}
	}
	if hasEmbed {
		if im, err := decodeJPEGBytes(embed); err == nil {
			orient, ok := embeddedThumbOrientation(embed, im, head, mainOrient)
			if ok {
				embedImg, hasEmbedImg, embedOrient = im, true, orient
			}
			// ok == false：内嵌图被裁过、又没有任何方向标签，判不出它是躺着还是正着。
			// 宁可走一次完整解码（按主文件 EXIF 摆正），也不能让网格和大图方向打架。
		}
	}

	if hasEmbedImg && tc.embeddedEnough(embedImg) {
		if url, raw := tc.encode(embedImg, embedOrient); url != "" {
			// 内嵌图版本同样落盘：下次连这几十毫秒都省了。
			saveThumbDisk(path, tc.size, raw)
			tc.mu.Lock()
			tc.storeLocked(path, thumbEntry{url: url, coarse: true})
			tc.mu.Unlock()
			// 尺寸已经够了就到此为止；不够则继续解码换清晰版。
			if maxDim(embedImg) >= tc.size {
				tc.mu.Lock()
				delete(tc.pending, path)
				tc.mu.Unlock()
				return
			}
		}
	}

	orient := mainOrient
	var (
		img      image.Image
		err      error
		oriented bool
	)
	if tc.hq && isRawPath(path) && hasEmbedImg && maxDim(embedImg) >= 1200 {
		// RAW 的内嵌预览通常 1600px 以上，直接当大图用，省掉一次整图解码。
		// 方向必须和网格用同一个判定，否则同一张图小图正、大图躺。
		img, oriented, orient = embedImg, true, embedOrient
	}
	if img == nil {
		// 给外部后端（HEIC/AVIF）一个目标边长：别让它吐全分辨率再交给 Go 缩。
		want := tc.size * 2 // 2 倍给高分屏留余量
		if tc.hq {
			want = tc.size
		}
		// HEIC/AVIF 的方向写在容器里，Go 侧读不到 EXIF，只能让外部后端自己旋正；
		// 旋正之后就不能再按 orient 转一次。
		autoOrient := isExtStillPath(path)
		img, err = decodeAnyImageSized(path, want, autoOrient)
		if autoOrient {
			orient = 1
		}
	}
	if err != nil || img == nil {
		tc.mu.Lock()
		delete(tc.pending, path)
		tc.storeLocked(path, thumbEntry{url: thumbUndecodable})
		tc.mu.Unlock()
		return
	}
	if oriented {
		orient = embedOrient
	}
	url, raw := tc.encode(img, orient)
	tc.mu.Lock()
	delete(tc.pending, path)
	if url == "" {
		tc.storeLocked(path, thumbEntry{url: thumbUndecodable})
	} else {
		tc.storeLocked(path, thumbEntry{url: url})
	}
	tc.mu.Unlock()
	if url != "" {
		saveThumbDisk(path, tc.size, raw)
	}
}

// embeddedEnough 判断内嵌缩略图是否值得先展示：网格图只要不小于目标的 0.6 倍，
// 预览图要求至少在 1200px 以上（否则放大后只是糊）。
func (tc *ThumbCache) embeddedEnough(img image.Image) bool {
	m := maxDim(img)
	if tc.hq {
		return m >= 1200
	}
	return m >= tc.size*6/10
}

func maxDim(img image.Image) int {
	b := img.Bounds()
	return max(b.Dx(), b.Dy())
}

// encode 缩放并编码为 JPEG data URL；第二个返回值是原始 JPEG 字节（写磁盘用）。
func (tc *ThumbCache) encode(img image.Image, orient int) (string, []byte) {
	quality := 80
	var thumb image.Image
	if tc.hq {
		thumb = hqScaleThumb(img, tc.size, orient)
		quality = 88
	} else {
		thumb = scaleThumb(img, tc.size, orient)
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, thumb, &jpeg.Options{Quality: quality}); err != nil {
		return "", nil
	}
	raw := buf.Bytes()
	return "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(raw), raw
}

// storeLocked 写入缓存并维护 LRU（调用方需持有 tc.mu）。
func (tc *ThumbCache) storeLocked(path string, e thumbEntry) {
	if old, ok := tc.cache[path]; ok && !old.coarse && e.coarse {
		return // 已有清晰版，别用内嵌图覆盖
	}
	tc.cache[path] = e
	for i, p := range tc.order {
		if p == path {
			tc.order = append(tc.order[:i], tc.order[i+1:]...)
			break
		}
	}
	tc.order = append(tc.order, path)
	for len(tc.order) > tc.maxEntries {
		old := tc.order[0]
		tc.order = tc.order[1:]
		delete(tc.cache, old)
	}
}

// Get 返回缩略图 data URL；未就绪或无法解码返回空串。
func (tc *ThumbCache) Get(path string) string {
	tc.mu.Lock()
	defer tc.mu.Unlock()
	e := tc.cache[path]
	if e.url == thumbUndecodable {
		return ""
	}
	return e.url
}

// Failed 表示这张图已经试过且解不开（不是“还在解码”）。
// 界面据此立即显示“无法预览”，不必按超时轮询等满。
func (tc *ThumbCache) Failed(path string) bool {
	tc.mu.Lock()
	defer tc.mu.Unlock()
	e, ok := tc.cache[path]
	return ok && e.url == thumbUndecodable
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

// hqScaleThumb 大图预览用：先缩到目标尺寸，再按 EXIF 方向摆正。
//
// 顺序很关键：90°/180° 旋转与镜像和等比缩放可交换，所以可以先缩后转。
// 反过来做（旧实现）要为整张原图分配 RGBA 并逐像素搬运——2400 万像素
// 是 354ms 和 96MB 内存，而缩小后的 1600px 图只要约 10ms。
func hqScaleThumb(img image.Image, maxSize, orient int) image.Image {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 {
		return image.NewRGBA(image.Rect(0, 0, 1, 1))
	}
	// 比预览上限还小的图不放大：放大只会变糊，还白占内存。
	if w <= maxSize && h <= maxSize {
		return orientRGBA(img, orient)
	}
	// 缩小到 1/N 时先做盒式预降采样再 Lanczos，既没有摩尔纹，
	// 也比直接上核缩放快一个数量级。
	// 大比例缩小（≥2 倍）时直接用面积平均：结果同样是抗锯齿的，
	// 速度却快一倍（2400 万像素缩到 1600px：52ms vs 116ms）。
	filter := imaging.Lanczos
	if math.Max(float64(w), float64(h)) >= float64(maxSize)*2 {
		filter = imaging.Box
	}
	small := imaging.Fit(img, maxSize, maxSize, filter)
	return orientRGBA(small, orient)
}

# ArchivePrep

Windows 桌面小工具：**照片整理归档** 与 **图片/RAW/视频压缩** 二合一。
把杂乱照片按日期归档成 `年/月` 目录、顺带检测重复照片并生成 Excel 报告；
也可以对图片/RAW/视频/音频做批量压缩并保留元数据。一个窗口，一个输出目录。

## 两种模式（顶部切换）

### 整理照片
- 扫描源文件夹（可递归），网格显示**缩略图**（后台解码，不卡界面）、**归档日期**与**重复角标**
- 日期解析策略（多来源取**最早**的可用值）：EXIF 拍摄时间 → 文件创建时间 → 修改时间 → 文件名
  （`IMG_20240315_1000.jpg`、`2024-03-15.jpg`、`photo-2024.03.15.jpg`、`2024年03月15日.jpg` 等）
- 早于 1990 年的日期视为无效；全部来源不可用时移入 `待修复日期/`，Excel 报告单独成页
- 点击勾选（Shift 范围选择）、双击预览大图；全选 / 全不选 / 仅选非重复
- **重复照片检测**（SHA-256）：重复项移入 `重复照片/`，可两段式确认批量删除（每组保留第一张）
- 整理方式：移动 / 复制；目录格式 `2026-01`、`2026/01`、`2026-01-15`、`2026/01/15`；可按类型再分子目录
- 完成后自动生成 **Excel 整理报告**（汇总 + 文件明细 + 待修复日期页，重复行高亮）

### 压缩图片
- 图片：JPEG / PNG / GIF / BMP / TIFF / WebP，按比例缩放、限制最长边、JPEG 质量，
  可统一转换输出格式（GIF 为静态处理，仅取第一帧）；RAW 高质量解码（dcraw / ImageMagick，缺失时回退内嵌预览）
- 视频：ffmpeg 转 H.264 / MP4（CRF 可调，音频直拷；源编码不被 MP4 支持时自动回退重编码）
- 音频：ffmpeg 转码 mp3 / m4a / aac / flac / wav / ogg / opus / wma，可选码率
- 文件筛选：媒体类型（大类 + 具体格式 + 自定义扩展名）、大小、修改日期、文件名通配、排除规则
- 输出到统一目录（保持结构 / 平铺）或输出到源文件夹；可覆盖或跳过
- 保留元数据：文件时间 + EXIF（拍摄时间、GPS、机型等，含厂商 MakerNote；方向自动旋转并重置）

## 界面

- 一张登记表：报头放书名与「整理照片 / 压缩图片」切换；字段标签右对齐在左侧「登记边」，
  值只留一条下划线；无卡片、无圆角、无投影，层级全靠规则线与字重。整体限宽居中，支持高 DPI（PerMonitorV2）
- 整理模式：照片排在暗色灯箱上作接触印样（自适应列数、分页、帧号 + 归档日期）；非 EXIF 来源的
  日期单独标注，未勾选帧褪灰；重复项盖「重复」章；底部为「运行记录」与盖章式主操作
- 压缩模式：「压缩参数」双栏（左图片主参数，右视频/音频），底部一行「本次」参数摘要；
  「文件筛选」2×2、「依赖工具」按 可用 / 缺失 / 可选 标状态
- 上下文置灰：未勾选视频/音频或缺少 ffmpeg 时对应参数组置灰，摘要同步说明本次会跳过
- 设置记忆：界面设置（含路径、格式勾选、手动工具路径）在开始处理时写回 `settings.ini`

## 构建与运行

仅支持 Windows，需要 Go 1.26+：

```powershell
.\build.ps1
.\ArchivePrep.exe
```

## 依赖工具

图片压缩（含 WebP）与照片整理本身**不需要**任何外部程序；仅视频/音频需要 `ffmpeg`，
RAW 高质量解码可用 `dcraw` / `ImageMagick`（缺失时自动回退内嵌预览 JPEG）。
程序会按 `exe 所在目录` → `exe 目录\bin` → 常见安装目录 → `PATH` 自动探测，也可在「依赖工具」页手动指定。

| 工具 | 用途 | 下载 |
| --- | --- | --- |
| ffmpeg / ffprobe | 视频 / 音频转码 | <https://www.gyan.dev/ffmpeg/builds/> |
| dcraw | RAW 解码（优先） | <https://github.com/ncruces/dcraw/releases> |
| ImageMagick | RAW 解码备用 | <https://imagemagick.org/download/> |

## 项目结构

```
ArchivePrep/
├── main.go / webview.go      # 入口与 webview 界面胶水（双模式绑定）
├── compress.go / media.go    # 压缩核心：配置、筛选、并发处理
├── metadata.go / raw.go      # EXIF 保留（流式注入）、RAW 解码与内嵌预览回退
├── video.go / audio.go       # ffmpeg 视频/音频转码
├── scanner.go / photo_item.go# 照片扫描：EXIF/创建/修改/文件名多来源日期
├── name_date.go              # 文件名日期解析（多种格式）
├── dedupe.go                 # SHA-256 重复检测
├── organizer.go              # 目标路径规划、移动/复制执行
├── report.go                 # excelize Excel 报告
├── thumbcache.go             # 后台缩略图解码 + LRU（base64 供 HTML 渲染）
├── filedialog_windows.go     # 原生文件夹/文件选择对话框
├── ui/                       # index.html / style.css / app.js（go:embed 内联）
└── *_test.go                 # 核心流水线测试
```

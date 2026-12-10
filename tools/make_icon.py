"""生成 ArchivePrep 的程序图标 app.ico（多尺寸，供 rsrc 打包与运行时按尺寸取图）。

用法（在仓库根目录）：
    python tools/make_icon.py
    rsrc -ico app.ico -o rsrc_windows_amd64.syso

图形取自界面里的品牌记号：一张米白登记卡 + 左上角印章红方块 + 底部两条登记线。
每个尺寸都按 4 倍超采样后缩放，16px 下也不糊。
"""

from PIL import Image, ImageDraw

SIZES = [16, 20, 24, 32, 40, 48, 64, 128, 256]
SS = 4  # 超采样倍数


def draw(size):
    n = size * SS
    img = Image.new("RGBA", (n, n), (0, 0, 0, 0))
    d = ImageDraw.Draw(img)
    k = n / 1024.0
    pad = int(36 * k)
    # 纸卡：米白底 + 墨线描边
    d.rounded_rectangle(
        [pad, pad, n - pad, n - pad],
        radius=int(180 * k),
        fill=(245, 246, 239, 255),
        outline=(23, 27, 23, 255),
        width=max(1, int(52 * k)),
    )
    # 印章红方块（品牌记号）
    sq = int(300 * k)
    x0 = y0 = int(150 * k)
    d.rectangle([x0, y0, x0 + sq, y0 + sq], fill=(163, 45, 26, 255))
    # 底部两条登记线
    lw = max(1, int(46 * k))
    for i, yy in enumerate((int(610 * k), int(742 * k))):
        right = n - int(150 * k) - i * int(170 * k)
        d.rectangle([int(150 * k), yy, right, yy + lw], fill=(23, 27, 23, 255))
    return img.resize((size, size), Image.LANCZOS)


def main():
    imgs = [draw(s) for s in SIZES]
    imgs[-1].save("app.ico", format="ICO", sizes=[(s, s) for s in SIZES], append_images=imgs[:-1])
    print("app.ico:", ", ".join(f"{s}x{s}" for s in SIZES))


if __name__ == "__main__":
    main()

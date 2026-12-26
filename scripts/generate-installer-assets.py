#!/usr/bin/env python3
"""根据当前应用图标 build/appicon.png 生成 macOS 与 Windows 安装包的图标与背景图资源。

生成内容：
- macOS: build/darwin/dmg-background.png（DMG 窗口内容区背景，540x352）
- macOS: build/darwin/dmg-file-icon.png / dmg-file-icon.icns（DMG 文件在 Finder 中的图标）
- macOS: build/darwin/icons.icns（应用图标，若已存在则保持；不存在时自动重建）
- Windows: build/windows/icon.ico（应用图标，不存在时自动重建）
- Windows: build/windows/nsis/resources/leftimage.bmp（NSIS 欢迎/完成页左侧背景，164x314，24-bit）
- Windows: build/windows/nsis/resources/header.bmp（NSIS 内页页眉图，150x57，24-bit）

依赖：python3 + Pillow（仅重新生成时需要；产物已提交，正常 make package 无需 Pillow）。
"""
from __future__ import annotations

import os
import subprocess
import tempfile

from PIL import Image, ImageDraw, ImageFilter, ImageFont

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
APPICON = os.path.join(ROOT, "build", "appicon.png")
DARWIN_DIR = os.path.join(ROOT, "build", "darwin")
WIN_DIR = os.path.join(ROOT, "build", "windows")
NSIS_RES = os.path.join(WIN_DIR, "nsis", "resources")

BRAND_BLUE = (22, 119, 255)        # #1677ff，取自应用图标鲸鱼蓝
BRAND_DEEP = (11, 78, 198)         # 深蓝
NAVY_TEXT = (30, 41, 59)           # #1e293b
MUTED_TEXT = (100, 116, 139)       # #64748b


def font(size: int, bold: bool = False) -> ImageFont.FreeTypeFont:
    candidates = []
    if bold:
        candidates += [
            "/System/Library/Fonts/STHeiti Medium.ttc",
            "/System/Library/Fonts/Hiragino Sans GB.ttc",
            "/System/Library/Fonts/Supplemental/Arial Bold.ttf",
        ]
    else:
        candidates += [
            "/System/Library/Fonts/STHeiti Medium.ttc",
            "/System/Library/Fonts/Supplemental/Arial.ttf",
        ]
    candidates.append("/usr/share/fonts/truetype/dejavu/DejaVuSans-Bold.ttf" if bold
                      else "/usr/share/fonts/truetype/dejavu/DejaVuSans.ttf")
    for p in candidates:
        if os.path.exists(p):
            return ImageFont.truetype(p, size)
    return ImageFont.load_default()


def draw_centered(draw: ImageDraw.ImageDraw, cx: int, y: int, text: str, fnt, fill):
    bbox = draw.textbbox((0, 0), text, font=fnt)
    w = bbox[2] - bbox[0]
    draw.text((cx - w / 2 - bbox[0], y - bbox[1]), text, font=fnt, fill=fill)


def paste_app_icon(canvas: Image.Image, size: int, center: tuple[int, int], rounded_bg: bool = False):
    """把 appicon 缩放贴到画布指定中心位置；rounded_bg=True 时额外加白底圆角卡片与柔和阴影。"""
    icon = Image.open(APPICON).convert("RGBA").resize((size, size), Image.LANCZOS)
    cx, cy = center
    x, y = cx - size // 2, cy - size // 2
    if rounded_bg:
        pad = int(size * 0.12)
        box = (x - pad, y - pad, x + size + pad, y + size + pad)
        bw, bh = box[2] - box[0], box[3] - box[1]
        scale = 3
        card = Image.new("RGBA", (bw * scale, bh * scale), (0, 0, 0, 0))
        cd = ImageDraw.Draw(card)
        cd.rounded_rectangle((0, 0, bw * scale - 1, bh * scale - 1),
                             radius=int(bw * 0.24) * scale, fill=(255, 255, 255, 255))
        card = card.resize((bw, bh), Image.LANCZOS)
        # 阴影
        shadow_layer = Image.new("RGBA", canvas.size, (0, 0, 0, 0))
        shadow_alpha = card.split()[3].point(lambda a: int(a * 0.25))
        shadow_shape = Image.new("RGBA", (bw, bh), (10, 60, 160, 255))
        shadow_shape.putalpha(shadow_alpha)
        shadow_layer.paste(shadow_shape, (box[0], box[1] + 6), shadow_shape)
        shadow_layer = shadow_layer.filter(ImageFilter.GaussianBlur(10))
        canvas.alpha_composite(shadow_layer)
        canvas.alpha_composite(card, (box[0], box[1]))
    canvas.alpha_composite(icon, (x, y))


def make_dmg_background():
    # 窗口内容区尺寸（540x380 减去 28px 标题栏），与图标坐标同一坐标系
    w, h = 540, 352
    scale = 3
    sw, sh = w * scale, h * scale
    img = Image.new("RGBA", (sw, sh))
    px = img.load()
    # 竖向浅蓝白渐变
    top = (246, 250, 255)
    bottom = (218, 235, 255)
    for yy in range(sh):
        t = yy / max(1, sh - 1)
        c = tuple(int(top[i] * (1 - t) + bottom[i] * t) for i in range(3))
        for xx in range(sw):
            px[xx, yy] = (c[0], c[1], c[2], 255)

    # 中部柔和光晕
    glow = Image.new("RGBA", (sw, sh), (0, 0, 0, 0))
    gd = ImageDraw.Draw(glow)
    gd.ellipse((int(sw * 0.25), int(sh * 0.12), int(sw * 0.75), int(sh * 0.88)), fill=(120, 180, 255, 55))
    glow = glow.filter(ImageFilter.GaussianBlur(45 * scale))
    img.alpha_composite(glow)

    d = ImageDraw.Draw(img)
    draw_centered(d, w * scale // 2, 26 * scale, "Docker 镜像下载器", font(23 * scale, True), NAVY_TEXT + (255,))
    draw_centered(d, w * scale // 2, 62 * scale, "Docker Image Downloader", font(12 * scale),
                  (80, 110, 160, 255))

    # 图标中心坐标与 wails3 默认位置一致：x = width*28%=151 / width*72%=389，y = height/2-26 = 164
    # 在两者之间绘制品牌蓝安装方向箭头（中心 x=270, y=164，与两侧图标中心严格对齐）
    ax, ay = 270 * scale, 164 * scale
    arrow_w, head_w = 64 * scale, 30 * scale
    thick, head_h = 9 * scale, 26 * scale
    pts = [
        (ax - arrow_w // 2, ay - thick // 2),
        (ax + arrow_w // 2 - head_w, ay - thick // 2),
        (ax + arrow_w // 2 - head_w, ay - head_h // 2),
        (ax + arrow_w // 2, ay),
        (ax + arrow_w // 2 - head_w, ay + head_h // 2),
        (ax + arrow_w // 2 - head_w, ay + thick // 2),
        (ax - arrow_w // 2, ay + thick // 2),
    ]
    d.polygon(pts, fill=BRAND_BLUE + (235,))

    draw_centered(d, w * scale // 2, 305 * scale,
                  "将应用图标拖入「应用程序」文件夹完成安装", font(12 * scale), MUTED_TEXT + (255,))

    out = img.resize((w, h), Image.LANCZOS).convert("RGB")
    path = os.path.join(DARWIN_DIR, "dmg-background.png")
    out.save(path, "PNG", optimize=True)
    print("生成:", path, out.size)


def make_icns(png_source: str, icns_path: str):
    # 使用 Pillow 内置 ICNS 编码器，跨平台可用且不依赖 macOS iconutil
    src = Image.open(png_source).convert("RGBA")
    src.save(icns_path, "ICNS")
    print("生成:", icns_path)


def make_macos_icons():
    # DMG 文件本身在 Finder 中显示的图标：与应用图标一致
    dst_png = os.path.join(DARWIN_DIR, "dmg-file-icon.png")
    Image.open(APPICON).convert("RGBA").save(dst_png, "PNG", optimize=True)
    print("生成:", dst_png)
    make_icns(APPICON, os.path.join(DARWIN_DIR, "dmg-file-icon.icns"))

    # 挂载卷 / 应用图标兜底确保为当前 appicon
    make_icns(APPICON, os.path.join(DARWIN_DIR, "icons.icns"))


def make_windows_icons():
    ico_path = os.path.join(WIN_DIR, "icon.ico")
    if not os.path.exists(ico_path):
        src = Image.open(APPICON).convert("RGBA")
        src.save(ico_path, "ICO", sizes=[(16, 16), (24, 24), (32, 32), (48, 48), (64, 64), (128, 128), (256, 256)])
        print("生成:", ico_path)


def make_nsis_bitmaps():
    os.makedirs(NSIS_RES, exist_ok=True)
    scale = 3

    # 1) 欢迎/完成页左侧竖图 164x314（品牌蓝渐变 + 白底圆角应用图标 + 白色文案）
    w, h = 164, 314
    sw, sh = w * scale, h * scale
    bg = Image.new("RGBA", (sw, sh))
    px = bg.load()
    top, bottom = BRAND_DEEP, (22, 130, 255)
    for yy in range(sh):
        t = yy / max(1, sh - 1)
        c = tuple(int(top[i] * (1 - t) + bottom[i] * t) for i in range(3))
        for xx in range(sw):
            px[xx, yy] = (c[0], c[1], c[2], 255)

    # 右上角淡淡圆形装饰光斑
    deco = Image.new("RGBA", (sw, sh), (0, 0, 0, 0))
    dd = ImageDraw.Draw(deco)
    dd.ellipse((sw - 95 * scale, -45 * scale, sw + 45 * scale, 95 * scale), fill=(255, 255, 255, 22))
    dd.ellipse((-60 * scale, sh - 110 * scale, 80 * scale, sh + 30 * scale), fill=(255, 255, 255, 18))
    bg.alpha_composite(deco)

    paste_app_icon(bg, size=76 * scale, center=(w * scale // 2, 104 * scale), rounded_bg=True)
    d = ImageDraw.Draw(bg)
    draw_centered(d, w * scale // 2, 176 * scale, "Docker", font(22 * scale, True), (255, 255, 255, 255))
    draw_centered(d, w * scale // 2, 206 * scale, "镜像下载器", font(17 * scale, True), (255, 255, 255, 255))
    # 白色半透明分隔线
    d.rectangle((44 * scale, 242 * scale, (w - 44) * scale, 243 * scale), fill=(255, 255, 255, 120))
    draw_centered(d, w * scale // 2, 254 * scale, "Image Downloader", font(10 * scale), (220, 236, 255, 255))

    left_bmp = bg.resize((w, h), Image.LANCZOS).convert("RGB")
    left_path = os.path.join(NSIS_RES, "leftimage.bmp")
    left_bmp.save(left_path, "BMP")  # 默认 24-bit BMP，NSIS 直接支持
    left_bmp.save(os.path.join(NSIS_RES, "leftimage.png"), "PNG")
    print("生成:", left_path, left_bmp.size)

    # 2) 内页页眉图 150x57（纯白底与 MUI 页眉融合，右侧放应用小图标）
    hw, hh = 150, 57
    hdr = Image.new("RGBA", (hw * scale, hh * scale), (255, 255, 255, 255))
    paste_app_icon(hdr, size=32 * scale, center=(hw * scale - 28 * scale, hh * scale // 2), rounded_bg=False)
    hdr_out = hdr.resize((hw, hh), Image.LANCZOS).convert("RGB")
    hdr_path = os.path.join(NSIS_RES, "header.bmp")
    hdr_out.save(hdr_path, "BMP")
    hdr_out.save(os.path.join(NSIS_RES, "header.png"), "PNG")
    print("生成:", hdr_path, hdr_out.size)


if __name__ == "__main__":
    make_dmg_background()
    make_macos_icons()
    make_windows_icons()
    make_nsis_bitmaps()

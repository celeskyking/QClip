#!/usr/bin/env python3
"""生成 QClip 的 App 图标。

设计意图（不是随便画个剪贴板）：
  - 底层两张卡片错位叠放 = "历史 + 当前"，也就是 inbox 的时间线；
  - 前面那张是白色实心、带一个小夹子 = 一眼看出是"剪贴板"；
  - 夹子用深靛蓝，和背景同色系，避免 16px 下变成一坨。

刻意不用苹果蓝：菜单栏里已经全是蓝色图标，靛紫更容易被眼睛扫到。

输出：
  assets/icon-1024.png          预览 / 源文件
  macapp/Resources/AppIcon.icns macOS 图标集
"""

import os
import numpy as np
from PIL import Image, ImageDraw, ImageFilter

S = 4                      # 超采样倍数，最后再缩回去，边缘才干净
BASE = 1024
W = BASE * S

# 三套配色，同一套造型。默认 indigo；另外两个是给"不想那么跳"和"想要更冷静"的备选。
VARIANTS = {
    "indigo":   {"top": (124, 107, 255), "bottom": (58, 43, 181)},   # #7C6BFF → #3A2BB5
    "graphite": {"top": (74, 74, 86),    "bottom": (26, 26, 32)},    # 深灰，工具感
    "teal":     {"top": (78, 214, 188),  "bottom": (14, 122, 112)},  # 青绿，和紫色拉开
}
DEFAULT_VARIANT = "indigo"      # 换配色只改这一行
BG_TOP = VARIANTS[DEFAULT_VARIANT]["top"]
BG_BOTTOM = VARIANTS[DEFAULT_VARIANT]["bottom"]
CLIP_COLOR = (255, 111, 97)  # #FF6F61 —— 珊瑚色夹子，是整枚图标唯一的高饱和暖色
                            # 16px 下白卡会糊成一个块，这一点暖色是唯一还能认出来的特征
LINE_COLORS = [(124, 107, 255), (137, 122, 255), (160, 148, 255)]


def superellipse_mask(size, inset, n=5.0):
    """苹果那种连续圆角（squircle），比纯圆角矩形更"像原生"。"""
    box = size - inset * 2
    y, x = np.mgrid[0:size, 0:size].astype(np.float32)
    cx = cy = size / 2.0
    nx = (x - cx) / (box / 2.0)
    ny = (y - cy) / (box / 2.0)
    r = (np.abs(nx) ** n + np.abs(ny) ** n) ** (1.0 / n)
    alpha = np.clip((1.0 - r) * (box / 2.0) / 2.0, 0.0, 1.0)  # 1px 抗锯齿
    return (alpha * 255).astype(np.uint8)


def diagonal_gradient(size, c1, c2):
    y, x = np.mgrid[0:size, 0:size].astype(np.float32)
    t = (x / size * 0.55 + y / size * 0.45)[..., None]
    c1 = np.array(c1, dtype=np.float32)
    c2 = np.array(c2, dtype=np.float32)
    rgb = c1 * (1 - t) + c2 * t
    return Image.fromarray(rgb.astype(np.uint8), "RGB")


def sheet_layer(w, h, angle, fill, alpha, with_clip, line_alpha):
    """画一张卡片（可带夹子和内容线），返回旋转后的 RGBA 图层。"""
    pad = 90
    layer = Image.new("RGBA", (w + pad * 2, h + pad * 2), (0, 0, 0, 0))
    d = ImageDraw.Draw(layer)
    x0, y0 = pad, pad

    d.rounded_rectangle([x0, y0, x0 + w, y0 + h], radius=44, fill=fill + (alpha,))

    if with_clip:
        # 品牌标识：一个 Q —— 圆环 + 右下角的一撇。
        # 它同时保留了"剪贴板夹子挂在卡片顶上"的轮廓，又直接写出名字的首字母。
        r = w * 0.180
        ring = r * 0.44
        cx = x0 + w / 2
        cy = y0 - r * 0.10
        inner = r - ring

        mask = Image.new("L", layer.size, 0)
        md = ImageDraw.Draw(mask)
        md.ellipse([cx - r, cy - r, cx + r, cy + r], fill=255)
        md.ellipse([cx - inner, cy - inner, cx + inner, cy + inner], fill=0)

        # 尾巴：从环的右下 45° 甩出去，端点用圆头。
        tx0, ty0 = cx + inner * 0.72, cy + inner * 0.72
        tx1, ty1 = cx + r * 1.16, cy + r * 1.16
        md.line([(tx0, ty0), (tx1, ty1)], fill=255, width=int(ring))
        md.ellipse([tx1 - ring / 2, ty1 - ring / 2, tx1 + ring / 2, ty1 + ring / 2], fill=255)

        layer.paste(CLIP_COLOR + (255,), (0, 0), mask)

    # 内容线：三条不等宽，读起来像"一段文字"而不是占位条。
    widths = [0.66, 0.48, 0.58]
    top = y0 + h * 0.36
    gap = h * 0.13
    for i, ratio in enumerate(widths):
        ly = top + i * gap
        color = LINE_COLORS[i % len(LINE_COLORS)] + (line_alpha,)
        d.rounded_rectangle(
            [x0 + w * 0.14, ly, x0 + w * (0.14 + ratio), ly + h * 0.048],
            radius=h * 0.024,
            fill=color,
        )

    if angle:
        layer = layer.rotate(angle, resample=Image.BICUBIC, expand=False)
    return layer


def drop_shadow(layer, blur, opacity, offset=(0, 22)):
    a = layer.split()[3].point(lambda v: int(v * opacity))
    sh = Image.new("RGBA", layer.size, (0, 0, 0, 0))
    sh.putalpha(a)
    sh = sh.filter(ImageFilter.GaussianBlur(blur))
    shifted = Image.new("RGBA", layer.size, (0, 0, 0, 0))
    shifted.paste(sh, offset, sh)
    return shifted


def build(bg_top=BG_TOP, bg_bottom=BG_BOTTOM):
    canvas = Image.new("RGBA", (W, W), (0, 0, 0, 0))

    # 背景：先把柔光"加"到 RGB 上，最后再套圆角蒙版。
    # 顺序反了的话，柔光会溢出到圆角外面 —— 这个 bug 在纯色背景上肉眼很难发现。
    bg = diagonal_gradient(W, bg_top, bg_bottom).convert("RGB")

    glow = Image.new("L", (W, W), 0)
    gd = ImageDraw.Draw(glow)
    gd.ellipse([-W * 0.25, -W * 0.45, W * 0.75, W * 0.35], fill=52)
    glow = glow.filter(ImageFilter.GaussianBlur(120 * S))

    lit = Image.composite(Image.new("RGB", (W, W), (255, 255, 255)), bg, glow.point(lambda v: v // 2))
    bg = Image.blend(bg, lit, 0.35).convert("RGBA")

    mask = superellipse_mask(W, int(56 * S))
    bg.putalpha(Image.fromarray(mask, "L"))
    canvas.alpha_composite(bg)

    # 后面那张：稍微更小、更透明、转得更多 —— 制造纵深。
    back = sheet_layer(
        w=int(342 * S), h=int(438 * S), angle=11,
        fill=(255, 255, 255), alpha=112, with_clip=False, line_alpha=120,
    )
    back_pos = (int(W * 0.5 - back.width * 0.58), int(W * 0.5 - back.height * 0.44))
    canvas.alpha_composite(drop_shadow(back, 26 * S, 0.35), back_pos)
    canvas.alpha_composite(back, back_pos)

    # 前面那张：白、实、带夹子。
    front = sheet_layer(
        w=int(352 * S), h=int(452 * S), angle=-4,
        fill=(255, 255, 255), alpha=255, with_clip=True, line_alpha=255,
    )
    front_pos = (int(W * 0.5 - front.width * 0.46), int(W * 0.5 - front.height * 0.50))
    canvas.alpha_composite(drop_shadow(front, 30 * S, 0.42), front_pos)
    canvas.alpha_composite(front, front_pos)

    return canvas.resize((BASE, BASE), Image.LANCZOS)


def main():
    root = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
    assets = os.path.join(root, "assets")
    resources = os.path.join(root, "macapp", "Resources")
    os.makedirs(assets, exist_ok=True)
    os.makedirs(resources, exist_ok=True)

    icon = build()
    png = os.path.join(assets, "icon-1024.png")
    icon.save(png)

    # 备选配色的预览图；同时拼一张 3-up 方便一眼比较。
    previews = []
    for name, colors in VARIANTS.items():
        variant = build(colors["top"], colors["bottom"])
        out = os.path.join(assets, f"preview-{name}.png")
        variant.resize((256, 256), Image.LANCZOS).save(out)
        previews.append(variant.resize((256, 256), Image.LANCZOS))

    strip = Image.new("RGBA", (256 * 3 + 32 * 4, 256 + 64), (255, 255, 255, 0))
    for i, img in enumerate(previews):
        strip.alpha_composite(img, (32 + i * (256 + 32), 32))
    strip.save(os.path.join(assets, "preview-all.png"))

    iconset = os.path.join(assets, "AppIcon.iconset")
    os.makedirs(iconset, exist_ok=True)
    for size in (16, 32, 128, 256, 512):
        icon.resize((size, size), Image.LANCZOS).save(
            os.path.join(iconset, f"icon_{size}x{size}.png"))
        icon.resize((size * 2, size * 2), Image.LANCZOS).save(
            os.path.join(iconset, f"icon_{size}x{size}@2x.png"))

    print("wrote", png)
    print("iconset", iconset)


if __name__ == "__main__":
    main()

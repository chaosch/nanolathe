#!/usr/bin/env python3
"""Bake the in-game CJK glyph atlases (tiny, small, normal).

Characters come from the Chinese locale tree: every .tdf/.txt/.json under it is
walked recursively, so unit names, weapon names, feature text and the UI catalog
end up in one set. Each glyph is rasterized already baseline-aligned inside its
cell; the renderer pastes the whole frame and never computes a baseline.

Two outputs are written, byte-identical:
  1. the Chinese locale folder, which the game prefers at runtime;
  2. internal/film/assets, the copy embedded in every build.
Either one failing to write aborts the run.

Environment:
  FILM_CJK_INPUT  language folder to read and to write into.
Usage:
  python film-font-cjk-ingame
"""
import json
import math
import os
import sys
from pathlib import Path

from PIL import Image, ImageDraw, ImageFont

def default_locales_dir():
    """Locales root; the XDG layout is used on every platform, like the settings file."""
    xdg = os.environ.get("XDG_DATA_HOME")
    if not xdg:
        xdg = Path.home() / ".local" / "share"
    return Path(xdg) / "nanolathe" / "locales"


SCRIPT_DIR = Path(__file__).resolve().parent
INTERNAL_ASSETS = SCRIPT_DIR.parent.parent / "internal" / "film" / "assets"

PIXEL_FONT_12 = SCRIPT_DIR / "ZLabsPixel_12px_M_CN.ttf"
PIXEL_FONT_16 = SCRIPT_DIR / "ChangBanDianSong-16-SC.ttf"

LANG_DIR = Path(os.environ.get("FILM_CJK_INPUT", default_locales_dir() / "chinese"))
OUT_DIRS = (LANG_DIR, INTERNAL_ASSETS)

INPUT_SUFFIXES = (".tdf", ".txt", ".json")
SKIP_STEM_SUFFIX = "-cjk"          # our own outputs, never feed them back

WIDTH = 2048
TARGET_COLOR = (195, 195, 155)
OUTLINE_COLOR = (0, 0, 0)
SHADOW_STRENGTH = 160
SHADOW_START = 0.3

EXTRA = "简体中文界面ABCDEFGHIJKLMNOPQRSTUVWXYabcdefghijklmnopqrstuvwxyz0123456789"

# mode: "mask" = pure white coverage, "brush" = flat colour, "render" = shaded
FACES = {
    "tiny":   {"em": 12, "font": PIXEL_FONT_12, "mode": "mask",   "border": 0, "color": None},
    "small":  {"em": 12, "font": PIXEL_FONT_12, "mode": "brush",  "border": 1, "color": TARGET_COLOR},
    "normal": {"em": 16, "font": PIXEL_FONT_16, "mode": "render", "border": 1, "color": TARGET_COLOR},
}


def read_texts(path):
    """Everything one file contributes to the character set."""
    try:
        if path.suffix.lower() == ".json":
            data = json.loads(path.read_text(encoding="utf-8"))
            return "".join(v for v in data.values() if isinstance(v, str))
        return path.read_text(encoding="utf-8", errors="replace")
    except Exception as e:
        print(f"[WARN] skip {path}: {e}", file=sys.stderr)
        return ""


def wanted():
    if not LANG_DIR.is_dir():
        print(f"ERROR: language folder not found: {LANG_DIR}", file=sys.stderr)
        print("Set FILM_CJK_INPUT to the folder that holds chinese.json.", file=sys.stderr)
        sys.exit(1)

    chars = set(EXTRA)
    for code in range(0x20, 0x7F):
        chars.add(chr(code))

    files = 0
    for path in sorted(LANG_DIR.rglob("*")):
        if not path.is_file() or path.suffix.lower() not in INPUT_SUFFIXES:
            continue
        if path.stem.endswith(SKIP_STEM_SUFFIX):
            continue
        chars.update(read_texts(path))
        files += 1

    # Replacement characters from undecodable bytes would become tofu boxes.
    out = sorted(c for c in chars if ord(c) >= 0x20 and c not in "{}" and c != "\ufffd")
    print(f"input={LANG_DIR} files={files} chars={len(out)}")
    return out


def load_face(path, size):
    return ImageFont.truetype(str(path), size)


def render_mask(char, font, w, h):
    """Pure white coverage, thresholded so the edge stays hard."""
    base = Image.new("L", (w, h), 0)
    ImageDraw.Draw(base).text((0, 0), char, font=font, fill=255, anchor="lt")
    base = base.point(lambda p: 255 if p > 128 else 0)
    res = Image.new("RGBA", (w, h), (0, 0, 0, 0))
    px_res, px_base = res.load(), base.load()
    for y in range(h):
        for x in range(w):
            if px_base[x, y] == 255:
                px_res[x, y] = (255, 255, 255, 255)
    return res


def render_cell(char, font, w, h, border, mode, color, target_x, target_y):
    """Draw one glyph into its cell with the black outline baked in."""
    base = Image.new("L", (w, h), 0)
    ImageDraw.Draw(base).text((target_x, target_y), char, font=font, fill=255, anchor="lt")
    base = base.point(lambda p: 255 if p > 128 else 0)

    res = Image.new("RGBA", (w, h), (0, 0, 0, 0))
    if border > 0:
        # Four-way hard pixel outline: diagonals would weld strokes together.
        outline = Image.new("L", (w, h), 0)
        px_out, px_base = outline.load(), base.load()
        dirs = ((-1, 0), (1, 0), (0, -1), (0, 1))
        for y in range(h):
            for x in range(w):
                if px_base[x, y] != 255:
                    continue
                for dx, dy in dirs:
                    nx, ny = x + dx, y + dy
                    if 0 <= nx < w and 0 <= ny < h:
                        px_out[nx, ny] = 255
        edge = Image.new("RGBA", (w, h), (*OUTLINE_COLOR, 255))
        res.paste(edge, (0, 0), outline)

    if mode == "render":
        # Brightest at the cell centre, falling off towards the top and bottom.
        grad = Image.new("L", (w, h), 0)
        px_grad = grad.load()
        center_y, max_dist_y = h / 2.0, h / 2.0 or 1
        for y in range(h):
            norm = abs(y - center_y) / max_dist_y
            ratio = 0.0 if norm <= SHADOW_START else (norm - SHADOW_START) / (1.0 - SHADOW_START)
            px_grad_row = max(0, min(255, 255 - int(ratio * SHADOW_STRENGTH)))
            for x in range(w):
                px_grad[x, y] = px_grad_row
        base_color = color or TARGET_COLOR
        layer = Image.new("RGBA", (w, h), (0, 0, 0, 0))
        px_layer, px_base = layer.load(), base.load()
        for y in range(h):
            for x in range(w):
                if px_base[x, y] != 255:
                    continue
                k = px_grad[x, y] / 255.0
                px_layer[x, y] = (int(base_color[0] * k), int(base_color[1] * k), int(base_color[2] * k), 255)
        res.alpha_composite(layer)
        return res

    use_color = color if (mode == "brush" and color) else (255, 255, 255)
    if mode == "mask":
        use_color = (255, 255, 255)
    layer = Image.new("RGBA", (w, h), (0, 0, 0, 0))
    px_layer, px_base = layer.load(), base.load()
    for y in range(h):
        for x in range(w):
            if px_base[x, y] == 255:
                px_layer[x, y] = (*use_color, 255)
    res.alpha_composite(layer)
    return res


def write_outputs(name, atlas, payload):
    """Write the pair into every target; any failure aborts the run."""
    failures = []
    for out_dir in OUT_DIRS:
        png_path = out_dir / f"{name}-cjk.png"
        json_path = out_dir / f"{name}-cjk.json"
        try:
            out_dir.mkdir(parents=True, exist_ok=True)
            atlas.save(png_path, optimize=True)
            with open(json_path, "w", encoding="utf-8", newline="\n") as meta:
                meta.write(payload)
            if png_path.stat().st_size == 0 or json_path.stat().st_size == 0:
                failures.append(f"{out_dir}: wrote an empty file")
        except OSError as e:
            failures.append(f"{out_dir}: {e}")
    if failures:
        print("ERROR: output failed", file=sys.stderr)
        for failure in failures:
            print(f"  {failure}", file=sys.stderr)
        sys.exit(1)


def build(chars, name, em, font_path, mode, border, color):
    cap = 180
    if not font_path.exists():
        print(f"ERROR: font not found: {font_path}", file=sys.stderr)
        sys.exit(1)

    font = load_face(font_path, max(6, em))

    # Baseline-anchored boxes: negative top is above the baseline, positive
    # bottom below it. Every glyph is measured against the same baseline, so
    # the cell keeps one baseline row for hanzi, caps, x-height and descenders.
    boxes = {}
    for char in chars:
        try:
            l, t, r, b = font.getbbox(char, anchor="ls")
        except Exception:
            continue
        if r - l <= 0 and char != " ":
            continue
        boxes[char] = (l, t, r, b)

    max_ascent = max(abs(t) for _, t, _, _ in boxes.values())
    max_descent = max(abs(b) for _, _, _, b in boxes.values())
    cell_height = int(math.ceil(max_ascent + max_descent))
    cell_baseline = int(math.ceil(max_ascent))
    pad = 0 if mode == "mask" else max(2, border)

    rows, glyphs = [], {}
    x, y = 0, 0
    row_height = cell_height + pad * 2
    spacing = 2

    for char in chars:
        if char not in boxes:
            continue
        left, top, right, bottom = boxes[char]

        ink_width = right - left
        if ink_width <= 0:
            ink_width = int(math.ceil(font.getlength(char)))

        width = int(math.ceil(ink_width)) + pad
        height = cell_height + pad * 2

        if x + width + spacing > WIDTH:
            x, y = 0, y + row_height + spacing

        target_x = -left + pad
        target_y = cell_baseline - abs(top) + pad

        glyphs[char] = dict(
            x=x, y=y, w=width, h=height,
            left=0,
            top=0,
            advance=width,
            scale=1,
        )
        rows.append((char, x, y, width, height, target_x, target_y))
        x += width + spacing

    atlas_height = y + row_height + spacing
    atlas = Image.new("RGBA", (WIDTH, atlas_height), (0, 0, 0, 0))

    for char, px, py, w, h, target_x, target_y in rows:
        if mode == "mask":
            atlas.paste(render_mask(char, font, w, h), (px, py))
        else:
            atlas.paste(render_cell(char, font, w, h, border, mode, color, target_x, target_y), (px, py))

    payload = json.dumps({"cap": cap, "glyphs": glyphs},
                         separators=(",", ":"), ensure_ascii=False) + "\n"
    write_outputs(name, atlas, payload)
    print(f"{name}-cjk atlas={atlas.size} cell={cell_height + pad * 2} "
          f"baseline={cell_baseline + pad} glyphs={len(glyphs)}")


def main():
    chars = wanted()
    for name, cfg in FACES.items():
        build(chars, name, cfg["em"], cfg["font"], cfg["mode"], cfg["border"], cfg["color"])
    print("output -> " + ", ".join(str(d) for d in OUT_DIRS))


if __name__ == "__main__":
    main()

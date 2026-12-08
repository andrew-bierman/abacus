#!/usr/bin/env bash
# Regenerate the Mac app icon from the project artwork. Headless, idempotent: same input, same output.
#
#   scripts/make-app-icon.sh [SOURCE_PNG]      (default apps/mac/Icon/source.png)
#
# Writes (relative to apps/mac):
#   Icon/AppIcon-1024.png                          the 1024 master, for review
#   Icon/AppIcon.icns                              for the dmg / anything outside Xcode
#   Resources/Assets.xcassets/AppIcon.appiconset   used by the Xcode project (all macOS sizes + Contents.json)
#
# Styling follows the macOS (Big Sur and later) grid: 1024 canvas, an ~824 continuous-corner rounded square
# with a 100 px margin and the usual soft drop shadow, a deep saturated gradient inside (so the icon reads on
# light and dark Docks and Finder windows), a soft glow and top sheen, the mascot centered.
# ICON_TOP / ICON_BOT (hex) and ICON_MASCOT (width fraction) override the look; ICON_PREVIEW=path writes only the master.
# The source art's stray semi-transparent fringe is removed (alpha threshold, small-speck removal, erode).
# Needs macOS iconutil plus python3 with Pillow, numpy and scipy (Pillow/numpy/scipy are not installed by this script).
set -euo pipefail

root="$(cd "$(dirname "$0")/.." && pwd)"
mac="$root/apps/mac"
src="${1:-$mac/Icon/source.png}"
[ -f "$src" ] || { echo "source image not found: $src" >&2; exit 2; }
command -v iconutil >/dev/null || { echo "iconutil not found (macOS only)" >&2; exit 2; }
python3 -c 'import PIL, numpy, scipy' 2>/dev/null || { echo "python3 with Pillow, numpy and scipy is required" >&2; exit 2; }

set=$mac/Resources/Assets.xcassets/AppIcon.appiconset
work="$(mktemp -d "${TMPDIR:-/tmp}/abacus-icon.XXXXXX")"
trap 'rm -rf "$work"' EXIT
mkdir -p "$set" "$work/AppIcon.iconset"

python3 -I - "$src" "$mac/Icon/AppIcon-1024.png" "$set" "$work/AppIcon.iconset" <<'PY'
import json, os, sys
import numpy as np
from PIL import Image, ImageFilter
from scipy import ndimage

src, master_path, appiconset, iconset = sys.argv[1:5]
S = 1024
BODY = 824            # icon shape size on the 1024 canvas
N = 5.0               # superellipse exponent: ~Apple's continuous corner
MASCOT = float(os.environ.get("ICON_MASCOT", "0.80"))  # mascot width as a fraction of the shape
hexrgb = lambda h: np.array([int(h[i:i + 2], 16) for i in (1, 3, 5)], np.float32)

# 1. clean the artwork: keep solid pixels, drop specks, pull the edge in so no halo survives
im = Image.open(src).convert("RGBA")
rgba = np.asarray(im)
solid = rgba[..., 3] >= 204
labels, n = ndimage.label(solid, structure=np.ones((3, 3)))
if n:
    sizes = ndimage.sum(solid, labels, range(1, n + 1))
    keep = np.isin(labels, [i + 1 for i, s in enumerate(sizes) if s >= 3000])
else:
    keep = solid
keep = ndimage.binary_erosion(keep, iterations=2)
alpha = ndimage.gaussian_filter(keep.astype(np.float32), 1.0)
alpha = np.clip((alpha - 0.2) / 0.6, 0, 1)
out = rgba.copy()
out[..., 3] = (alpha * 255).round().astype(np.uint8)
out[out[..., 3] == 0, :3] = 0
art = Image.fromarray(out, "RGBA")
art = art.crop(art.getbbox())
w = round(BODY * MASCOT)
art = art.resize((w, round(w * art.height / art.width)) if art.width >= art.height
                 else (round(w * art.width / art.height), w), Image.LANCZOS)

# 2. squircle mask, supersampled 4x
SS = 4
yy, xx = np.mgrid[0:S * SS, 0:S * SS].astype(np.float32)
a = BODY * SS / 2
r = (np.abs(xx - S * SS / 2 + 0.5) / a) ** N + (np.abs(yy - S * SS / 2 + 0.5) / a) ** N
mask = Image.fromarray(((r <= 1) * 255).astype(np.uint8), "L").resize((S, S), Image.LANCZOS)

# 3. deep diagonal gradient (top-left to bottom-right) with a soft radial glow behind the mascot and a top sheen
t = (np.add.outer(np.arange(S), np.arange(S)) / (2 * (S - 1))).astype(np.float32)[..., None]
top, bot = hexrgb(os.environ.get("ICON_TOP", "#7B4DFF")), hexrgb(os.environ.get("ICON_BOT", "#150F45"))
rgb = top + (bot - top) * t
gy, gx = np.mgrid[0:S, 0:S].astype(np.float32)
glow = np.exp(-(((gx - S / 2) / 330) ** 2 + ((gy - S * 0.52) / 330) ** 2))[..., None]
rgb = rgb + (hexrgb("#FF8AD8") - rgb) * glow * 0.28
sheen = np.clip(1 - (gy - 100) / 330, 0, 1)[..., None] ** 2          # white fading down from the top edge
rgb = rgb + (255 - rgb) * sheen * 0.16
bg = Image.fromarray(np.clip(rgb, 0, 255).round().astype(np.uint8), "RGB").convert("RGBA")
shape = Image.new("RGBA", (S, S), (0, 0, 0, 0))
shape.paste(bg, (0, 0), mask)

# 4. mascot with a faint contact shadow, centered in the shape
pos = ((S - art.width) // 2, (S - art.height) // 2)
sh = Image.new("RGBA", (S, S), (0, 0, 0, 0))
shadow_alpha = art.getchannel("A").point(lambda v: v * 0.45)
sh.paste(Image.new("RGBA", art.size, (10, 5, 40, 255)), (pos[0], pos[1] + 16), shadow_alpha)
sh = sh.filter(ImageFilter.GaussianBlur(14))
shape = Image.alpha_composite(shape, sh)
shape.alpha_composite(art, pos)

# 5. macOS drop shadow under the shape
drop = Image.new("RGBA", (S, S), (0, 0, 0, 0))
drop.paste(Image.new("RGBA", (S, S), (0, 0, 0, 255)), (0, 10), mask.point(lambda v: v * 0.30))
drop = drop.filter(ImageFilter.GaussianBlur(12))
master = Image.alpha_composite(drop, shape)
master.save(os.environ.get("ICON_PREVIEW") or master_path, optimize=False)
if os.environ.get("ICON_PREVIEW"):
    sys.exit(0)

# 6. every macOS size: appiconset (+ Contents.json) and an iconset for iconutil
images = []
for pt in (16, 32, 128, 256, 512):
    for scale in (1, 2):
        px = pt * scale
        suffix = "" if scale == 1 else "@2x"
        master.resize((px, px), Image.LANCZOS).save(f"{appiconset}/icon_{pt}x{pt}{suffix}.png")
        master.resize((px, px), Image.LANCZOS).save(f"{iconset}/icon_{pt}x{pt}{suffix}.png")
        images.append({"filename": f"icon_{pt}x{pt}{suffix}.png", "idiom": "mac",
                       "scale": f"{scale}x", "size": f"{pt}x{pt}"})
with open(f"{appiconset}/Contents.json", "w") as f:
    json.dump({"images": images, "info": {"author": "xcode", "version": 1}}, f, indent=2)
    f.write("\n")
PY

[ -z "${ICON_PREVIEW:-}" ] || exit 0
cat > "$mac/Resources/Assets.xcassets/Contents.json" <<'JSON'
{
  "info" : {
    "author" : "xcode",
    "version" : 1
  }
}
JSON
iconutil -c icns "$work/AppIcon.iconset" -o "$mac/Icon/AppIcon.icns"
echo "wrote $mac/Icon/AppIcon-1024.png, AppIcon.icns and the AppIcon.appiconset"

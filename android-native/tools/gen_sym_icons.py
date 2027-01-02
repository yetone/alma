# /// script
# requires-python = ">=3.10"
# dependencies = ["shapely>=2"]
# ///
"""Generate design/SymIcons.kt from Lucide SVGs (ISC license).

SF Symbols can't ship on Android, so Sym.kt draws Lucide outline glyphs, which
are the closest open set to SF Symbols' regular weight. This script turns the
Lucide SVGs the app needs into Compose ImageVectors.

Regenerate:
    mkdir -p /tmp/lucide && cd /tmp/lucide && npm pack lucide-static && tar xzf lucide-static-*.tgz
    uv run --with shapely python -I android-native/tools/gen_sym_icons.py \
        /tmp/lucide/package/icons \
        android-native/app/src/main/java/me/yetone/alma/design/SymIcons.kt

Icon kinds (see ICONS below):
  "name"          a Lucide icon, stroked as-is.
  Compose(...)    several Lucide icons / raw path strings, optionally scaled,
                  translated or filled, drawn into one glyph.
  Fill(...)       an SF `.fill` variant: `body` elements become a solid shape
                  (sized to the outline's outer edge), `cut` strokes are knocked
                  out of it (even-odd), `keep` elements stay stroked.
"""

from __future__ import annotations

import math
import re
import sys
import xml.etree.ElementTree as ET
from dataclasses import dataclass, field
from pathlib import Path

from shapely.geometry import LineString, MultiPolygon, Point, Polygon
from shapely.ops import unary_union

# Stroke width in the 24-unit viewport. Lucide draws at 2; SF Symbols regular
# reads thinner, so the glyphs are slightly thinned.
STROKE = 1.55
CUT_RADIUS = STROKE / 2 * 1.1  # knock-outs read a touch bolder, like SF fills


# ---------------------------------------------------------------- spec types

@dataclass
class Part:
    icon: str | None = None  # Lucide icon name
    d: str | None = None  # or a raw path string
    elements: list[int] | None = None  # subset of the icon's elements
    scale: float = 1.0
    tx: float = 0.0
    ty: float = 0.0
    fill: bool = False  # fill without stroke (small solid marks)


@dataclass
class Compose:
    parts: list[Part]


@dataclass
class Fill:
    icon: str
    body: list[int] = field(default_factory=list)
    cut: list[int] = field(default_factory=list)
    keep: list[int] = field(default_factory=list)
    silhouette: list[int] = field(default_factory=list)  # fill the outline of these strokes
    cut_d: list[str] = field(default_factory=list)  # extra knock-out strokes
    cut_radius: float = CUT_RADIUS


# Kotlin property name -> spec. Sym.kt maps SF names onto these.
ICONS: dict[str, object] = {
    "X": "x",
    "CircleX": "circle-x",
    "CircleXFill": Fill("circle-x", body=[0], cut=[1, 2]),
    "Check": "check",
    "CircleCheck": "circle-check",
    "CircleCheckFill": Fill("circle-check", body=[0], cut=[1]),
    "Folder": "folder",
    "FolderFill": Fill("folder", body=[0]),
    "FolderPlus": "folder-plus",
    "FolderQuestion": Compose([
        Part("folder"),
        Part("circle-help", elements=[1, 2], scale=0.6, tx=12 - 12 * 0.6, ty=12.6 - 12 * 0.6),
    ]),
    "Wifi": "wifi",
    "WifiOff": "wifi-off",
    "Plus": "plus",
    "SquarePlus": "square-plus",
    "Minus": "minus",
    "Pencil": "pencil",
    "PencilLine": "pencil-line",
    "PencilOff": "pencil-off",
    "SquarePen": "square-pen",
    "ChevronRight": "chevron-right",
    "ChevronLeft": "chevron-left",
    "ChevronDown": "chevron-down",
    "ChevronUp": "chevron-up",
    "CodeXml": "code-xml",
    "RotateCw": "rotate-cw",
    "Trash": "trash",
    "Share": "share",
    "Sparkle": "sparkle",
    "Sparkles": "sparkles",
    # iOS sparkles.rectangle.stack: a rounded card with a sparkle, two stacked
    # edges above it.
    # Traced from SF's sparkles.rectangle.stack on iOS 26 (toolbar size):
    # two bars, a 2pt-stroke card, a big concave sparkle up-right of centre
    # and a small one bottom-left. Solid geometry, even-odd.
    "SparklesRectangleStack": Compose([
        Part(d=(
            "M6.46 1L18.01 1A0.62 0.62 0 0 1 18.63 1.62L18.63 1.63A0.62 0.62 0 0 1 18.01 2.25L6.46 2.25A0.62 0.62 0 0 1 5.84 1.63L5.84 1.62A0.62 0.62 0 0 1 6.46 1Z"
            "M4.43 3.65L19.57 3.65A0.62 0.62 0 0 1 20.19 4.27L20.19 4.28A0.62 0.62 0 0 1 19.57 4.9L4.43 4.9A0.62 0.62 0 0 1 3.81 4.28L3.81 4.27A0.62 0.62 0 0 1 4.43 3.65Z"
            "M4.08 6.77L20.08 6.77A2.6 2.6 0 0 1 22.68 9.37L22.68 20.39A2.6 2.6 0 0 1 20.08 22.99L4.08 22.99A2.6 2.6 0 0 1 1.48 20.39L1.48 9.37A2.6 2.6 0 0 1 4.08 6.77Z"
            "M4.35 8.48L19.81 8.48A1 1 0 0 1 20.81 9.48L20.81 20.11A1 1 0 0 1 19.81 21.11L4.35 21.11A1 1 0 0 1 3.35 20.11L3.35 9.48A1 1 0 0 1 4.35 8.48Z"
            "M12.39 9.73Q12.98 13.66 16.91 14.25Q12.98 14.84 12.39 18.77Q11.8 14.84 7.87 14.25Q11.8 13.66 12.39 9.73Z"
            "M8.49 16.44Q8.97 18.14 10.67 18.62Q8.97 19.1 8.49 20.8Q8.01 19.1 6.31 18.62Q8.01 18.14 8.49 16.44Z"
        ), fill=True),
    ]),
    "TriangleAlert": "triangle-alert",
    "TriangleAlertFill": Fill("triangle-alert", body=[0], cut=[1, 2]),
    "CircleAlert": "circle-alert",
    "CircleAlertFill": Fill("circle-alert", body=[0], cut=[1, 2]),
    "MonitorX": "monitor-x",
    "SquareTerminal": "square-terminal",
    "CircleStop": "circle-stop",
    "SquareFill": Fill("square", body=[0]),
    "Layers": "layers",
    "LayersSlash": Compose([Part("layers"), Part(d="m2 2 20 20")]),
    "RectangleSlash": Compose([Part("rectangle-horizontal"), Part(d="m3 3 18 18")]),
    "Images": "images",
    "Image": "image",
    "Film": "film",
    "CircleArrowDown": "circle-arrow-down",
    "Users": "users",
    "CircleUserRound": "circle-user-round",
    "Menu": "menu",
    "Ellipsis": "ellipsis",
    # SF's ellipsis.circle dots are solid discs, ~1.45 of 24 in radius
    # (measured on iOS 26); Lucide's are hairline dots.
    "CircleEllipsis": Compose([
        Part("circle-ellipsis", elements=[0]),
        Part(d="M5.55 12A1.45 1.45 0 1 0 8.45 12A1.45 1.45 0 1 0 5.55 12Z"
               "M10.55 12A1.45 1.45 0 1 0 13.45 12A1.45 1.45 0 1 0 10.55 12Z"
               "M15.55 12A1.45 1.45 0 1 0 18.45 12A1.45 1.45 0 1 0 15.55 12Z", fill=True),
    ]),
    "Clipboard": "clipboard",
    "Copy": "copy",
    "File": "file",
    "FileText": "file-text",
    "FileImage": "file-image",
    "FileArchive": "file-archive",
    "FileQuestion": "file-question-mark",
    "Delete": "delete",
    "ArrowUpDown": "arrow-up-down",
    "ArrowUp": "arrow-up",
    "ArrowDown": "arrow-down",
    "ArrowLeft": "arrow-left",
    "ArrowRight": "arrow-right",
    "CircleArrowUpFill": Fill("circle-arrow-up", body=[0], cut=[1, 2]),
    "ArrowUpRight": "arrow-up-right",
    "Redo2": "redo-2",
    "Undo2": "undo-2",
    "Maximize2": "maximize-2",
    "AudioWaveform": "audio-waveform",
    "Quote": "quote",
    "TextQuote": "text-quote",
    "ListIndentIncrease": "list-indent-increase",
    "MessageSquareText": "message-square-text",
    "MessageSquareTextFill": Fill("message-square-text", body=[0], cut=[1, 2, 3]),
    "TextAlignStart": "text-align-start",
    "TextAlignJustify": "text-align-justify",
    "Star": "star",
    "StarFill": Fill("star", body=[0]),
    "Compass": "compass",
    "Globe": "globe",
    "CornerDownLeft": "corner-down-left",
    "FoldVertical": "fold-vertical",
    "TextSearch": "text-search",
    "Search": "search",
    "ScanQrCode": "scan-qr-code",
    "CirclePause": "circle-pause",
    "CirclePauseFill": Fill("circle-pause", body=[0], cut=[1, 2]),
    "SendFill": Fill("send", body=[0], cut=[1]),
    # The hand is drawn as open strokes: fill its silhouette, then knock the
    # finger gaps back out.
    "HandFill": Fill("hand", silhouette=[0, 1, 2, 3],
                     cut_d=["M10 4.3V10.5", "M14 4.3V10", "M18 6.3V11"], cut_radius=0.55),
    "Settings": "settings",
    "Cpu": "cpu",
    "Clock": "clock",
    "Calendar": "calendar",
    "TextCursorInput": "text-cursor-input",
    "Camera": "camera",
    "CameraFill": Fill("camera", body=[0], cut=[1]),
    "MessageCircle": "message-circle",
    "MessagesSquare": "messages-square",
    "AtSign": "at-sign",
    "Monitor": "monitor",
    "Laptop": "laptop",
    "LockFill": Fill("lock", body=[0], keep=[1]),
    "RotateCwSquare": "rotate-cw-square",
    "Keyboard": "keyboard",
    "KeyboardHide": Compose([
        Part("keyboard", scale=0.8, tx=12 - 12 * 0.8, ty=-0.9),
        Part(d="m9 19.5 3 2.5 3-2.5"),
    ]),
    "Mic": "mic",
    "MicFill": Fill("mic", body=[2], keep=[0, 1]),
    "Info": "info",
    "Crosshair": "crosshair",
    "Server": "server",
    "WandSparkles": "wand-sparkles",
    "Flag": "flag",
    "List": "list",
    "Plug": "plug",
    "Brain": "brain",
    "ListChecks": "list-checks",
    "Package": "package",
    "Mail": "mail",
    "Signpost": "signpost",
    "Diamond": "diamond",
    "Paperclip": "paperclip",
    "Book": "book",
    "Puzzle": "puzzle",
    "Wrench": "wrench",
    "Circle": "circle",
    "CircleDotDashed": "circle-dot-dashed",
    "Target": "target",
    "RectangleHorizontal": "rectangle-horizontal",
    "PanelLeft": "panel-left",
    "LineSquiggle": "line-squiggle",
    "Paintbrush": "paintbrush",
    "SquareDashed": "square-dashed",
    "ArrowDownToLine": "arrow-down-to-line",
    "PenLine": "pen-line",
    "Square": "square",
    "SquareCheckFill": Fill("square-check", body=[0], cut=[1]),
    "Braces": "braces",
    "Command": "command",
    "ALargeSmall": "a-large-small",
    "MoveHorizontal": "move-horizontal",
    "FoldHorizontal": "fold-horizontal",
    "ChevronsUpDown": "chevrons-up-down",
    "ChevronsDownUp": "chevrons-down-up",
    "MessageCircleWarning": "message-circle-warning",
    "CircleHelp": "circle-help",
    "MessagesSquareFill": Fill("messages-square", body=[0], keep=[1]),
    "MessageSquareCheck": "message-square-check",
    "MessageCircleMore": "message-circle-more",
}


# ---------------------------------------------------------------- SVG -> path

def fmt(v: float) -> str:
    s = f"{v:.3f}".rstrip("0").rstrip(".")
    return "0" if s in ("-0", "") else s


def attr(el, name, default=0.0) -> float:
    v = el.get(name)
    return float(v) if v is not None else default


def element_to_d(el) -> str:
    tag = el.tag.split("}")[-1]
    if tag == "path":
        return el.get("d")
    if tag in ("circle", "ellipse"):
        cx, cy = attr(el, "cx"), attr(el, "cy")
        rx = attr(el, "r") if tag == "circle" else attr(el, "rx")
        ry = attr(el, "r") if tag == "circle" else attr(el, "ry")
        return (f"M{fmt(cx - rx)} {fmt(cy)}a{fmt(rx)} {fmt(ry)} 0 1 0 {fmt(2 * rx)} 0"
                f"a{fmt(rx)} {fmt(ry)} 0 1 0 {fmt(-2 * rx)} 0z")
    if tag == "rect":
        x, y, w, h = attr(el, "x"), attr(el, "y"), attr(el, "width"), attr(el, "height")
        rx_s, ry_s = el.get("rx"), el.get("ry")
        rx = float(rx_s) if rx_s is not None else (float(ry_s) if ry_s is not None else 0.0)
        ry = float(ry_s) if ry_s is not None else rx
        rx, ry = min(rx, w / 2), min(ry, h / 2)
        if rx <= 0 or ry <= 0:
            return f"M{fmt(x)} {fmt(y)}h{fmt(w)}v{fmt(h)}h{fmt(-w)}z"
        a = lambda dx, dy: f"a{fmt(rx)} {fmt(ry)} 0 0 1 {fmt(dx)} {fmt(dy)}"
        return (f"M{fmt(x + rx)} {fmt(y)}h{fmt(w - 2 * rx)}{a(rx, ry)}v{fmt(h - 2 * ry)}{a(-rx, ry)}"
                f"h{fmt(-(w - 2 * rx))}{a(-rx, -ry)}v{fmt(-(h - 2 * ry))}{a(rx, -ry)}z")
    if tag == "line":
        return f"M{fmt(attr(el, 'x1'))} {fmt(attr(el, 'y1'))}L{fmt(attr(el, 'x2'))} {fmt(attr(el, 'y2'))}"
    if tag in ("polyline", "polygon"):
        nums = [float(n) for n in re.findall(r"-?(?:\d+\.?\d*|\.\d+)(?:e-?\d+)?", el.get("points"))]
        pts = list(zip(nums[0::2], nums[1::2]))
        d = "M" + "L".join(f"{fmt(px)} {fmt(py)}" for px, py in pts)
        return d + ("z" if tag == "polygon" else "")
    raise ValueError(f"unsupported SVG element <{tag}>")


@dataclass
class Element:
    d: str
    filled: bool  # Lucide's fill="currentColor" dots


def load_icon(icons_dir: Path, name: str) -> list[Element]:
    root = ET.parse(icons_dir / f"{name}.svg").getroot()
    out = []
    for el in root.iter():
        tag = el.tag.split("}")[-1]
        if tag in ("svg", "g", "title", "desc"):
            if tag == "g" or el.get("transform"):
                if el.get("transform"):
                    raise ValueError(f"{name}: transforms unsupported")
            continue
        if el.get("transform"):
            raise ValueError(f"{name}: transforms unsupported")
        out.append(Element(element_to_d(el), el.get("fill") not in (None, "none")))
    return out


# --------------------------------------------- path parsing / normalisation

TOKEN = re.compile(r"[MmLlHhVvCcSsQqTtAaZz]|-?(?:\d+\.?\d*|\.\d+)(?:[eE][-+]?\d+)?")
ARGS = {"M": 2, "L": 2, "H": 1, "V": 1, "C": 6, "S": 4, "Q": 4, "T": 2, "A": 7, "Z": 0}


def tokenize(d: str):
    # arc flags may be packed ("0 011.18 0"); split them out by position.
    i, out = 0, []
    cmd = None
    pos_in_arc = 0
    while i < len(d):
        c = d[i]
        if c.isspace() or c == ",":
            i += 1
            continue
        if c.isalpha():
            out.append(c)
            cmd = c.upper()
            pos_in_arc = 0
            i += 1
            continue
        if cmd == "A" and pos_in_arc % 7 in (3, 4) and c in "01":
            out.append(float(c))
            pos_in_arc += 1
            i += 1
            continue
        m = TOKEN.match(d, i)
        if not m or m.group().isalpha():
            raise ValueError(f"bad path data at {i}: {d!r}")
        out.append(float(m.group()))
        pos_in_arc += 1
        i = m.end()
    return out


def normalize(d: str):
    """Absolute M/L/C/Q/A/Z segments."""
    toks = tokenize(d)
    segs = []
    i = 0
    cx = cy = sx = sy = 0.0
    last_c = last_q = None
    cmd = None
    while i < len(toks):
        t = toks[i]
        if isinstance(t, str):
            cmd = t
            i += 1
            if cmd in "Zz":
                segs.append(("Z",))
                cx, cy = sx, sy
                last_c = last_q = None
                continue
        n = ARGS[cmd.upper()]
        a = toks[i:i + n]
        i += n
        rel = cmd.islower()
        U = cmd.upper()
        ox, oy = (cx, cy) if rel else (0.0, 0.0)
        if U == "M":
            cx, cy = a[0] + ox, a[1] + oy
            sx, sy = cx, cy
            segs.append(("M", cx, cy))
            cmd = "l" if rel else "L"
            last_c = last_q = None
        elif U == "L":
            cx, cy = a[0] + ox, a[1] + oy
            segs.append(("L", cx, cy))
            last_c = last_q = None
        elif U == "H":
            cx = a[0] + (cx if rel else 0)
            segs.append(("L", cx, cy))
            last_c = last_q = None
        elif U == "V":
            cy = a[0] + (cy if rel else 0)
            segs.append(("L", cx, cy))
            last_c = last_q = None
        elif U in ("C", "S"):
            if U == "C":
                x1, y1 = a[0] + ox, a[1] + oy
                x2, y2, x, y = a[2] + ox, a[3] + oy, a[4] + ox, a[5] + oy
            else:
                x1, y1 = (2 * cx - last_c[0], 2 * cy - last_c[1]) if last_c else (cx, cy)
                x2, y2, x, y = a[0] + ox, a[1] + oy, a[2] + ox, a[3] + oy
            segs.append(("C", x1, y1, x2, y2, x, y))
            last_c, last_q = (x2, y2), None
            cx, cy = x, y
        elif U in ("Q", "T"):
            if U == "Q":
                x1, y1, x, y = a[0] + ox, a[1] + oy, a[2] + ox, a[3] + oy
            else:
                x1, y1 = (2 * cx - last_q[0], 2 * cy - last_q[1]) if last_q else (cx, cy)
                x, y = a[0] + ox, a[1] + oy
            segs.append(("Q", x1, y1, x, y))
            last_q, last_c = (x1, y1), None
            cx, cy = x, y
        elif U == "A":
            x, y = a[5] + ox, a[6] + oy
            segs.append(("A", a[0], a[1], a[2], int(a[3]), int(a[4]), x, y))
            cx, cy = x, y
            last_c = last_q = None
    return segs


def transform(segs, s, tx, ty):
    out = []
    for seg in segs:
        k = seg[0]
        if k == "Z":
            out.append(seg)
        elif k == "A":
            out.append(("A", seg[1] * s, seg[2] * s, seg[3], seg[4], seg[5], seg[6] * s + tx, seg[7] * s + ty))
        else:
            v = list(seg[1:])
            out.append((k, *[v[j] * s + (tx if j % 2 == 0 else ty) for j in range(len(v))]))
    return out


def segs_to_d(segs) -> str:
    parts = []
    for seg in segs:
        k = seg[0]
        if k == "A":
            parts.append(f"A{fmt(seg[1])} {fmt(seg[2])} {fmt(seg[3])} {seg[4]} {seg[5]} {fmt(seg[6])} {fmt(seg[7])}")
        else:
            parts.append(k + " ".join(fmt(v) for v in seg[1:]))
    return "".join(parts)


def arc_points(x1, y1, rx, ry, phi_deg, fa, fs, x2, y2):
    if rx == 0 or ry == 0 or (x1 == x2 and y1 == y2):
        return [(x2, y2)]
    phi = math.radians(phi_deg)
    cp, sp = math.cos(phi), math.sin(phi)
    dx, dy = (x1 - x2) / 2, (y1 - y2) / 2
    x1p, y1p = cp * dx + sp * dy, -sp * dx + cp * dy
    rx, ry = abs(rx), abs(ry)
    lam = x1p ** 2 / rx ** 2 + y1p ** 2 / ry ** 2
    if lam > 1:
        rx, ry = rx * math.sqrt(lam), ry * math.sqrt(lam)
    num = rx ** 2 * ry ** 2 - rx ** 2 * y1p ** 2 - ry ** 2 * x1p ** 2
    den = rx ** 2 * y1p ** 2 + ry ** 2 * x1p ** 2
    co = math.sqrt(max(0.0, num / den)) * (-1 if fa == fs else 1)
    cxp, cyp = co * rx * y1p / ry, -co * ry * x1p / rx
    ccx = cp * cxp - sp * cyp + (x1 + x2) / 2
    ccy = sp * cxp + cp * cyp + (y1 + y2) / 2

    def ang(ux, uy, vx, vy):
        a = math.atan2(ux * vy - uy * vx, ux * vx + uy * vy)
        return a

    t1 = ang(1, 0, (x1p - cxp) / rx, (y1p - cyp) / ry)
    dt = ang((x1p - cxp) / rx, (y1p - cyp) / ry, (-x1p - cxp) / rx, (-y1p - cyp) / ry)
    if not fs and dt > 0:
        dt -= 2 * math.pi
    elif fs and dt < 0:
        dt += 2 * math.pi
    n = max(4, int(abs(dt) * max(rx, ry) / 0.15))
    pts = []
    for k in range(1, n + 1):
        t = t1 + dt * k / n
        px, py = rx * math.cos(t), ry * math.sin(t)
        pts.append((cp * px - sp * py + ccx, sp * px + cp * py + ccy))
    return pts


def flatten(segs):
    """-> list of (points, closed) subpaths."""
    subs = []
    pts = []
    closed = False
    cx = cy = 0.0
    for seg in segs:
        k = seg[0]
        if k == "M":
            if len(pts) > 0:
                subs.append((pts, closed))
            pts, closed = [(seg[1], seg[2])], False
            cx, cy = seg[1], seg[2]
        elif k == "L":
            pts.append((seg[1], seg[2]))
            cx, cy = seg[1], seg[2]
        elif k == "C":
            x1, y1, x2, y2, x, y = seg[1:]
            n = max(4, int(math.dist((cx, cy), (x, y)) / 0.15) + 4)
            for j in range(1, n + 1):
                t = j / n
                u = 1 - t
                pts.append((u ** 3 * cx + 3 * u * u * t * x1 + 3 * u * t * t * x2 + t ** 3 * x,
                            u ** 3 * cy + 3 * u * u * t * y1 + 3 * u * t * t * y2 + t ** 3 * y))
            cx, cy = x, y
        elif k == "Q":
            x1, y1, x, y = seg[1:]
            n = max(4, int(math.dist((cx, cy), (x, y)) / 0.15) + 4)
            for j in range(1, n + 1):
                t = j / n
                u = 1 - t
                pts.append((u * u * cx + 2 * u * t * x1 + t * t * x, u * u * cy + 2 * u * t * y1 + t * t * y))
            cx, cy = x, y
        elif k == "A":
            pts.extend(arc_points(cx, cy, *seg[1:]))
            cx, cy = seg[6], seg[7]
        elif k == "Z":
            closed = True
            if pts:
                cx, cy = pts[0]
    if pts:
        subs.append((pts, closed))
    return subs


# --------------------------------------------------------------- geometry ops

def stroke_shape(d: str, radius: float):
    shapes = []
    for pts, closed in flatten(normalize(d)):
        if closed and len(pts) >= 3:
            shapes.append(Polygon(pts).exterior.buffer(radius, quad_segs=8))
        elif len(pts) == 1 or all(math.dist(p, pts[0]) < 1e-6 for p in pts):
            shapes.append(Point(pts[0]).buffer(radius, quad_segs=8))
        else:
            shapes.append(LineString(pts).buffer(radius, quad_segs=8))
    return unary_union(shapes)


def solid_shape(d: str):
    """The filled interior plus the outer half of its outline stroke."""
    shapes = []
    for pts, closed in flatten(normalize(d)):
        if len(pts) >= 3:
            shapes.append(Polygon(pts).buffer(0))
        shapes.append(LineString(pts + ([pts[0]] if closed else [])).buffer(STROKE / 2, quad_segs=8))
    return unary_union(shapes)


def polygons(geom):
    if isinstance(geom, Polygon):
        return [geom]
    if isinstance(geom, MultiPolygon):
        return list(geom.geoms)
    return [g for g in getattr(geom, "geoms", []) if isinstance(g, Polygon)]


def ring_d(coords) -> str:
    coords = list(coords)[:-1]
    return "M" + "L".join(f"{fmt(x)} {fmt(y)}" for x, y in coords) + "Z"


def geom_to_d(geom) -> str:
    geom = geom.simplify(0.02, preserve_topology=True)
    out = []
    for p in polygons(geom):
        out.append(ring_d(p.exterior.coords))
        for r in p.interiors:
            out.append(ring_d(r.coords))
    return "".join(out)


# ------------------------------------------------------------------ building

def build(spec, icons_dir: Path):
    """-> list of (kind, d) where kind in stroke / strokefill / fill."""
    out = []
    if isinstance(spec, str):
        spec = Compose([Part(spec)])
    if isinstance(spec, Compose):
        for part in spec.parts:
            if part.d is not None:
                els = [Element(part.d, False)]
            else:
                els = load_icon(icons_dir, part.icon)
                if part.elements is not None:
                    els = [els[i] for i in part.elements]
            for el in els:
                # always re-emit normalised absolute data: Lucide packs arc
                # flags ("0 011.18 0"), which Android path parsers mishandle
                d = segs_to_d(transform(normalize(el.d), part.scale, part.tx, part.ty))
                kind = "fill" if part.fill else ("strokefill" if el.filled else "stroke")
                out.append((kind, d))
        return out
    if isinstance(spec, Fill):
        els = load_icon(icons_dir, spec.icon)
        body = unary_union([solid_shape(els[i].d) for i in spec.body]) if spec.body else None
        if spec.silhouette:
            outline = unary_union([stroke_shape(els[i].d, STROKE / 2) for i in spec.silhouette])
            sil = unary_union([Polygon(p.exterior) for p in polygons(outline)])
            body = sil if body is None else unary_union([body, sil])
        cuts = [stroke_shape(els[i].d, spec.cut_radius) for i in spec.cut]
        cuts += [stroke_shape(d, spec.cut_radius) for d in spec.cut_d]
        if cuts:
            body = body.difference(unary_union(cuts))
        out.append(("fill", geom_to_d(body)))
        for i in spec.keep:
            out.append(("strokefill" if els[i].filled else "stroke", segs_to_d(normalize(els[i].d))))
        return out
    raise TypeError(spec)


HEADER = """\
// GENERATED FILE - do not edit by hand.
//
// Lucide icons (https://lucide.dev, ISC license, Copyright (c) Lucide
// Contributors) converted to Compose ImageVectors; Sym.kt maps SF Symbol names
// onto them. SF `.fill` variants are composed from the outlines (solid body
// with knocked-out marks). Regenerate with
//   uv run --with shapely python -I android-native/tools/gen_sym_icons.py <lucide-static>/icons <this file>
// (see the script's docstring for the full steps).

package me.yetone.alma.design

import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.PathFillType
import androidx.compose.ui.graphics.SolidColor
import androidx.compose.ui.graphics.StrokeCap
import androidx.compose.ui.graphics.StrokeJoin
import androidx.compose.ui.graphics.vector.ImageVector
import androidx.compose.ui.graphics.vector.addPathNodes
import androidx.compose.ui.unit.dp

/** Stroke width in the 24-unit viewport (Lucide draws at 2; SF regular reads thinner). */
internal const val SYM_STROKE = %(stroke)sf

private val Ink = SolidColor(Color.Black)

private inline fun icon(name: String, build: ImageVector.Builder.() -> Unit): ImageVector =
    ImageVector.Builder(
        name = name,
        defaultWidth = 24.dp,
        defaultHeight = 24.dp,
        viewportWidth = 24f,
        viewportHeight = 24f,
    ).apply(build).build()

/** Outline stroke, Lucide style. */
private fun ImageVector.Builder.s(d: String) {
    addPath(addPathNodes(d), stroke = Ink, strokeLineWidth = SYM_STROKE, strokeLineCap = StrokeCap.Round, strokeLineJoin = StrokeJoin.Round)
}

/** Stroked and filled (Lucide's solid dots). */
private fun ImageVector.Builder.sf(d: String) {
    addPath(addPathNodes(d), fill = Ink, stroke = Ink, strokeLineWidth = SYM_STROKE, strokeLineCap = StrokeCap.Round, strokeLineJoin = StrokeJoin.Round)
}

/** Solid shape; holes are even-odd knock-outs. */
private fun ImageVector.Builder.f(d: String) {
    addPath(addPathNodes(d), fill = Ink, pathFillType = PathFillType.EvenOdd)
}

/** Built lazily, so only the glyphs a screen draws are ever parsed. */
internal object SymIcons {
"""


def main():
    icons_dir, out_path = Path(sys.argv[1]), Path(sys.argv[2])
    lines = [HEADER % {"stroke": fmt(STROKE)}]
    for prop, spec in ICONS.items():
        ops = build(spec, icons_dir)
        # merge consecutive strokes into one path: fewer draw calls
        merged = []
        for kind, d in ops:
            if merged and merged[-1][0] == kind == "stroke":
                merged[-1] = (kind, merged[-1][1] + d)
            else:
                merged.append((kind, d))
        fn = {"stroke": "s", "strokefill": "sf", "fill": "f"}
        body = "; ".join(f'{fn[k]}("{d}")' for k, d in merged)
        name = spec if isinstance(spec, str) else prop
        lines.append(f'    val {prop}: ImageVector by lazy {{ icon("{name}") {{ {body} }} }}\n')
    lines.append("}\n")
    out_path.write_text("".join(lines))
    print(f"wrote {len(ICONS)} icons to {out_path}")


if __name__ == "__main__":
    main()

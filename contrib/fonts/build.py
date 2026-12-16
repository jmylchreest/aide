"""Build AIDE Dots with Python 3.10+, fontTools and woff2_compress."""

from pathlib import Path
import json
import subprocess
import unicodedata
from fontTools.fontBuilder import FontBuilder
from fontTools.pens.ttGlyphPen import TTGlyphPen
from fontTools.agl import UV2AGL
from fontTools.pens.transformPen import TransformPen
from fontTools.ttLib import TTFont

HERE = Path(__file__).resolve().parent
LICENSE = (HERE.parents[1] / "LICENSE").read_text()
COPYRIGHT = LICENSE.splitlines()[2]
# Preset, width and height on the 100-unit grid. Vertical clearance
# compensates for rows merging at fractional pixel boundaries.
WEIGHTS = {
    "Light": (300, 72, 68),
    "Regular": (400, 78, 72),
    "Medium": (500, 84, 76),
    "SemiBold": (600, 88, 79),
    "Bold": (700, 92, 82),
}
SHAPES = {
    "Round": None,
    "Soft": 29,
    "Square": 19,
    "Crisp": 9,
    "Split": None,
    "Chisel": 0,
    "Flare": None,
}

# Each byte encodes a five-column row, most significant occupied bit first.
rows = {}
for letters, patterns in [
    (
        "ABCDEFGHIJKLMNOPQRSTUVWXYZ",
        """0e1111111f1111 1e11111e11111e 0f10101010100f 1e11111111111e 1f10101e10101f 1f10101e101010
0f10101711110f 1111111f111111 0e04040404040e 0702020202120c 11121418141211 1010101010101f 111b1515111111
11191915131311 0e11111111110e 1e11111e101010 0e11111115120d 1e11111e141211 0f10100e01011e 1f040404040404
1111111111110e 111111110a0a04 1111111515150a 11110a040a1111 11110a04040404 1f01020408101f""",
    ),
    (
        "abcdefghijklmnopqrstuvwxyz",
        """00000e010f110f 10101e1111111e 00000f1010100f 01010f1111110f 00000e111f100e 0608081e080808
00000f11110f010e 10101e11111111 04000c0404040e 02000602020202120c 10101214181412 0c04040404040e
00001a15151515 00001e11111111 00000e1111110e 00001e1111111e1010 00000f1111110f0101 00001619101010
00000f100e011e 08081e08080806 0000111111110f 00001111110a04 0000111115150a 0000110a040a11 00001111110f010e 00001f0204081f""",
    ),
    (
        "0123456789",
        "0e11131519110e 040c040404040e 0e11010204081f 1e01010601011e 02060a121f0202 1f101e0101110e 0608101e11110e 1f010204080808 0e11110e11110e 0e11110f01020c",
    ),
    (
        " !\"#$%&'()*+,-./",
        "00 04040404040004 0a0a0a 0a0a1f0a1f0a0a 040f140e051e04 19190204081313 0c12140815120d 040408 02040808080402 08040202020408 00150e1f0e15 0004041f040400 0000000000040408 0000001f 00000000000404 01010204081010",
    ),
    (
        ":;<=>?@",
        "000404000404 00040400040408 01020408040201 00001f001f 10080402040810 0e110102040004 0e11151716100f",
    ),
    (
        "[\\]^_`{|}~",
        "0e08080808080e 10100804020101 0e02020202020e 040a11 0000000000001f 080402 06040408040406 04040404040404 0c04040204040c 0000081502",
    ),
]:
    for char, pattern in zip(letters, patterns.split(), strict=True):
        rows[char] = list(bytes.fromhex(pattern))
assert set(rows) == set(map(chr, range(32, 127)))
# Distinguish typewriter quotes from directional quotation marks at display sizes.
charset = {
    **rows,
    "'": [4, 4, 4],
    "‘": [2, 4, 4],
    "’": [4, 4, 8],
    "“": [9, 18, 18],
    "”": [9, 9, 18],
    "…": [0] * 6 + [21],
    "–": [0, 0, 0, 14],
    "—": [0, 0, 0, 31],
    "−": [0, 0, 0, 31],
    "‑": [0, 0, 0, 14],
    "·": [0, 0, 0, 4],
    "•": [0, 0, 4, 14, 4],
    "→": [0, 4, 2, 31, 2, 4],
    "←": [0, 4, 8, 31, 8, 4],
    "×": [0, 17, 10, 4, 10, 17],
    "÷": [0, 4, 0, 31, 0, 4],
    "±": [0, 4, 14, 4, 0, 14],
    " ": [0],
}


# Connect the same central row and column for every branch of a file tree.
for char, arms in {
    "─": "lr",
    "│": "ud",
    "┌": "rd",
    "┐": "ld",
    "└": "ru",
    "┘": "lu",
    "├": "urd",
    "┤": "uld",
    "┬": "lrd",
    "┴": "lru",
    "┼": "lrud",
    "╴": "l",
    "╵": "u",
    "╶": "r",
    "╷": "d",
}.items():
    mask = [4 if ("u" if y < 3 else "d") in arms else 0 for y in range(9)]
    mask[3] = 4 | (24 if "l" in arms else 0) | (3 if "r" in arms else 0)
    charset[char] = mask

charset.update(
    {
        "↑": [4, 14, 21, 4, 4, 4, 4],
        "↓": [4, 4, 4, 4, 21, 14, 4],
        "↗": [0, 15, 3, 5, 9, 16],
        "↘": [0, 16, 9, 5, 3, 15],
        "↙": [0, 1, 18, 20, 24, 30],
        "↖": [0, 30, 24, 20, 18, 1],
        "↔": [0, 0, 10, 31, 10],
        "↕": [4, 14, 4, 4, 4, 14, 4],
        "↵": [0, 1, 5, 9, 31, 8, 4],
        "⇒": [0, 2, 31, 0, 31, 2],
        "✓": [0, 1, 1, 2, 18, 12, 4],
        "✗": [0, 17, 10, 4, 10, 17],
        "⚠": [4, 10, 10, 21, 17, 21, 31],
        "⚒": [10, 27, 17, 10, 4, 10, 17],
        "‼": [10, 10, 10, 10, 10, 0, 10],
        "▸": [0, 0, 8, 12, 8],
        "▶": [16, 24, 28, 30, 28, 24, 16],
        "◀": [1, 3, 7, 15, 7, 3, 1],
        "▲": [0, 4, 4, 14, 14, 31],
        "▼": [0, 31, 14, 14, 4, 4],
        "●": [0, 14, 31, 31, 31, 14],
        "○": [0, 14, 17, 17, 17, 14],
        "■": [0, 31, 31, 31, 31, 31],
        "□": [0, 31, 17, 17, 17, 31],
        "☑": [31, 17, 17, 19, 21, 25, 31],
        "☐": [31, 17, 17, 17, 17, 17, 31],
        "⊂": [0, 15, 16, 16, 16, 15],
        "⊃": [0, 30, 1, 1, 1, 30],
        "≤": [1, 6, 24, 6, 1, 0, 31],
        "≥": [16, 12, 3, 12, 16, 0, 31],
        "≠": [1, 2, 31, 4, 31, 8, 16],
        "≈": [0, 9, 22, 0, 9, 22],
        "∞": [0, 0, 10, 21, 10],
        "≡": [0, 31, 0, 31, 0, 31],
        "¡": [0, 0, 4, 0, 4, 4, 4, 4, 4],
        "¿": [0, 4, 0, 4, 8, 16, 17, 14],
        "¢": [4, 15, 20, 20, 20, 15, 4],
        "£": [6, 9, 8, 30, 8, 8, 31],
        "¤": [0, 17, 14, 10, 14, 17],
        "¥": [17, 10, 4, 31, 4, 31, 4],
        "€": [7, 8, 30, 8, 30, 8, 7],
        "¦": [4, 4, 4, 0, 4, 4, 4],
        "§": [7, 8, 14, 17, 14, 1, 14],
        "¨": [10],
        "©": [14, 17, 21, 25, 21, 17, 14],
        "ª": [12, 4, 12, 0, 14],
        "«": [0, 0, 5, 10, 20, 10, 5],
        "»": [0, 0, 20, 10, 5, 10, 20],
        "¬": [0, 0, 0, 31, 1, 1],
        "\u00ad": rows["-"],
        "®": [14, 17, 29, 25, 21, 17, 14],
        "¯": [31],
        "°": [4, 10, 4],
        "²": [12, 4, 8, 12],
        "³": [12, 4, 12, 4, 12],
        "´": [2, 4],
        "µ": [0, 0, 17, 17, 17, 19, 29, 16, 16],
        "¶": [15, 30, 30, 14, 6, 6, 6],
        "¸": [0] * 7 + [4, 8],
        "¹": [4, 12, 4, 14],
        "º": [14, 10, 14, 0, 14],
        "¼": [17, 18, 20, 10, 23, 1, 1],
        "½": [17, 18, 20, 11, 17, 2, 3],
        "¾": [25, 10, 28, 10, 23, 1, 1],
        "Æ": [15, 20, 20, 31, 20, 20, 23],
        "æ": [0, 0, 26, 5, 31, 20, 15],
        "Ð": [14, 9, 9, 29, 9, 9, 14],
        "ð": [10, 4, 10, 15, 17, 17, 14],
        "Ø": [15, 19, 21, 21, 21, 25, 30],
        "ø": [0, 0, 15, 19, 21, 25, 30],
        "Þ": [16, 30, 17, 17, 30, 16, 16],
        "þ": [16, 16, 30, 17, 17, 17, 30, 16, 16],
        "ß": [12, 18, 18, 28, 18, 17, 22],
        "Œ": [15, 20, 20, 23, 20, 20, 15],
        "œ": [0, 0, 10, 21, 23, 20, 11],
        "Ç": rows["C"] + [4, 8],
        "ç": rows["c"] + [4, 8],
    }
)

# Fit accents over capitals and lowercase letters without shifting the baseline.
offsets = {}
for letters, accent in [
    ("ÀÈÌÒÙàèìòù", [8, 4]),
    ("ÁÉÍÓÚÝáéíóúý", [2, 4]),
    ("ÂÊÎÔÛâêîôû", [4, 10]),
    ("ÃÑÕãñõ", [9, 22]),
    ("ÄËÏÖÜŸäëïöüÿ", [10, 0]),
    ("Åå", [4, 10, 4]),
    ("ŠŽšž", [10, 4]),
]:
    for letter in letters:
        base = unicodedata.normalize("NFD", letter)[0]
        body = rows[base] if base.isupper() else rows[base][2:]
        charset[letter] = accent + [0] + body
        offsets[letter] = len(accent) + 1 - (0 if base.isupper() else 2)

assert set(map(chr, range(160, 256))) <= charset.keys()


def finish(name, cells):
    """Complete stepped shoulders before tapering free ends."""
    if len(name) != 1 or not name.isalpha():
        return {}
    if name == "D":
        # Clipping the stem corners gives D the same outline as O.
        return {(4, 0): (-1, 1), (4, 6): (-1, -1)}
    cuts = {}
    # A shoulder links a horizontal run to a vertical one. Keep the open
    # counters of diagonal letters like K and X clear.
    for x in range(5):
        for y in range(9):
            if (x, y) in cells:
                continue
            for u, v in ((1, 1), (-1, 1), (1, -1), (-1, -1)):
                run = {(x + u, y), (x + 2 * u, y), (x, y + v), (x, y + 2 * v)}
                if (
                    run <= cells
                    and not {(x + u, y + v), (x - u, y), (x, y - v)} & cells
                ):
                    cuts[x, y] = (u, v)
    if name == "a":
        # The bowl is only three rows high, with a one-cell vertical side.
        cuts.update({(0, 4): (1, 1), (0, 6): (1, -1)})
    filled = cells | cuts.keys()
    for x, y in cells:
        neighbours = [
            (u, v)
            for u, v in ((1, 0), (-1, 0), (0, 1), (0, -1))
            if (x + u, y + v) in filled
        ]
        if len(neighbours) == 1:
            u, v = neighbours[0]
            if any(
                (x + i, y + j) in filled and i * u + j * v < 0
                for i in (-1, 1)
                for j in (-1, 1)
            ):
                continue
            # The long edge sits flush against the rest of the stroke.
            cuts[x, y] = (u or -v, v or -u)
        elif len(neighbours) == 2:
            u, v = map(sum, zip(*neighbours))
            if u and v and (x - u, y - v) not in filled:
                cuts[x, y] = (u, v)
    return cuts


def points(mask, width):
    return [
        (x, y)
        for y, row in enumerate(mask)
        for x in range(width)
        if row & (1 << (width - 1 - x))
    ]


def dot(p, x, y, r=42):
    k = round(r * 0.4142)
    p.moveTo((x, y + r))
    for a, b, c in [(r, 0, 1), (0, -r, 2), (-r, 0, 3), (0, r, 4)]:
        controls = [
            [(k, r), (r, k)],
            [(r, -k), (k, -r)],
            [(-k, -r), (-r, -k)],
            [(-r, k), (-k, r)],
        ][c - 1]
        p.qCurveTo(*[(x + u, y + v) for u, v in controls], (x + a, y + b))
    p.closePath()


def tile(p, x, y, radius, r):
    # Keep the centre, pitch and outer edges fixed for a fair shape comparison.
    if not radius:
        p.moveTo((x - r, y + r))
        for pt in [(x + r, y + r), (x + r, y - r), (x - r, y - r)]:
            p.lineTo(pt)
        p.closePath()
        return
    a = r - radius
    k = round(radius * 0.4142)
    p.moveTo((x - a, y + r))
    for u, v in [(1, 0), (0, -1), (-1, 0), (0, 1)]:

        def pt(i, j):
            return x + i * u - j * v, y + i * v + j * u

        p.lineTo(pt(a, r))
        p.qCurveTo(pt(a + k, r), pt(r, a + k), pt(r, a))
    p.closePath()


def triangles(p, x, y, r):
    # The diagonal channel is about 9% of the cell width.
    d = round(0.26 * r)
    for sign in (1, -1):
        pts = [(-r, -r), (-r, r - d), (r - d, -r)]

        for j, (u, v) in enumerate(pts):
            (p.lineTo if j else p.moveTo)((x + u * sign, y + v * sign))
        p.closePath()


def wedge(p, x, y, r, direction):
    # Design rows run downwards, TrueType contours run clockwise in y-up space.
    u, v = direction
    pts = [(u, -v), (-u, -v), (u, v)]
    if u * v > 0:
        pts.reverse()
    for j, (a, b) in enumerate(pts):
        (p.lineTo if j else p.moveTo)((x + r * a, y + r * b))
    p.closePath()


def punctuation(p, name, shape, radius, half):
    # A pair of grid cells merges into a vertical stroke at text sizes.
    # Give stops a square footprint, with room for a descending comma tail.
    r = half + 23

    def stop(x, y, size):
        if shape == "Round":
            dot(p, x, y, size)
        else:
            tile(p, x, y, round(size * (radius or 0) / 42), size)

    if name == "ellipsis":
        for x in (108, 308, 508):
            stop(x, 70, r - 9)
        return 108 - r + 9
    if name in ("colon", "semicolon"):
        stop(308, 412, r)
    if name in ("comma", "semicolon"):
        p.moveTo((308 - r, 70 + r))
        p.lineTo((308 + r, 70 + r))
        p.lineTo((308 + r, 70 - r))
        p.lineTo((308 - r, -108))
        p.lineTo((308 - r, -56))
        p.lineTo((308, 70 - r))
        p.lineTo((308 - r, 70 - r))
        p.closePath()
    else:
        stop(308, 70, r)
    return 308 - r


def build(shape, style):
    weight, width, height = WEIGHTS[style]
    half = width // 2
    radius = SHAPES[shape]
    family = f"AIDE Dots {shape}"
    full = f"{family} {style}"
    ps = f"AIDEDots{shape}-{style}"
    fb = FontBuilder(1000, isTTF=True)
    names = {ord(c): UV2AGL.get(ord(c), f"uni{ord(c):04X}") for c in sorted(charset)}
    fb.setupGlyphOrder([".notdef", *names.values()])
    fb.setupCharacterMap(names)
    shift = {names[ord(c)]: n for c, n in offsets.items()}
    glyphs = {}
    metrics = {}
    for name, mask in [(".notdef", [31, 17, 17, 17, 17, 17, 31])] + [
        (names[ord(c)], r) for c, r in charset.items()
    ]:
        p = TTGlyphPen(None)
        if name in ("colon", "semicolon", "period", "comma", "ellipsis"):
            metrics[name] = (616, punctuation(p, name, shape, radius, half))
            glyphs[name] = p.glyph()
            continue
        pts = points(mask, 5)
        cuts = finish(name, set(pts)) if shape in ("Flare", "Chisel") else {}
        for x, y in sorted(set(pts) | cuts.keys()) if cuts else pts:
            cx, cy = x * 100 + 108, 650 - (y - shift.get(name, 0)) * 100
            scale = height / width
            pen = TransformPen(p, (1, 0, 0, scale, 0, cy * (1 - scale)))
            if (x, y) in cuts:
                wedge(pen, cx, cy, half, cuts[x, y])
            elif shape in ("Split", "Flare"):
                triangles(pen, cx, cy, half)
            elif radius is None:
                dot(pen, cx, cy, half)
            else:
                tile(pen, cx, cy, round(radius * half / 42), half)
        glyphs[name] = p.glyph()
        metrics[name] = (
            616,
            min((x * 100 + 108 - half for x, y in set(pts) | cuts.keys()), default=0),
        )
    fb.setupGlyf(glyphs)
    fb.setupHorizontalMetrics(metrics)
    fb.setupHorizontalHeader(ascent=800, descent=-200)

    # Older apps group only the regular/bold pair. Modern ones use IDs 16/17.
    linked = weight in (400, 700)
    fb.setupNameTable(
        dict(
            familyName=family if linked else full,
            styleName=style if linked else "Regular",
            typographicFamily=family,
            typographicSubfamily=style,
            fullName=full,
            psName=ps,
            uniqueFontIdentifier="1.003;AIDE;" + ps,
            version="Version 1.003",
            copyright=COPYRIGHT,
            licenseDescription=LICENSE,
            licenseInfoURL="https://opensource.org/license/mit",
        )
    )
    cap = (height + 1) // 2
    fb.setupOS2(
        usWeightClass=weight,
        fsSelection=32 if weight == 700 else 64 if weight == 400 else 0,
        sTypoAscender=800,
        sTypoDescender=-200,
        usWinAscent=1100,
        usWinDescent=200,
        sCapHeight=650 + cap,
        sxHeight=450 + cap,
    )
    fb.setupPost(isFixedPitch=1)
    fb.setupMaxp()
    head = fb.font["head"]
    head.macStyle = int(weight == 700)
    head.fontRevision = 1.003
    head.created = head.modified = 3850070400
    fb.font.recalcTimestamp = False
    path = HERE / "ttf" / (ps + ".ttf")
    fb.save(path)
    with TTFont(path) as font:
        assert set(font.getBestCmap()) == set(map(ord, charset))
        assert {v[0] for v in font["hmtx"].metrics.values()} == {616}
        assert set(font["glyf"]["D"].coordinates) != set(font["glyf"]["O"].coordinates)
        assert font["glyf"]["colon"].numberOfContours == 2
        assert font["glyf"]["semicolon"].yMin < 0
        assert font["name"].getDebugName(13) == LICENSE
        assert font["OS/2"].usWeightClass == weight
    subprocess.run(
        ["woff2_compress", str(path)],
        check=True,
        stdout=subprocess.PIPE,
        stderr=subprocess.PIPE,
    )
    path.with_suffix(".woff2").replace(HERE / "woff2" / (ps + ".woff2"))
    return f"""@font-face {{
  font-family: "{family}";
  font-weight: {weight};
  font-display: swap;
  src: url("./woff2/{ps}.woff2") format("woff2");
}}
"""


def write_grid():
    """Share the original dot rows and baseline offsets with the web wordmark."""
    grid = {
        "glyphs": {c: bytes(rows).hex() for c, rows in charset.items()},
        "offsets": offsets,
    }
    (HERE / "aide-dots.json").write_text(
        json.dumps(grid, ensure_ascii=False, indent=2) + "\n", encoding="utf-8"
    )


if __name__ == "__main__":
    write_grid()
    for folder in ("ttf", "woff2"):
        (HERE / folder).mkdir(exist_ok=True)
    css = "\n".join(build(shape, style) for shape in SHAPES for style in WEIGHTS)
    (HERE / "aide-dots.css").write_text(css)

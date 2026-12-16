# AIDE Dots

A fixed-width display typeface for wordmarks, short headings and labels. The seven families are Round, Soft, Square, Crisp, Split, Chisel and Flare. Each has 260 characters, including printable ASCII, Latin-1 Supplement, curly quotes, file-tree branches, arrows, status icons and mathematical symbols.

Install the [TrueType files](ttf/) for desktop use. For the web, keep [aide-dots.css](aide-dots.css) beside the [woff2](woff2/) directory and link the stylesheet. Browsers fetch the faces used on the page.

```css
.wordmark {
  font: 700 52px/1.2 "AIDE Dots Square", monospace;
}
```

All weights use the same 616-unit advance. Rows have extra clearance to keep the dots distinct at fractional pixel sizes. For small text, try a lighter weight.

| Weight | CSS | Original spacing | Horizontal gap | Vertical gap |
| --- | ---: | --- | ---: | ---: |
| Light | 300 | Wide | 28% | 32% |
| Regular | 400 | Open | 22% | 28% |
| Medium | 500 | Original | 16% | 24% |
| SemiBold | 600 | Close | 12% | 21% |
| Bold | 700 | Tight | 8% | 18% |

Gaps are measured as a fraction of the distance between adjacent dot centres.

## Build

Run `python3 contrib/fonts/build.py` from the repository root with Python 3.10+, fontTools and the Google WOFF2 command-line tool `woff2_compress` on PATH. The generator writes both formats and the stylesheet.

The fonts and generator use the [repository MIT licence](../../LICENSE). Each font embeds the copyright and licence text in its metadata.

## Pixel Prism

See the [interactive simulator and engine guide](PRISM.md).

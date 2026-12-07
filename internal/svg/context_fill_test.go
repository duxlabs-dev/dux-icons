package svg

import (
"strings"
"testing"

"github.com/duxlabs-dev/dux-icons/internal/color"
)

func TestNormalizeContextPaint(t *testing.T) {
raw := `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16"><style>.a{fill:context-fill;fill-opacity:context-fill-opacity;stroke:context-stroke;stroke-opacity:context-stroke-opacity}</style><path fill="context-fill" fill-opacity="context-fill-opacity" d="M0 0h16v16z"/></svg>`
root, err := ParseSVG([]byte(raw))
if err != nil {
t.Fatalf("ParseSVG: %v", err)
}
NormalizeContextPaint(root)
out, err := InlineSVG(root, color.Slot{Size: 16}, false)
if err != nil {
t.Fatalf("InlineSVG: %v", err)
}
if strings.Contains(strings.ToLower(out), "context-") {
t.Fatalf("expected context-* attributes/styles to be normalized, got: %s", out)
}
if !strings.Contains(out, `fill="#000"`) || !strings.Contains(out, `fill-opacity="1"`) {
t.Fatalf("expected #000 fill and 1 opacity, got: %s", out)
}
}

func TestCleanSymbolicContextFill(t *testing.T) {
raw := `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16"><style>.a{fill:context-fill;fill-opacity:context-fill-opacity;stroke:context-stroke;stroke-opacity:context-stroke-opacity}</style><path fill="context-fill" fill-opacity="context-fill-opacity" d="M0 0h16v16z"/></svg>`
root, err := ParseSVG([]byte(raw))
if err != nil {
t.Fatalf("ParseSVG: %v", err)
}
CleanSymbolic(root)
out, err := InlineSVG(root, color.Slot{Size: 16}, false)
if err != nil {
t.Fatalf("InlineSVG: %v", err)
}
if strings.Contains(strings.ToLower(out), "context-") {
t.Fatalf("expected context-* attributes/styles to be normalized, got: %s", out)
}
if !strings.Contains(out, `fill="#000"`) || !strings.Contains(out, `fill-opacity="1"`) {
t.Fatalf("expected #000 fill and 1 opacity, got: %s", out)
}
}

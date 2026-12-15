package svg

import (
	"strings"
	"testing"

	"github.com/duxlabs-dev/dux-icons/internal/color"
)

func TestNormalizeContextPaint(t *testing.T) {
	raw := `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16"><style>.a{fill:context-fill;fill-opacity:context-fill-opacity;stroke:context-stroke;stroke-opacity:context-stroke-opacity}</style><defs><path id="context-fill-a" d="M0 0h16v16z"/></defs><use href="#context-fill-a" class="context-stroke-icon" style="fill:context-fill;stroke-opacity:context-stroke-opacity" fill="context-fill" fill-opacity="context-fill-opacity"/></svg>`
	root, err := ParseSVG([]byte(raw))
	if err != nil {
		t.Fatalf("ParseSVG: %v", err)
	}
	NormalizeContextPaint(root)
	out, err := InlineSVG(root, color.Slot{Size: 16}, false)
	if err != nil {
		t.Fatalf("InlineSVG: %v", err)
	}
	if !strings.Contains(out, `id="c-context-fill-a"`) || !strings.Contains(out, `href="#c-context-fill-a"`) || !strings.Contains(out, `class="c-context-stroke-icon"`) {
		t.Fatalf("expected non-paint attributes (id/href/class) to remain untouched, got: %s", out)
	}
	if !strings.Contains(out, `fill="#000"`) || !strings.Contains(out, `fill-opacity="1"`) {
		t.Fatalf("expected #000 fill and 1 opacity, got: %s", out)
	}
}

func TestCleanSymbolicContextFill(t *testing.T) {
	raw := `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16"><style>.a{fill:context-fill;fill-opacity:context-fill-opacity;stroke:context-stroke;stroke-opacity:context-stroke-opacity}</style><path id="context-fill-a" class="context-stroke-icon" style="stroke:context-stroke" fill="context-fill" fill-opacity="context-fill-opacity" d="M0 0h16v16z"/></svg>`
	root, err := ParseSVG([]byte(raw))
	if err != nil {
		t.Fatalf("ParseSVG: %v", err)
	}
	CleanSymbolic(root)
	out, err := InlineSVG(root, color.Slot{Size: 16}, false)
	if err != nil {
		t.Fatalf("InlineSVG: %v", err)
	}
	if !strings.Contains(out, `id="c-context-fill-a"`) || !strings.Contains(out, `class="c-context-stroke-icon"`) {
		t.Fatalf("expected non-paint attributes (id/class) to remain untouched, got: %s", out)
	}
	if !strings.Contains(out, `fill="#000"`) || !strings.Contains(out, `fill-opacity="1"`) {
		t.Fatalf("expected #000 fill and 1 opacity, got: %s", out)
	}
}

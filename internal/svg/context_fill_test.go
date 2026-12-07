package svg

import (
	"strings"
	"testing"
)

func TestCleanSymbolicContextFill(t *testing.T) {
	raw := `<svg xmlns="http://www.w3.org/2000/svg"><style>.a{fill:context-fill;fill-opacity:context-fill-opacity;stroke:context-stroke;stroke-opacity:context-stroke-opacity}</style><path fill="context-fill" fill-opacity="context-fill-opacity" d="M0 0h16v16z"/></svg>`
	root, err := Parse(strings.NewReader(raw))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	CleanSymbolic(root)
	out := root.String()
	if strings.Contains(strings.ToLower(out), "context-") {
		t.Fatalf("expected context-* attributes/styles to be normalized, got: %s", out)
	}
	if !strings.Contains(out, `fill="#000"`) || !strings.Contains(out, `fill-opacity="1"`) {
		t.Fatalf("expected #000 fill and 1 opacity, got: %s", out)
	}
}

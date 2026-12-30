package editor

import (
	"testing"
	"time"

	"github.com/egoist/mygo/style"
)

func TestHasherDistinctAndReset(t *testing.T) {
	hashOf := func(fn func(*hasher)) uint64 {
		var h hasher
		h.reset()
		fn(&h)
		return h.sum()
	}

	// Resetting reproduces the exact same hash.
	h := newHasher()
	h.int(42)
	h.str("hello")
	h.bool(true)
	first := h.sum()
	h.reset()
	h.int(42)
	h.str("hello")
	h.bool(true)
	if second := h.sum(); second != first {
		t.Fatalf("reset hash mismatch: got %x, want %x", second, first)
	}

	// Order sensitivity for scalars.
	if a, b := hashOf(func(h *hasher) { h.int(1); h.int(2) }), hashOf(func(h *hasher) { h.int(2); h.int(1) }); a == b {
		t.Fatalf("swapped ints collided: %x", a)
	}

	// Adjacent string boundaries and empty strings do not collide.
	if a, b := hashOf(func(h *hasher) { h.str("ab"); h.str("c") }), hashOf(func(h *hasher) { h.str("a"); h.str("bc") }); a == b {
		t.Fatalf("adjacent string split collided: %x", a)
	}
	if a, b := hashOf(func(h *hasher) { h.str("") }), hashOf(func(h *hasher) { h.str(""); h.str("") }); a == b {
		t.Fatalf("one vs two empty strings collided: %x", a)
	}

	// Distinct booleans, floats, and colors produce distinct hashes.
	if a, b := hashOf(func(h *hasher) { h.bool(false) }), hashOf(func(h *hasher) { h.bool(true) }); a == b {
		t.Fatalf("bool false and true collided: %x", a)
	}
	if a, b := hashOf(func(h *hasher) { h.f32(1.0) }), hashOf(func(h *hasher) { h.f32(2.0) }); a == b {
		t.Fatalf("distinct f32 values collided: %x", a)
	}
	if a, b := hashOf(func(h *hasher) { h.f64(1.0) }), hashOf(func(h *hasher) { h.f64(2.0) }); a == b {
		t.Fatalf("distinct f64 values collided: %x", a)
	}
	if a, b := hashOf(func(h *hasher) { h.color(style.RGB(10, 20, 30)) }), hashOf(func(h *hasher) { h.color(style.RGB(10, 20, 31)) }); a == b {
		t.Fatalf("distinct colors collided: %x", a)
	}
}

type refineHighlighter struct {
	refined bool
}

func (h *refineHighlighter) Edit(Snapshot, Snapshot, []Change) {}
func (h *refineHighlighter) Highlight(int, time.Duration) bool { return h.refined }
func (h *refineHighlighter) Tokens(line int, text string, dst []Token) ([]Token, bool) {
	if line != 0 {
		return dst, true
	}
	if !h.refined {
		return append(dst, Token{End: len(text), Kind: TokenText}), false
	}
	return append(dst, Token{End: len(text), Kind: TokenKeyword}), true
}

func TestRowKeyInvalidatesOnTokenRefinement(t *testing.T) {
	hl := &refineHighlighter{}
	buf := NewBuffer("alpha\nbeta\n")
	buf.SetLanguage(&Language{
		Name: "Refine",
		Tokenizer: HighlighterFunc(func(Snapshot, func()) Highlighter {
			return hl
		}),
	})
	st := &State{Buffer: buf}
	tt := newTester(func() { View(st).Style(fillStyle) }, 400, 200)
	tt.Frame()

	ed := &st.ed
	lBefore := ed.view.lines.m[0]
	if lBefore == nil {
		t.Fatal("expected line 0 layout to be cached")
	}
	if lBefore.exact {
		t.Fatal("expected initial line 0 layout to be approximate")
	}
	g := ed.view.heights.geometry(0)
	layoutKeyBefore := lBefore.layoutKey()
	rowKeyBefore := ed.rowKey(0, g)

	// Refine tokens in place on the same cached *lineLayout.
	hl.refined = true
	rowKeyAfter := ed.rowKey(0, g)
	lAfter := ed.view.lines.m[0]
	if lAfter != lBefore {
		t.Fatal("expected line 0 layout to be refined in place")
	}
	if !lAfter.exact {
		t.Fatal("expected line 0 layout to be exact after refinement")
	}
	if layoutKeyAfter := lAfter.layoutKey(); layoutKeyAfter == layoutKeyBefore {
		t.Fatalf("layoutKey did not change after token refinement: %x", layoutKeyAfter)
	}
	if rowKeyAfter == rowKeyBefore {
		t.Fatalf("rowKey did not change after token refinement: %x", rowKeyAfter)
	}
}

func TestRowKeyInvalidatesOnInlayColorChange(t *testing.T) {
	st := &State{Buffer: NewBuffer("abc\n")}
	st.SetInlays([]Inlay{{Offset: 3, Text: "  hint", Trailing: true, Color: style.RGB(220, 20, 20)}})
	tt := newTester(func() { View(st).Style(fillStyle) }, 300, 120)
	tt.Frame()

	ed := &st.ed
	g := ed.view.heights.geometry(0)
	lBefore := ed.view.lines.m[0]
	if lBefore == nil {
		t.Fatal("expected line 0 layout to be cached")
	}
	layoutKeyBefore := lBefore.layoutKey()
	rowKeyBefore := ed.rowKey(0, g)

	// Change only the inlay color.
	st.SetInlays([]Inlay{{Offset: 3, Text: "  hint", Trailing: true, Color: style.RGB(20, 200, 20)}})
	tt.Frame()

	lAfter := ed.view.lines.m[0]
	if lAfter == nil {
		t.Fatal("expected line 0 layout to remain cached")
	}
	if layoutKeyAfter := lAfter.layoutKey(); layoutKeyAfter != layoutKeyBefore {
		t.Fatalf("layoutKey changed on inlay-color-only update: %x != %x", layoutKeyAfter, layoutKeyBefore)
	}
	if rowKeyAfter := ed.rowKey(0, ed.view.heights.geometry(0)); rowKeyAfter == rowKeyBefore {
		t.Fatalf("rowKey did not change after inlay color update: %x", rowKeyAfter)
	}
}

func TestRowKeyAndLineIndentUpdateOnTabSizeChange(t *testing.T) {
	st := &State{
		Buffer:  NewBuffer("\ta\n\t\tb\n"),
		TabSize: 4,
	}
	tt := newTester(func() { View(st).Style(fillStyle) }, 400, 200)
	tt.Frame()

	ed := &st.ed
	if got := ed.lineIndent(0); got != 4 {
		t.Fatalf("line 0 indent with TabSize=4: got %d, want 4", got)
	}
	if got := ed.lineIndent(1); got != 8 {
		t.Fatalf("line 1 indent with TabSize=4: got %d, want 8", got)
	}
	// Verify cached indent on lineLayout recomputes when tabSize changes
	// even if the same *lineLayout is still in ed.view.lines.m.
	l0 := ed.view.lines.m[0]
	if l0 == nil || l0.indentTab != 4 || l0.indentWidth != 4 || !l0.indentNonBlank {
		t.Fatalf("unexpected cached indent on line 0: %+v", l0)
	}
	ed.o.tabSize = 8
	if got := ed.lineIndent(0); got != 8 {
		t.Fatalf("line 0 indent after direct tabSize=8 change: got %d, want 8", got)
	}
	if l0.indentTab != 8 || l0.indentWidth != 8 {
		t.Fatalf("cached indent on line 0 did not update: tab=%d width=%d", l0.indentTab, l0.indentWidth)
	}
	ed.o.tabSize = 4
	g0 := ed.view.heights.geometry(0)
	keyBefore := ed.rowKey(0, g0)

	// Full State.TabSize change updates both lineIndent and rowKey.
	st.TabSize = 8
	tt.Frame()
	if got := ed.lineIndent(0); got != 8 {
		t.Fatalf("line 0 indent after State.TabSize=8: got %d, want 8", got)
	}
	if got := ed.lineIndent(1); got != 16 {
		t.Fatalf("line 1 indent after State.TabSize=8: got %d, want 16", got)
	}
	if keyAfter := ed.rowKey(0, ed.view.heights.geometry(0)); keyAfter == keyBefore {
		t.Fatalf("rowKey did not change after TabSize change: %x", keyAfter)
	}
}

func TestRowKeyAndLineIndentBlankLineNeighborChange(t *testing.T) {
	st := &State{
		Buffer:  NewBuffer("    a\n\n    b\n"),
		TabSize: 4,
	}
	tt := newTester(func() { View(st).Style(fillStyle) }, 400, 200)
	tt.Frame()

	ed := &st.ed
	if got := ed.lineIndent(1); got != 4 {
		t.Fatalf("blank line 1 indent before neighbor edit: got %d, want 4", got)
	}
	blankBefore := ed.view.lines.m[1]
	if blankBefore == nil || blankBefore.indentNonBlank {
		t.Fatalf("expected blank line 1 to be cached as blank, got %+v", blankBefore)
	}
	keyBefore := ed.rowKey(1, ed.view.heights.geometry(1))

	// Indent line 0 by 4 more spaces: blank line 1 must pick up max(8, 4) = 8.
	st.Buffer.Edit(Edit{Start: 0, End: 0, Text: "    "})
	tt.Frame()

	if got := ed.lineIndent(1); got != 8 {
		t.Fatalf("blank line 1 indent after neighbor edit: got %d, want 8", got)
	}
	if ed.view.lines.m[1] != blankBefore {
		t.Fatal("expected blank line 1 to retain its cached layout")
	}
	if keyAfter := ed.rowKey(1, ed.view.heights.geometry(1)); keyAfter == keyBefore {
		t.Fatalf("blank line 1 rowKey did not change after neighbor indent changed: %x", keyAfter)
	}
}

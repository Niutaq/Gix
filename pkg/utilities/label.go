package utilities

import (
	"image"
	"math"

	"gioui.org/f32"
	"gioui.org/io/semantic"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/text"
	"gioui.org/unit"
	"gioui.org/widget/material"
	"golang.org/x/image/math/fixed"
)

// crispLabel wraps material.LabelStyle and renders each line of text as a single
// integer-aligned draw batch instead of Gio's default 32-glyph chunking.
//
// Why this exists:
// Gio's widget.Label flushes glyphs in fixed 32-glyph chunks using fractional
// op.Affine offsets (`glyph.X`). On glyph #33+, the fractional X offset causes
// Gio's GPU renderer to leave its AffineId fast-path and emit an extra
// [-1e6, +1e6] clip-intersection quad. On several Linux OpenGL/Vulkan drivers,
// evaluating stencil.frag on that huge horizontal edge produces 0.5 linear
// coverage (sRGB ~0.73), visibly dimming text starting at character #33.
// Buffering whole lines and snapping each line origin to integer pixels avoids
// the fractional-offset path completely while preserving subpixel glyph kerning
// inside every line across Linux, macOS, and Windows.
type crispLabel struct {
	material.LabelStyle
}

func newLabel(th *material.Theme, size unit.Sp, txt string) crispLabel {
	return crispLabel{LabelStyle: material.Label(th, size, txt)}
}

func newH4(th *material.Theme, txt string) crispLabel {
	return crispLabel{LabelStyle: material.H4(th, txt)}
}

func newH5(th *material.Theme, txt string) crispLabel {
	return crispLabel{LabelStyle: material.H5(th, txt)}
}

func newH6(th *material.Theme, txt string) crispLabel {
	return crispLabel{LabelStyle: material.H6(th, txt)}
}

func newBody1(th *material.Theme, txt string) crispLabel {
	return crispLabel{LabelStyle: material.Body1(th, txt)}
}

func newBody2(th *material.Theme, txt string) crispLabel {
	return crispLabel{LabelStyle: material.Body2(th, txt)}
}

func newCaption(th *material.Theme, txt string) crispLabel {
	return crispLabel{LabelStyle: material.Caption(th, txt)}
}

func (l crispLabel) Layout(gtx layout.Context) layout.Dimensions {
	if l.State != nil || l.Shaper == nil {
		return l.LabelStyle.Layout(gtx)
	}

	textColorMacro := op.Record(gtx.Ops)
	paint.ColorOp{Color: l.Color}.Add(gtx.Ops)
	textMaterial := textColorMacro.Stop()

	cs := gtx.Constraints
	textSize := fixed.I(gtx.Sp(l.TextSize))
	lineHeight := fixed.I(gtx.Sp(l.LineHeight))
	l.Shaper.LayoutString(text.Parameters{
		Font:            l.Font,
		PxPerEm:         textSize,
		MaxLines:        l.MaxLines,
		Truncator:       l.Truncator,
		Alignment:       l.Alignment,
		WrapPolicy:      l.WrapPolicy,
		MaxWidth:        cs.Max.X,
		MinWidth:        cs.Min.X,
		Locale:          gtx.Locale,
		LineHeight:      lineHeight,
		LineHeightScale: l.LineHeightScale,
	}, l.Text)

	m := op.Record(gtx.Ops)
	viewport := image.Rectangle{Max: cs.Max}
	it := crispTextIterator{
		viewport: viewport,
		maxLines: l.MaxLines,
		material: textMaterial,
	}
	semantic.LabelOp(l.Text).Add(gtx.Ops)

	var glyphBuf [128]text.Glyph
	line := glyphBuf[:0]
	for g, ok := l.Shaper.NextGlyph(); ok; g, ok = l.Shaper.NextGlyph() {
		var keepGoing bool
		line, keepGoing = it.paintGlyph(gtx, l.Shaper, g, line)
		if !keepGoing {
			break
		}
	}
	if len(line) > 0 {
		it.flushLine(gtx, l.Shaper, line)
	}
	call := m.Stop()

	viewport.Min = viewport.Min.Add(it.padding.Min)
	viewport.Max = viewport.Max.Add(it.padding.Max)
	clipStack := clip.Rect(viewport).Push(gtx.Ops)
	call.Add(gtx.Ops)
	clipStack.Pop()

	dims := layout.Dimensions{Size: cs.Constrain(it.bounds.Size())}
	dims.Baseline = dims.Size.Y - it.baseline
	return dims
}

type crispTextIterator struct {
	viewport  image.Rectangle
	maxLines  int
	material  op.CallOp
	linesSeen int
	lineOff   f32.Point
	padding   image.Rectangle
	bounds    image.Rectangle
	visible   bool
	first     bool
	baseline  int
}

func (it *crispTextIterator) processGlyph(g text.Glyph) bool {
	if it.maxLines > 0 {
		if g.Flags&text.FlagLineBreak != 0 {
			it.linesSeen++
		}
		if it.linesSeen == it.maxLines && g.Flags&text.FlagParagraphBreak != 0 {
			return false
		}
	}
	if d := g.Bounds.Min.X.Floor(); d < it.padding.Min.X {
		it.padding.Min.X = d
	}
	if d := (g.Bounds.Max.X - g.Advance).Ceil(); d > it.padding.Max.X {
		it.padding.Max.X = d
	}
	if d := (g.Bounds.Min.Y + g.Ascent).Floor(); d < it.padding.Min.Y {
		it.padding.Min.Y = d
	}
	if d := (g.Bounds.Max.Y - g.Descent).Ceil(); d > it.padding.Max.Y {
		it.padding.Max.Y = d
	}
	logicalBounds := image.Rectangle{
		Min: image.Pt(g.X.Floor(), int(g.Y)-g.Ascent.Ceil()),
		Max: image.Pt((g.X + g.Advance).Ceil(), int(g.Y)+g.Descent.Ceil()),
	}
	if !it.first {
		it.first = true
		it.baseline = int(g.Y)
		it.bounds = logicalBounds
	}

	above := logicalBounds.Max.Y < it.viewport.Min.Y
	below := logicalBounds.Min.Y > it.viewport.Max.Y
	left := logicalBounds.Max.X < it.viewport.Min.X
	right := logicalBounds.Min.X > it.viewport.Max.X
	it.visible = !above && !below && !left && !right
	if it.visible {
		it.bounds.Min.X = min(it.bounds.Min.X, logicalBounds.Min.X)
		it.bounds.Min.Y = min(it.bounds.Min.Y, logicalBounds.Min.Y)
		it.bounds.Max.X = max(it.bounds.Max.X, logicalBounds.Max.X)
		it.bounds.Max.Y = max(it.bounds.Max.Y, logicalBounds.Max.Y)
	}
	return !below
}

func (it *crispTextIterator) paintGlyph(gtx layout.Context, shaper *text.Shaper, glyph text.Glyph, line []text.Glyph) ([]text.Glyph, bool) {
	visibleOrBefore := it.processGlyph(glyph)
	if it.visible {
		if len(line) == 0 {
			it.lineOff = f32.Point{
				X: float32(glyph.X) / 64.0,
				Y: float32(glyph.Y),
			}.Sub(layout.FPt(it.viewport.Min))
		}
		line = append(line, glyph)
	}
	if glyph.Flags&text.FlagLineBreak != 0 || !visibleOrBefore {
		if len(line) > 0 {
			it.flushLine(gtx, shaper, line)
			line = line[:0]
		}
	}
	return line, visibleOrBefore
}

func (it *crispTextIterator) flushLine(gtx layout.Context, shaper *text.Shaper, line []text.Glyph) {
	off := image.Pt(
		int(math.Round(float64(it.lineOff.X))),
		int(math.Round(float64(it.lineOff.Y))),
	)
	t := op.Offset(off).Push(gtx.Ops)
	path := shaper.Shape(line)
	outline := clip.Outline{Path: path}.Op().Push(gtx.Ops)
	it.material.Add(gtx.Ops)
	paint.PaintOp{}.Add(gtx.Ops)
	outline.Pop()
	if call := shaper.Bitmaps(line); call != (op.CallOp{}) {
		call.Add(gtx.Ops)
	}
	t.Pop()
}

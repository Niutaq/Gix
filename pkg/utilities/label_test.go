package utilities

import (
	"image"
	"image/color"
	"testing"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/text"
	"gioui.org/unit"
	"gioui.org/widget/material"
)

func TestCrispLabelMatchesMaterialDimensionsLongString(t *testing.T) {
	th := material.NewTheme()
	fonts, err := LoadFontCollection()
	if err == nil && len(fonts) > 0 {
		th.Shaper = text.NewShaper(text.WithCollection(fonts))
	}

	// Over 64 characters to ensure it crosses Gio's 32-glyph boundary multiple times.
	longText := "Exchange · Ignacego Jana Paderewskiego 1 · EUR Buy 4.455 · Sell 4.485 · Marszałkowska 104/122"

	var opsA, opsB op.Ops
	gtxA := layout.Context{
		Ops:         &opsA,
		Constraints: layout.Constraints{Max: image.Pt(1200, 200)},
	}
	gtxB := layout.Context{
		Ops:         &opsB,
		Constraints: layout.Constraints{Max: image.Pt(1200, 200)},
	}

	orig := material.Body2(th, longText)
	orig.Color = color.NRGBA{R: 255, G: 255, B: 255, A: 255}
	orig.MaxLines = 1
	dimsOrig := orig.Layout(gtxA)

	fixed := newBody2(th, longText)
	fixed.Color = color.NRGBA{R: 255, G: 255, B: 255, A: 255}
	fixed.MaxLines = 1
	dimsFixed := fixed.Layout(gtxB)

	if dimsFixed.Size != dimsOrig.Size || dimsFixed.Baseline != dimsOrig.Baseline {
		t.Fatalf("crispLabel dims = %+v, want %+v", dimsFixed, dimsOrig)
	}

	// Verify centered multiline rendering also works without panic or zero size.
	var opsC op.Ops
	gtxC := layout.Context{
		Ops:         &opsC,
		Constraints: layout.Constraints{Max: image.Pt(260, 200)},
	}
	wrapped := newCaption(th, longText)
	wrapped.Alignment = text.Middle
	wrapped.TextSize = unit.Sp(11)
	dimsWrapped := wrapped.Layout(gtxC)
	if dimsWrapped.Size.X <= 0 || dimsWrapped.Size.Y <= 0 {
		t.Fatalf("expected non-empty wrapped dimensions, got %+v", dimsWrapped)
	}
}

package utilities

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	_ "image/png" // Needed for OSM/Carto tiles
	"io"
	"math"
	"net/http"
	"os"
	"runtime"
	"strings"
	"sync"
	"time"
	"unicode"

	"gioui.org/app"
	"gioui.org/f32"
	"gioui.org/font"
	"gioui.org/io/event"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/text"
	"gioui.org/unit"
	"gioui.org/widget/material"
)

type cachedTile struct {
	sharp    paint.ImageOp
	blurred  paint.ImageOp
	loadedAt time.Time
}

const tileRevealDuration = 320 * time.Millisecond

var (
	tileCache     = make(map[string]cachedTile)
	tileCacheMu   sync.RWMutex
	fetching      = make(map[string]bool)
	tileFailUntil = make(map[string]time.Time)
	fetchMu       sync.Mutex

	tileQueue     = make(chan tileJob, 256)
	tileWorkers   sync.Once
	invalidateMu  sync.Mutex
	invalidateDue bool
)

type tileJob struct {
	key   string
	state *AppState
}

const maxTileCacheEntries = 768
const tileFetchWorkers = 4

func scheduleDelayedMapInvalidate(state *AppState, delay time.Duration) {
	go func() {
		time.Sleep(delay)
		if state != nil && state.Window != nil {
			state.Window.Invalidate()
		}
	}()
}

func ensureTileWorkers() {
	tileWorkers.Do(func() {
		for i := 0; i < tileFetchWorkers; i++ {
			go tileWorker()
		}
	})
}

func scheduleMapInvalidate(state *AppState) {
	invalidateMu.Lock()
	if invalidateDue {
		invalidateMu.Unlock()
		return
	}
	invalidateDue = true
	invalidateMu.Unlock()
	go func() {
		time.Sleep(40 * time.Millisecond)
		invalidateMu.Lock()
		invalidateDue = false
		invalidateMu.Unlock()
		if state != nil && state.Window != nil {
			state.Window.Invalidate()
		}
	}()
}

// LayoutMap renders the OSM map as a background or standalone component.
func LayoutMap(gtx layout.Context, window *app.Window, state *AppState) layout.Dimensions {
	ensureTileWorkers()
	if state.UI.MapState.Zoom == 0 {
		state.UI.MapState.Zoom = 13 // Default Zoom level
	}

	// Handle Dragging, Panning, Hover, and Pin Taps
	handleMapEvents(gtx, window, state)

	// Apply MapFocus once (city search / pin), then release so panning doesn't snap back.
	var lat, lon float64
	if state.UI.MapFocus.Latitude != 0 || state.UI.MapFocus.Longitude != 0 {
		lat, lon = state.UI.MapFocus.Latitude, state.UI.MapFocus.Longitude
		state.UI.MapState.CenterLat = lat
		state.UI.MapState.CenterLon = lon
		state.UI.MapFocus.Latitude = 0
		state.UI.MapFocus.Longitude = 0
	} else {
		lat = state.UI.MapState.CenterLat
		lon = state.UI.MapState.CenterLon
	}

	// Clamp Latitude to avoid Mercator infinities
	if lat > 85 {
		lat = 85
	}
	if lat < -85 {
		lat = -85
	}

	if lat == 0 && lon == 0 {
		lat, lon = 52.2297, 21.0122 // Warsaw
		state.UI.MapState.CenterLat, state.UI.MapState.CenterLon = lat, lon
	}

	zoom := int(state.UI.MapState.Zoom)
	const tileSize = 256.0
	halfW := float64(gtx.Constraints.Max.X) / 2
	halfH := float64(gtx.Constraints.Max.Y) / 2

	tx, ty := latLonToTile(lat, lon, zoom)

	bgCol := color.NRGBA{R: 18, G: 18, B: 22, A: 255}
	if state.UI.LightMode {
		bgCol = color.NRGBA{R: 240, G: 240, B: 245, A: 255}
	}
	paint.FillShape(gtx.Ops, bgCol, clip.Rect{Max: gtx.Constraints.Max}.Op())

	defer clip.Rect(image.Rectangle{Max: gtx.Constraints.Max}).Push(gtx.Ops).Pop()
	event.Op(gtx.Ops, &state.UI.MapState)

	cols := int(float64(gtx.Constraints.Max.X)/tileSize) + 4
	rows := int(float64(gtx.Constraints.Max.Y)/tileSize) + 4

	for i := -cols/2 - 1; i <= cols/2+1; i++ {
		for j := -rows/2 - 1; j <= rows/2+1; j++ {
			ix, iy := int(math.Floor(tx))+i, int(math.Floor(ty))+j
			n := int(math.Pow(2, float64(zoom)))
			if ix < 0 || ix >= n || iy < 0 || iy >= n {
				continue
			}

			posX := halfW + (float64(ix)-tx)*tileSize
			posY := halfH + (float64(iy)-ty)*tileSize

			renderTile(gtx, ix, iy, zoom, float32(posX), float32(posY), int(tileSize), state)
		}
	}

	renderMarkers(gtx, state, tx, ty, tileSize, zoom)

	// Zoom Controls Overlay
	layout.SE.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Inset{Bottom: unit.Dp(16), Right: unit.Dp(16)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Vertical, Spacing: layout.SpaceBetween}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					if state.UI.MapState.ZoomInBtn.Clicked(gtx) {
						state.UI.MapState.Zoom += 1.0
						if state.UI.MapState.Zoom > 19 {
							state.UI.MapState.Zoom = 19
						}
						if window != nil {
							window.Invalidate()
						}
					}
					return state.UI.MapState.ZoomInBtn.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						return renderMapZoomBtn(gtx, "+", state)
					})
				}),
				layout.Rigid(layout.Spacer{Height: unit.Dp(8)}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					if state.UI.MapState.ZoomOutBtn.Clicked(gtx) {
						state.UI.MapState.Zoom -= 1.0
						if state.UI.MapState.Zoom < 2 {
							state.UI.MapState.Zoom = 2
						}
						if window != nil {
							window.Invalidate()
						}
					}
					return state.UI.MapState.ZoomOutBtn.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						return renderMapZoomBtn(gtx, "-", state)
					})
				}),
			)
		})
	})

	return layout.Dimensions{Size: gtx.Constraints.Max}
}

// renderMapZoomBtn renders buttons for the map
func renderMapZoomBtn(gtx layout.Context, symbol string, state *AppState) layout.Dimensions {
	size := gtx.Dp(unit.Dp(36))
	gtx.Constraints.Min = image.Point{X: size, Y: size}
	gtx.Constraints.Max = gtx.Constraints.Min

	bgCol := color.NRGBA{R: 255, G: 255, B: 255, A: 220}
	iconCol := color.NRGBA{R: 0, G: 0, B: 0, A: 255}
	if !state.UI.LightMode {
		bgCol = color.NRGBA{R: 40, G: 40, B: 50, A: 220}
		iconCol = color.NRGBA{R: 255, G: 255, B: 255, A: 255}
	}

	return layout.Stack{}.Layout(gtx,
		layout.Expanded(func(gtx layout.Context) layout.Dimensions {
			rect := clip.UniformRRect(image.Rectangle{Max: gtx.Constraints.Min}, gtx.Dp(8))
			paint.FillShape(gtx.Ops, bgCol, rect.Op(gtx.Ops))
			return layout.Dimensions{Size: gtx.Constraints.Min}
		}),
		layout.Stacked(func(gtx layout.Context) layout.Dimensions {
			return layout.UniformInset(unit.Dp(10)).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				// Inside Stacked, Min constraints are 0. Use Max or hardcode the expected inner size (16dp).
				s := float32(gtx.Constraints.Max.X)
				if s > float32(gtx.Dp(unit.Dp(16))) {
					s = float32(gtx.Dp(unit.Dp(16)))
				}

				var path clip.Path
				path.Begin(gtx.Ops)

				// Horizontal line (for both + and -)
				path.MoveTo(f32.Point{X: 0, Y: s / 2})
				path.LineTo(f32.Point{X: s, Y: s / 2})

				// Vertical line (only for +)
				if symbol == "+" {
					path.MoveTo(f32.Point{X: s / 2, Y: 0})
					path.LineTo(f32.Point{X: s / 2, Y: s})
				}

				paint.FillShape(gtx.Ops, iconCol, clip.Stroke{Path: path.End(), Width: float32(gtx.Dp(unit.Dp(2)))}.Op())
				return layout.Dimensions{Size: image.Point{X: int(s), Y: int(s)}}
			})
		}),
	)
}

// handleMapEvents handles pointer events on the map (pan, zoom, hover, and pin tap).
func handleMapEvents(gtx layout.Context, window *app.Window, state *AppState) {
	for {
		e, ok := gtx.Event(pointer.Filter{
			Target: &state.UI.MapState,
			Kinds:  pointer.Press | pointer.Drag | pointer.Release | pointer.Scroll | pointer.Move | pointer.Leave,
		})
		if !ok {
			break
		}

		ev, ok := e.(pointer.Event)
		if !ok {
			continue
		}

		switch ev.Kind {
		case pointer.Move:
			state.UI.MapState.PointerPos = ev.Position
			state.UI.MapState.PointerInMap = true
			if window != nil {
				window.Invalidate()
			}
		case pointer.Leave:
			state.UI.MapState.PointerInMap = false
			if state.UI.MapState.HoveredPinID != "" {
				state.UI.MapState.HoveredPinID = ""
				if window != nil {
					window.Invalidate()
				}
			}
		case pointer.Scroll:
			state.UI.MapState.Zoom -= ev.Scroll.Y / 150.0
			if state.UI.MapState.Zoom < 2 {
				state.UI.MapState.Zoom = 2
			}
			if state.UI.MapState.Zoom > 19 {
				state.UI.MapState.Zoom = 19
			}
			if window != nil {
				window.Invalidate()
			}
		case pointer.Press:
			state.UI.MapState.DragStart = ev.Position
			state.UI.MapState.PressStartPos = ev.Position
			state.UI.MapState.Dragging = true
			state.UI.MapFocus.Latitude = 0
			state.UI.MapFocus.Longitude = 0
		case pointer.Drag:
			if state.UI.MapState.Dragging {
				diff := ev.Position.Sub(state.UI.MapState.DragStart)
				state.UI.MapState.DragStart = ev.Position

				zoom := int(state.UI.MapState.Zoom)
				tx, ty := latLonToTile(state.UI.MapState.CenterLat, state.UI.MapState.CenterLon, zoom)

				const tileSize = 256.0
				tx -= float64(diff.X) / tileSize
				ty -= float64(diff.Y) / tileSize

				state.UI.MapState.CenterLat, state.UI.MapState.CenterLon = tileToLatLon(tx, ty, zoom)
				if window != nil {
					window.Invalidate()
				}
			}
		case pointer.Release:
			state.UI.MapState.Dragging = false
			delta := ev.Position.Sub(state.UI.MapState.PressStartPos)
			if math.Hypot(float64(delta.X), float64(delta.Y)) < 10 {
				// Click / tap: toggle pin callout and select cantor.
				hitID := hitTestMapPin(gtx, state, ev.Position)
				if hitID != "" {
					if state.UI.MapState.PinnedCantorID == hitID {
						state.UI.MapState.PinnedCantorID = ""
					} else {
						state.UI.MapState.PinnedCantorID = hitID
						state.UI.SelectedCantor = hitID
					}
				} else {
					state.UI.MapState.PinnedCantorID = ""
				}
				if window != nil {
					window.Invalidate()
				}
				continue
			}
			if state.Search != nil {
				go func(lat, lon float64) {
					cantors, err := state.Search.SearchCantorsNearby(lat, lon, 30.0)
					if err == nil && len(cantors) > 0 {
						state.CantorsMu.Lock()
						var currentIDs []string
						for _, c := range cantors {
							idStr := fmt.Sprintf("%d", c.ID)
							if _, exists := state.Cantors[idStr]; !exists {
								state.Cantors[idStr] = &CantorInfo{
									ID:          c.ID,
									DisplayName: c.DisplayName,
									Latitude:    c.Location.Lat,
									Longitude:   c.Location.Lon,
								}
							}
							currentIDs = append(currentIDs, idStr)
						}
						state.UI.FilteredIDs = currentIDs
						state.CantorsMu.Unlock()
						if window != nil {
							window.Invalidate()
						}
					}
				}(state.UI.MapState.CenterLat, state.UI.MapState.CenterLon)
			}
		}
	}
}

func hitTestMapPin(gtx layout.Context, state *AppState, pos f32.Point) string {
	zoom := int(state.UI.MapState.Zoom)
	if zoom == 0 {
		zoom = 13
	}
	const tileSize = 256.0
	ctx, cty := latLonToTile(state.UI.MapState.CenterLat, state.UI.MapState.CenterLon, zoom)
	halfW := float64(gtx.Constraints.Max.X) / 2
	halfH := float64(gtx.Constraints.Max.Y) / 2
	hitRadius := float64(gtx.Dp(unit.Dp(22)))

	ids := visibleMarkerIDs(state)
	bestID := ""
	bestDist := hitRadius

	state.CantorsMu.RLock()
	defer state.CantorsMu.RUnlock()
	for _, id := range ids {
		c := state.Cantors[id]
		if c == nil {
			continue
		}
		cx, cy := latLonToTile(c.Latitude, c.Longitude, zoom)
		pinX := halfW + (cx-ctx)*tileSize
		pinY := halfH + (cy-cty)*tileSize - 12 // pin head sits above anchor point
		d := math.Hypot(float64(pos.X)-pinX, float64(pos.Y)-pinY)
		if d <= bestDist {
			bestDist = d
			bestID = id
		}
	}
	return bestID
}

// markerFrame holds the per-frame values shared by all map pins.
type markerFrame struct {
	halfW, halfH float64
	ctx, cty     float64
	tileSize     float64
	zoom         int
	breath       float64
	hasTop       bool
}

// visibleMarkerIDs returns the cantor IDs to pin: the filtered list, or on-map cantors with rates.
func visibleMarkerIDs(state *AppState) []string {
	state.CantorsMu.RLock()
	defer state.CantorsMu.RUnlock()
	ids := append([]string(nil), state.UI.FilteredIDs...)
	if len(ids) == 0 {
		// List not built yet — show on-map cantors that already have rates.
		for id, c := range state.Cantors {
			if c != nil && isWithinDistance(state, c) && hasUsableCantorRates(state, id) {
				ids = append(ids, id)
			}
		}
	}
	return ids
}

// isTopMarkerRate reports whether a buy/sell pair matches the best kupno / sprzedaż within eps.
func isTopMarkerRate(buy, sell, bestBuy, bestSell, eps float64) bool {
	return (bestBuy > 0 && buy+eps >= bestBuy) ||
		(bestSell > 0 && sell > 0 && sell-eps <= bestSell)
}

// topMarkerIDs returns the pins holding the best rates — same TOP definition as the list.
func topMarkerIDs(state *AppState, ids []string) map[string]bool {
	// Same TOP definition as the list: best kupno / sprzedaż among visible pins with rates.
	state.Vault.Mu.Lock()
	defer state.Vault.Mu.Unlock()
	rates := state.Vault.Rates[state.UI.Currency]
	bestBuy, bestSell := calculateBestRatesAmong(rates, ids)
	topIDs := map[string]bool{}
	const eps = 0.0005
	for _, id := range ids {
		entry := rates[id]
		if entry == nil || entry.Error != "" {
			continue
		}
		buy := parseRate(entry.Rate.BuyRate)
		sell := parseRate(entry.Rate.SellRate)
		if isTopMarkerRate(buy, sell, bestBuy, bestSell, eps) {
			topIDs[id] = true
		}
	}
	return topIDs
}

// drawTopPinIcon draws a TOP pin: subtle gold pulse — darker amber in light theme for dock-like contrast.
func drawTopPinIcon(gtx layout.Context, state *AppState, breath float64) {
	topHue := AppColors.Accent1
	if state.UI.LightMode {
		topHue = AppColors.Accent1Dark
	}
	halo := topHue
	halo.A = uint8(10 + breath*16)
	if state.UI.LightMode {
		halo.A = uint8(36 + breath*40)
	}
	haloCircle := clip.Ellipse{Min: image.Point{X: -4, Y: -4}, Max: image.Point{X: 28, Y: 28}}.Op(gtx.Ops)
	paint.FillShape(gtx.Ops, halo, haloCircle)
	pin := topHue
	pin.A = uint8(220 + breath*35)
	if state.UI.LightMode {
		pin.A = 255
	}
	DrawIconMap(gtx, pin)
}

// drawMutedPinIcon draws a quieter pin for other cantors in the area.
func drawMutedPinIcon(gtx layout.Context, state *AppState) {
	muted := AppColors.Secondary
	if state.UI.LightMode {
		muted = color.NRGBA{R: 150, G: 150, B: 158, A: 210}
	} else {
		muted.A = 190
	}
	DrawIconMap(gtx, muted)
}

// drawMapPin draws the shadow and icon of a single cantor pin (skipped when off-screen).
func drawMapPin(gtx layout.Context, state *AppState, f markerFrame, id string, isTop bool) {
	state.CantorsMu.RLock()
	cantor, ok := state.Cantors[id]
	state.CantorsMu.RUnlock()
	if !ok || cantor == nil {
		return
	}

	cx, cy := latLonToTile(cantor.Latitude, cantor.Longitude, f.zoom)
	posX := f.halfW + (cx-f.ctx)*f.tileSize
	posY := f.halfH + (cy-f.cty)*f.tileSize

	if posX < -50 || posX > float64(gtx.Constraints.Max.X)+50 || posY < -50 || posY > float64(gtx.Constraints.Max.Y)+50 {
		return
	}

	shadowStack := op.Offset(image.Point{X: int(posX), Y: int(posY)}).Push(gtx.Ops)
	shadowCircle := clip.Ellipse{Min: image.Point{X: -6, Y: -3}, Max: image.Point{X: 6, Y: 3}}.Op(gtx.Ops)
	paint.FillShape(gtx.Ops, color.NRGBA{A: 100}, shadowCircle)
	shadowStack.Pop()

	stack := op.Offset(image.Point{X: int(posX) - 12, Y: int(posY) - 24}).Push(gtx.Ops)
	defer stack.Pop()

	switch {
	case isTop:
		drawTopPinIcon(gtx, state, f.breath)
	case f.hasTop:
		// Other cantors in the area stay readable but quieter.
		drawMutedPinIcon(gtx, state)
	default:
		// No rates yet — normal pins (don't mute the whole city).
		DrawIconMap(gtx, AppColors.Accent1)
	}
}

// renderMarkers renders the markers on the map
func renderMarkers(gtx layout.Context, state *AppState, ctx, cty float64, tileSize float64, zoom int) {
	ids := visibleMarkerIDs(state)
	topIDs := topMarkerIDs(state, ids)

	hasTop := len(topIDs) > 0
	phase := float64(time.Now().UnixNano()%3_600_000_000) / 3_600_000_000
	breath := 0.5 + 0.5*math.Sin(phase*2*math.Pi)
	if hasTop {
		gtx.Execute(op.InvalidateCmd{})
	}

	frame := markerFrame{
		halfW:    float64(gtx.Constraints.Max.X) / 2,
		halfH:    float64(gtx.Constraints.Max.Y) / 2,
		ctx:      ctx,
		cty:      cty,
		tileSize: tileSize,
		zoom:     zoom,
		breath:   breath,
		hasTop:   hasTop,
	}

	// Non-TOP first, TOP last so winners paint on top when pins overlap.
	for _, id := range ids {
		if !topIDs[id] {
			drawMapPin(gtx, state, frame, id, false)
		}
	}
	for _, id := range ids {
		if topIDs[id] {
			drawMapPin(gtx, state, frame, id, true)
		}
	}

	// Interactive hover / tap callout card above the active pin (with smooth fade & soft blur glow).
	activeID := ""
	if state.UI.MapState.PointerInMap && !state.UI.MapState.Dragging {
		activeID = hitTestMapPin(gtx, state, state.UI.MapState.PointerPos)
		state.UI.MapState.HoveredPinID = activeID
	}
	if activeID == "" {
		activeID = state.UI.MapState.PinnedCantorID
	}

	now := time.Now()
	if state.UI.MapState.TooltipLastTime.IsZero() {
		state.UI.MapState.TooltipLastTime = now
	}
	dt := now.Sub(state.UI.MapState.TooltipLastTime).Seconds()
	if dt > 0.05 {
		dt = 0.05
	}
	state.UI.MapState.TooltipLastTime = now

	targetAlpha := float32(0.0)
	if activeID != "" {
		if activeID != state.UI.MapState.TooltipLastID {
			state.UI.MapState.TooltipAlpha = 0.05
		}
		state.UI.MapState.TooltipLastID = activeID
		state.UI.MapState.TooltipLastTop = topIDs[activeID]
		targetAlpha = 1.0
	}

	diff := targetAlpha - state.UI.MapState.TooltipAlpha
	if math.Abs(float64(diff)) < 0.015 {
		state.UI.MapState.TooltipAlpha = targetAlpha
	} else {
		speed := 11.0
		if targetAlpha == 0 {
			speed = 14.0
		}
		state.UI.MapState.TooltipAlpha += diff * float32(1.0-math.Exp(-dt*speed))
		gtx.Execute(op.InvalidateCmd{})
	}

	if state.UI.MapState.TooltipAlpha > 0.01 && state.UI.MapState.TooltipLastID != "" {
		renderMapPinTooltip(gtx, state, frame, state.UI.MapState.TooltipLastID, state.UI.MapState.TooltipLastTop, state.UI.MapState.TooltipAlpha)
	} else if targetAlpha == 0 {
		state.UI.MapState.TooltipLastID = ""
	}
}

var (
	mapTooltipThemeOnce sync.Once
	mapTooltipThemeVal  *material.Theme
)

func mapTooltipTheme() *material.Theme {
	mapTooltipThemeOnce.Do(func() {
		th := material.NewTheme()
		if fonts, err := LoadFontCollection(); err == nil && len(fonts) > 0 {
			th.Shaper = text.NewShaper(text.WithCollection(fonts))
		}
		mapTooltipThemeVal = th
	})
	return mapTooltipThemeVal
}

func renderMapPinTooltip(gtx layout.Context, state *AppState, f markerFrame, id string, isTop bool, alpha float32) {
	state.CantorsMu.RLock()
	cantor := state.Cantors[id]
	state.CantorsMu.RUnlock()
	if cantor == nil {
		return
	}

	if alpha < 0 {
		alpha = 0
	}
	if alpha > 1 {
		alpha = 1
	}

	cx, cy := latLonToTile(cantor.Latitude, cantor.Longitude, f.zoom)
	pinX := int(f.halfW + (cx-f.ctx)*f.tileSize)
	pinY := int(f.halfH + (cy-f.cty)*f.tileSize)

	// Read current rate for the selected currency (localized Buy / Sell, no untranslated "sp").
	curr := state.UI.Currency
	if curr == "" {
		curr = "EUR"
	}
	buyLbl := GetTranslation(state.UI.Language, "sort_buy")
	sellLbl := GetTranslation(state.UI.Language, "sort_sell")
	var rateLine string
	state.Vault.Mu.Lock()
	if currMap := state.Vault.Rates[curr]; currMap != nil {
		if entry := currMap[id]; entry != nil && entry.Error == "" && entry.Rate.BuyRate != "" && entry.Rate.SellRate != "" {
			b := parseRate(entry.Rate.BuyRate)
			s := parseRate(entry.Rate.SellRate)
			if b > 0 && s > 0 {
				rateLine = fmt.Sprintf("%s  %s %.3f · %s %.3f", curr, buyLbl, b, sellLbl, s)
			}
		}
	}
	state.Vault.Mu.Unlock()
	if rateLine == "" {
		rateLine = curr + "  " + GetTranslation(state.UI.Language, "rate_pending")
	}

	// Distance + short address line.
	metaLine := strings.TrimSpace(cantor.Address)
	if d, ok := cantorDistanceKm(state, cantor); ok {
		distTxt := fmt.Sprintf("%.1f km", d)
		if state.UI.UserLocation.IsApproximate && state.UI.MapFocus.CityName != "" {
			distTxt = fmt.Sprintf("%.1f km · %s", d, state.UI.MapFocus.CityName)
		}
		if metaLine != "" {
			metaLine = distTxt + " · " + metaLine
		} else {
			metaLine = distTxt
		}
	}

	title := cantor.DisplayName
	if isTop {
		title = "★ " + title
	}

	th := mapTooltipTheme()
	maxCardW := gtx.Dp(unit.Dp(240))
	if avail := gtx.Constraints.Max.X - gtx.Dp(unit.Dp(16)); avail < maxCardW {
		maxCardW = avail
	}
	if maxCardW < gtx.Dp(unit.Dp(140)) {
		return
	}

	// Record card layout to measure exact dimensions before positioning above the pin.
	cardGtx := gtx
	cardGtx.Constraints.Min = image.Point{}
	cardGtx.Constraints.Max = image.Point{X: maxCardW, Y: gtx.Dp(unit.Dp(120))}

	m := op.Record(cardGtx.Ops)
	dims := layout.Inset{Top: unit.Dp(9), Bottom: unit.Dp(9), Left: unit.Dp(11), Right: unit.Dp(11)}.Layout(cardGtx, func(gtx layout.Context) layout.Dimensions {
		titleCol := color.NRGBA{R: 255, G: 204, B: 51, A: uint8(255 * alpha)}
		rateCol := color.NRGBA{R: 245, G: 247, B: 252, A: uint8(255 * alpha)}
		metaCol := color.NRGBA{R: 155, G: 162, B: 178, A: uint8(255 * alpha)}
		if state.UI.LightMode {
			titleCol = color.NRGBA{R: 165, G: 100, B: 0, A: uint8(255 * alpha)}
			rateCol = color.NRGBA{R: 17, G: 24, B: 39, A: uint8(255 * alpha)}
			metaCol = color.NRGBA{R: 92, G: 100, B: 115, A: uint8(255 * alpha)}
		}
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				lbl := newBody2(th, title)
				lbl.Color = titleCol
				lbl.Font.Weight = font.Bold
				lbl.TextSize = unit.Sp(12)
				lbl.MaxLines = 1
				return lbl.Layout(gtx)
			}),
			layout.Rigid(layout.Spacer{Height: unit.Dp(3)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				lbl := newCaption(th, rateLine)
				lbl.Color = rateCol
				lbl.Font.Weight = font.Bold
				lbl.TextSize = unit.Sp(11)
				lbl.MaxLines = 1
				return lbl.Layout(gtx)
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				if metaLine == "" {
					return layout.Dimensions{}
				}
				lbl := newCaption(th, metaLine)
				lbl.Color = metaCol
				lbl.TextSize = unit.Sp(10)
				lbl.MaxLines = 1
				return layout.Inset{Top: unit.Dp(2)}.Layout(gtx, lbl.Layout)
			}),
		)
	})
	call := m.Stop()

	// Subtle upward float-in as alpha eases 0 → 1.
	slideY := int(float32(gtx.Dp(unit.Dp(7))) * (1.0 - alpha))
	margin := gtx.Dp(unit.Dp(8))
	cardX := pinX - dims.Size.X/2
	cardY := pinY - dims.Size.Y - gtx.Dp(unit.Dp(30)) + slideY
	if cardX < margin {
		cardX = margin
	}
	if cardX+dims.Size.X > gtx.Constraints.Max.X-margin {
		cardX = gtx.Constraints.Max.X - margin - dims.Size.X
	}
	if cardY < margin {
		cardY = pinY + gtx.Dp(unit.Dp(10)) + slideY
	}

	stack := op.Offset(image.Point{X: cardX, Y: cardY}).Push(gtx.Ops)
	defer stack.Pop()

	rr := gtx.Dp(unit.Dp(11))
	rect := image.Rectangle{Max: dims.Size}

	// Layered soft blurred backdrop glow (frosted halo) fading in smoothly.
	for _, layer := range []struct {
		pad int
		a   float32
	}{
		{gtx.Dp(unit.Dp(9)), 24},
		{gtx.Dp(unit.Dp(5)), 48},
		{gtx.Dp(unit.Dp(2)), 85},
	} {
		glowRect := image.Rect(-layer.pad, -layer.pad, dims.Size.X+layer.pad, dims.Size.Y+layer.pad)
		glowCol := color.NRGBA{R: 8, G: 10, B: 14, A: uint8(layer.a * alpha)}
		if state.UI.LightMode {
			glowCol = color.NRGBA{R: 17, G: 24, B: 39, A: uint8((layer.a * 0.55) * alpha)}
		}
		paint.FillShape(gtx.Ops, glowCol, clip.UniformRRect(glowRect, rr+layer.pad/2).Op(gtx.Ops))
	}

	// Frosted glass card surface + soft fade veil that clears as it sharpens in.
	bg := modalSurfaceColor(state.UI.LightMode)
	bg.A = uint8(232 * alpha)
	borderCol := color.NRGBA{R: 255, G: 190, B: 20, A: uint8(165 * alpha)}
	if state.UI.LightMode {
		borderCol = color.NRGBA{R: 185, G: 125, B: 0, A: uint8(150 * alpha)}
	}
	paint.FillShape(gtx.Ops, bg, clip.UniformRRect(rect, rr).Op(gtx.Ops))
	paint.FillShape(gtx.Ops, borderCol, clip.Stroke{
		Path:  clip.UniformRRect(rect, rr).Path(gtx.Ops),
		Width: float32(gtx.Dp(unit.Dp(1))),
	}.Op())
	call.Add(gtx.Ops)

	// Extra soft blur mist overlay during the first half of reveal (clears as alpha → 1).
	if alpha < 0.92 {
		mist := bg
		mist.A = uint8(140 * (1.0 - alpha) * alpha)
		paint.FillShape(gtx.Ops, mist, clip.UniformRRect(rect, rr).Op(gtx.Ops))
	}
}

// renderTile renders a single tile on the map with a smooth blur-to-sharp progressive reveal.
func renderTile(gtx layout.Context, x, y, z int, px, py float32, tileSize int, state *AppState) {
	theme := "dark"
	if state.UI.LightMode {
		theme = "light"
	}
	// "v8" — linear filter + parent underlay + blur-to-sharp reveal.
	key := fmt.Sprintf("v8/%s/%d/%d/%d", theme, z, x, y)

	tileCacheMu.RLock()
	entry, ok := tileCache[key]
	var parentEntry cachedTile
	var parentOK bool
	if !ok && z > 0 {
		pkey := fmt.Sprintf("v8/%s/%d/%d/%d", theme, z-1, x/2, y/2)
		parentEntry, parentOK = tileCache[pkey]
	}
	tileCacheMu.RUnlock()

	bgColor := color.NRGBA{R: 22, G: 24, B: 30, A: 255}
	if state.UI.LightMode {
		bgColor = color.NRGBA{R: 236, G: 239, B: 245, A: 255}
	}

	// Overlap 2px + subpixel affine — kills hairline seams while panning.
	drawSize := float32(tileSize + 2)
	defer op.Affine(f32.Affine2D{}.Offset(f32.Pt(px, py))).Push(gtx.Ops).Pop()
	defer clip.Rect{Max: image.Point{X: int(drawSize), Y: int(drawSize)}}.Push(gtx.Ops).Pop()

	if ok {
		elapsed := time.Since(entry.loadedAt)
		if elapsed < tileRevealDuration {
			progress := float64(elapsed) / float64(tileRevealDuration)
			// Ease-out quadratic curve for smooth deceleration.
			eased := 1.0 - (1.0-progress)*(1.0-progress)
			if progress < 0.45 && entry.blurred.Size().X > 0 {
				// Phase 1: blurred low-res tile fading in from background.
				paintTileScaled(gtx, entry.blurred, drawSize)
				veil := bgColor
				veil.A = uint8(float64(200) * (1.0 - eased))
				paint.FillShape(gtx.Ops, veil, clip.Rect{Max: image.Point{X: int(drawSize), Y: int(drawSize)}}.Op())
			} else {
				// Phase 2: sharp tile settling in with soft mist clearing out.
				paintTileScaled(gtx, entry.sharp, drawSize)
				rem := 1.0 - eased
				if rem > 0.01 {
					veil := bgColor
					veil.A = uint8(float64(130) * rem)
					paint.FillShape(gtx.Ops, veil, clip.Rect{Max: image.Point{X: int(drawSize), Y: int(drawSize)}}.Op())
				}
			}
			if runtime.GOOS == "js" {
				gtx.Execute(op.InvalidateCmd{At: gtx.Now.Add(33 * time.Millisecond)})
			} else {
				gtx.Execute(op.InvalidateCmd{})
			}
			return
		}
		paintTileScaled(gtx, entry.sharp, drawSize)
		return
	}

	enqueueTileFetch(key, state)

	if parentOK {
		// Parent covers 2×2 children; shift so the matching quadrant sits in this clip.
		ox := -float32(x%2) * drawSize
		oy := -float32(y%2) * drawSize
		stack := op.Affine(f32.Affine2D{}.Offset(f32.Pt(ox, oy))).Push(gtx.Ops)
		paintTileScaled(gtx, parentEntry.sharp, drawSize*2)
		stack.Pop()
		return
	}

	// Soft animated shimmer placeholder while the tile is downloading (throttled so CPU stays low).
	drawTileLoadingShimmer(gtx, int(drawSize), x, y, state.UI.LightMode)
	if runtime.GOOS == "js" {
		gtx.Execute(op.InvalidateCmd{At: gtx.Now.Add(120 * time.Millisecond)})
	} else {
		gtx.Execute(op.InvalidateCmd{At: gtx.Now.Add(66 * time.Millisecond)})
	}
}

func drawTileLoadingShimmer(gtx layout.Context, size, x, y int, light bool) {
	base := color.NRGBA{R: 22, G: 24, B: 30, A: 255}
	pulseCol := color.NRGBA{R: 40, G: 44, B: 56, A: 255}
	gridCol := color.NRGBA{R: 255, G: 255, B: 255, A: 10}
	if light {
		base = color.NRGBA{R: 235, G: 238, B: 244, A: 255}
		pulseCol = color.NRGBA{R: 220, G: 225, B: 236, A: 255}
		gridCol = color.NRGBA{R: 0, G: 0, B: 0, A: 10}
	}

	// Diagonal wave across tile coordinates so neighboring tiles shimmer gently together.
	t := float64(time.Now().UnixNano()%1_800_000_000) / 1_800_000_000.0
	phase := t*2*math.Pi - float64(x+y)*0.55
	wave := 0.5 + 0.5*math.Sin(phase)

	col := color.NRGBA{
		R: uint8(float64(base.R) + (float64(pulseCol.R)-float64(base.R))*wave),
		G: uint8(float64(base.G) + (float64(pulseCol.G)-float64(base.G))*wave),
		B: uint8(float64(base.B) + (float64(pulseCol.B)-float64(base.B))*wave),
		A: 255,
	}
	paint.FillShape(gtx.Ops, col, clip.Rect{Max: image.Point{X: size, Y: size}}.Op())
	// Subtle tile seam lines to convey an active map grid while loading.
	paint.FillShape(gtx.Ops, gridCol, clip.Rect{Max: image.Point{X: size, Y: 1}}.Op())
	paint.FillShape(gtx.Ops, gridCol, clip.Rect{Max: image.Point{X: 1, Y: size}}.Op())
}

func paintTileScaled(gtx layout.Context, img paint.ImageOp, drawSize float32) {
	sz := img.Size()
	if sz.X <= 0 || sz.Y <= 0 {
		return
	}
	img.Filter = paint.FilterLinear
	img.Add(gtx.Ops)
	op.Affine(f32.Affine2D{}.Scale(f32.Pt(0, 0), f32.Pt(
		drawSize/float32(sz.X),
		drawSize/float32(sz.Y),
	))).Add(gtx.Ops)
	paint.PaintOp{}.Add(gtx.Ops)
}

func looksLikeMapAPIKey(s string) bool {
	s = strings.TrimSpace(s)
	if len(s) < 20 || len(s) > 128 {
		return false
	}
	lower := strings.ToLower(s)
	if strings.Contains(lower, "optional") || strings.Contains(lower, "carto") ||
		strings.Contains(lower, "maptiler") || strings.Contains(lower, " ") ||
		strings.Contains(lower, "your_api") {
		return false
	}
	for _, r := range s {
		if !(unicode.IsLetter(r) || unicode.IsDigit(r) || r == '-' || r == '_') {
			return false
		}
	}
	return true
}

func enqueueTileFetch(key string, state *AppState) {
	fetchMu.Lock()
	if fetching[key] {
		fetchMu.Unlock()
		return
	}
	if until, ok := tileFailUntil[key]; ok && time.Now().Before(until) {
		fetchMu.Unlock()
		return
	}
	fetching[key] = true
	fetchMu.Unlock()

	job := tileJob{key: key, state: state}
	select {
	case tileQueue <- job:
	default:
		// Queue full — allow retry on a later frame.
		fetchMu.Lock()
		delete(fetching, key)
		fetchMu.Unlock()
	}
}

func tileWorker() {
	client := &http.Client{Timeout: 8 * time.Second}
	for job := range tileQueue {
		ok := fetchOneTile(client, job.key, job.state)
		fetchMu.Lock()
		delete(fetching, job.key)
		if !ok {
			tileFailUntil[job.key] = time.Now().Add(1500 * time.Millisecond)
			// Invalidate AFTER backoff expires so failed tiles actually retry automatically.
			scheduleDelayedMapInvalidate(job.state, 1600*time.Millisecond)
		} else {
			delete(tileFailUntil, job.key)
		}
		fetchMu.Unlock()
		if ok {
			scheduleMapInvalidate(job.state)
		}
	}
}

// providerTileURL returns the tile URL of an API-key based provider, or "" when it is not usable.
func providerTileURL(provider, theme, z, x, y string, state *AppState) string {
	switch provider {
	case "carto":
		cartoKey := strings.TrimSpace(os.Getenv("CARTO_API_KEY"))
		if ed := strings.TrimSpace(state.UI.MapTilerKeyEditor.Text()); looksLikeMapAPIKey(ed) {
			cartoKey = ed
		}
		if !looksLikeMapAPIKey(cartoKey) {
			return ""
		}
		style := "rastertiles/voyager_labels_under"
		if theme == "dark" {
			style = "dark_all"
		}
		return fmt.Sprintf("https://basemaps.cartocdn.com/%s/%s/%s/%s.png?key=%s", style, z, x, y, cartoKey)
	case "maptiler":
		apiKey := strings.TrimSpace(state.UI.MapTilerAPIKey)
		if ed := strings.TrimSpace(state.UI.MapTilerKeyEditor.Text()); looksLikeMapAPIKey(ed) {
			apiKey = ed
		}
		if !looksLikeMapAPIKey(apiKey) {
			return ""
		}
		return fmt.Sprintf("https://api.maptiler.com/maps/streets-v2/256/%s/%s/%s.png?key=%s", z, x, y, apiKey)
	}
	return ""
}

// buildTileURLs lists candidate tile sources in priority order.
func buildTileURLs(theme, z, x, y string, state *AppState) []string {
	urls := []string{
		fmt.Sprintf("https://tile.openstreetmap.org/%s/%s/%s.png", z, x, y),
		fmt.Sprintf("https://tile.openstreetmap.de/%s/%s/%s.png", z, x, y),
		fmt.Sprintf("https://a.tile.openstreetmap.fr/hot/%s/%s/%s.png", z, x, y),
		fmt.Sprintf("https://b.tile.openstreetmap.fr/hot/%s/%s/%s.png", z, x, y),
		// Esri World Street (raster FOSS-friendly fallback; note z/y/x order).
		fmt.Sprintf("https://server.arcgisonline.com/ArcGIS/rest/services/World_Street_Map/MapServer/tile/%s/%s/%s", z, y, x),
		fmt.Sprintf("https://a.tile.openstreetmap.fr/osmfr/%s/%s/%s.png", z, x, y),
	}

	provider := strings.ToLower(strings.TrimSpace(os.Getenv("MAP_TILE_PROVIDER")))
	if providerURL := providerTileURL(provider, theme, z, x, y, state); providerURL != "" {
		urls = append([]string{providerURL}, urls...)
	}
	return urls
}

// downloadTileImage fetches and validates a single 256×256 tile image.
func downloadTileImage(client *http.Client, tileURL string) (image.Image, bool) {
	req, err := http.NewRequest("GET", tileURL, nil)
	if err != nil {
		return nil, false
	}
	if runtime.GOOS != "js" {
		req.Header.Set("User-Agent", UserAgentApp+" (local map; github.com/Niutaq/Gix)")
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, false
	}
	data, readErr := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	// Reject Carto keyless watermark (~2.5KB) and other tiny error PNGs.
	if readErr != nil || resp.StatusCode != http.StatusOK || len(data) < 4000 {
		return nil, false
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, false
	}
	b := img.Bounds()
	if b.Dx() != 256 || b.Dy() != 256 {
		return nil, false
	}
	return img, true
}

// downsampleTileBlur builds a tiny area-averaged thumbnail that Gio linearly upscales into a smooth blur.
func downsampleTileBlur(src image.Image, dstSize int) *image.NRGBA {
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 || dstSize <= 0 {
		return nil
	}
	dst := image.NewNRGBA(image.Rect(0, 0, dstSize, dstSize))
	blockW := w / dstSize
	blockH := h / dstSize
	if blockW < 1 {
		blockW = 1
	}
	if blockH < 1 {
		blockH = 1
	}
	for dy := 0; dy < dstSize; dy++ {
		sy0 := b.Min.Y + dy*h/dstSize
		for dx := 0; dx < dstSize; dx++ {
			sx0 := b.Min.X + dx*w/dstSize
			var rSum, gSum, bSum, aSum, count uint64
			for py := 0; py < blockH; py += 2 {
				for px := 0; px < blockW; px += 2 {
					r, g, bl, a := src.At(sx0+px, sy0+py).RGBA()
					rSum += uint64(r >> 8)
					gSum += uint64(g >> 8)
					bSum += uint64(bl >> 8)
					aSum += uint64(a >> 8)
					count++
				}
			}
			if count == 0 {
				continue
			}
			dst.SetNRGBA(dx, dy, color.NRGBA{
				R: uint8(rSum / count),
				G: uint8(gSum / count),
				B: uint8(bSum / count),
				A: uint8(aSum / count),
			})
		}
	}
	return dst
}

// storeTileImage caches a decoded tile along with a blurred preview mip for progressive reveal.
func storeTileImage(key string, img image.Image) {
	sharpOp := paint.NewImageOp(img)
	sharpOp.Filter = paint.FilterLinear

	var blurOp paint.ImageOp
	if runtime.GOOS != "js" {
		if thumb := downsampleTileBlur(img, 16); thumb != nil {
			blurOp = paint.NewImageOp(thumb)
			blurOp.Filter = paint.FilterLinear
		}
	}

	tileCacheMu.Lock()
	defer tileCacheMu.Unlock()
	if len(tileCache) >= maxTileCacheEntries {
		for oldKey := range tileCache {
			delete(tileCache, oldKey)
			break
		}
	}
	tileCache[key] = cachedTile{
		sharp:    sharpOp,
		blurred:  blurOp,
		loadedAt: time.Now(),
	}
}

// fetchOneTile loads one FOSS raster tile. Default: OpenStreetMap (no API key).
func fetchOneTile(client *http.Client, key string, state *AppState) bool {
	parts := strings.Split(key, "/")
	if len(parts) != 5 { // v7/theme/z/x/y
		return false
	}
	theme, z, x, y := parts[1], parts[2], parts[3], parts[4]

	for _, tileURL := range buildTileURLs(theme, z, x, y, state) {
		img, ok := downloadTileImage(client, tileURL)
		if !ok {
			continue
		}
		storeTileImage(key, img)
		return true
	}
	return false
}

// latLonToTile is a function that re-tiles latitude and longitude into tile values
func latLonToTile(lat, lon float64, zoom int) (float64, float64) {
	latRad := lat * math.Pi / 180
	n := math.Pow(2, float64(zoom))
	x := (lon + 180) / 360 * n
	y := (1 - math.Log(math.Tan(latRad)+1/math.Cos(latRad))/math.Pi) / 2 * n
	return x, y
}

// tileToLatLon is a function that tiles coords into latitude and longitude values
func tileToLatLon(x, y float64, zoom int) (float64, float64) {
	n := math.Pow(2, float64(zoom))
	lon := x/n*360.0 - 180.0
	latRad := math.Atan(math.Sinh(math.Pi * (1 - 2*y/n)))
	lat := latRad * 180.0 / math.Pi
	return lat, lon
}

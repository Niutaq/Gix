package utilities

import (
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"net/http"
	"os"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"

	"gioui.org/font"
	"gioui.org/layout"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget/material"
)

const defaultOpenCostAPIURL = "http://127.0.0.1:9003/allocation/compute?window=1d&aggregate=namespace"

func openCostEndpointURL() string {
	if raw := strings.TrimSpace(os.Getenv("OPENCOST_API_URL")); raw != "" {
		return raw
	}
	return defaultOpenCostAPIURL
}

// enrichFinOpsWithOpenCostAndFlow fetches FOCUS cost-flow (/api/v1/finops/flow) and optional live OpenCost cluster allocation (:9003).
func enrichFinOpsWithOpenCostAndFlow(client *http.Client, apiFinOpsURL string, status *FinOpsStatus) {
	if status == nil {
		return
	}
	// 1. Fetch FOCUS cost-flow edges and 24h hourly series from Gix API.
	if apiFinOpsURL != "" {
		flowURL := strings.TrimRight(apiFinOpsURL, "/") + "/flow"
		if edges, hourly, total, ok := fetchFinOpsFlow(client, flowURL); ok {
			status.FlowEdges = edges
			status.HourlySpend = hourly
			status.FlowTotal24h = total
		}
	}

	// 2. Probe local OpenCost allocation API when running natively (skip in browser WASM).
	if runtime.GOOS == "js" {
		return
	}
	endpoint := openCostEndpointURL()
	status.OpenCostEndpoint = endpoint
	ocClient := &http.Client{Timeout: 2 * time.Second}
	if namespaces, total, ok := fetchOpenCostAllocation(ocClient, endpoint); ok {
		status.OpenCostOnline = true
		status.OpenCostNamespaces = namespaces
		status.OpenCostTotal24h = total
	}
}

func fetchFinOpsFlow(client *http.Client, flowURL string) ([]FinOpsFlowEdge, []FinOpsHourlyPoint, float64, bool) {
	resp, err := client.Get(flowURL)
	if err != nil {
		return nil, nil, 0, false
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, nil, 0, false
	}
	var payload struct {
		TotalUSD float64             `json:"total_usd"`
		Edges    []FinOpsFlowEdge    `json:"edges"`
		Hourly   []FinOpsHourlyPoint `json:"hourly"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		return nil, nil, 0, false
	}
	return payload.Edges, payload.Hourly, payload.TotalUSD, true
}

func fetchOpenCostAllocation(client *http.Client, endpoint string) ([]OpenCostNamespaceCost, float64, bool) {
	resp, err := client.Get(endpoint)
	if err != nil {
		return nil, 0, false
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, 0, false
	}
	var payload struct {
		Code int `json:"code"`
		Data []map[string]struct {
			Name            string  `json:"name"`
			CPUCost         float64 `json:"cpuCost"`
			RAMCost         float64 `json:"ramCost"`
			TotalCost       float64 `json:"totalCost"`
			TotalEfficiency float64 `json:"totalEfficiency"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil || len(payload.Data) == 0 {
		return nil, 0, false
	}

	var out []OpenCostNamespaceCost
	var total float64
	for ns, item := range payload.Data[0] {
		if strings.HasPrefix(ns, "__") || item.TotalCost <= 0 {
			continue
		}
		name := item.Name
		if name == "" {
			name = ns
		}
		out = append(out, OpenCostNamespaceCost{
			Namespace:  name,
			CPUCost:    item.CPUCost,
			RAMCost:    item.RAMCost,
			TotalCost:  item.TotalCost,
			Efficiency: item.TotalEfficiency,
		})
		total += item.TotalCost
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].TotalCost > out[j].TotalCost
	})
	return out, total, true
}

type costShareSlice struct {
	Name  string
	USD   float64
	Color color.NRGBA
}

func categoryChartColor(cat string) color.NRGBA {
	switch strings.ToLower(cat) {
	case "ai":
		return color.NRGBA{R: 255, G: 190, B: 20, A: 255}
	case "compute":
		return color.NRGBA{R: 56, G: 189, B: 248, A: 255}
	case "network":
		return color.NRGBA{R: 52, G: 211, B: 153, A: 255}
	case "storage":
		return color.NRGBA{R: 168, G: 85, B: 247, A: 255}
	default:
		return color.NRGBA{R: 148, G: 163, B: 184, A: 255}
	}
}

func buildCostShares(finOps FinOpsStatus) ([]costShareSlice, float64) {
	var out []costShareSlice
	var total float64
	if len(finOps.FlowEdges) > 0 {
		agg := make(map[string]float64)
		for _, e := range finOps.FlowEdges {
			if e.USD <= 0 {
				continue
			}
			agg[e.Category] += e.USD
			total += e.USD
		}
		for cat, usd := range agg {
			out = append(out, costShareSlice{Name: cat, USD: usd, Color: categoryChartColor(cat)})
		}
	} else {
		for cat, raw := range finOps.ServiceBreakdown {
			usd, err := strconv.ParseFloat(raw, 64)
			if err != nil || usd <= 0 {
				continue
			}
			out = append(out, costShareSlice{Name: cat, USD: usd, Color: categoryChartColor(cat)})
			total += usd
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].USD > out[j].USD })
	return out, total
}

// layoutOpenCostSection renders live FOCUS charts (category share, 24h hourly trend, and OpenCost CPU/RAM bars).
func layoutOpenCostSection(gtx layout.Context, theme *material.Theme, finOps FinOpsStatus) layout.Dimensions {
	statusLabel := "FOCUS App Estimator · Active"
	statusCol := color.NRGBA{R: 52, G: 211, B: 153, A: 255}
	subNote := "Cluster OpenCost (:9003) optional: install kubectl and run task finops:bootstrap"
	if finOps.OpenCostOnline {
		statusLabel = fmt.Sprintf("OpenCost (:9003) · Live · $%.4f / 24h", finOps.OpenCostTotal24h)
		statusCol = color.NRGBA{R: 52, G: 199, B: 89, A: 255}
		subNote = ""
	}

	var children []layout.FlexChild
	children = append(children,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			lbl := newCaption(theme, "COST CHARTS & FOCUS ALLOCATION")
			lbl.Color = color.NRGBA{R: 0, G: 220, B: 150, A: 255}
			lbl.Font.Weight = font.Bold
			return layout.Inset{Bottom: unit.Dp(6)}.Layout(gtx, lbl.Layout)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			lbl := newCaption(theme, statusLabel)
			lbl.Color = statusCol
			lbl.Font.Weight = font.Bold
			return layout.Inset{Bottom: unit.Dp(4)}.Layout(gtx, lbl.Layout)
		}),
	)
	if subNote != "" {
		children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			lbl := newCaption(theme, subNote)
			lbl.Color = color.NRGBA{R: 135, G: 142, B: 158, A: 255}
			lbl.TextSize = unit.Sp(10)
			return layout.Inset{Bottom: unit.Dp(10)}.Layout(gtx, lbl.Layout)
		}))
	}

	// 1. FOCUS Stacked Share Bar Chart (always rendered when any category spend exists)
	shares, shareTotal := buildCostShares(finOps)
	if len(shares) > 0 && shareTotal > 0 {
		children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layoutStackedShareChart(gtx, theme, shares, shareTotal)
		}))
	}

	// 2. 24h Hourly Spend Column Chart (live from Timescale provider_unit_costs)
	if len(finOps.HourlySpend) > 0 {
		children = append(children, layout.Rigid(layout.Spacer{Height: unit.Dp(10)}.Layout))
		children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layoutHourlySpendChart(gtx, theme, finOps.HourlySpend)
		}))
	}

	// 3. OpenCost Kubernetes Namespace CPU + RAM Stacked Chart (when :9003 is live)
	if finOps.OpenCostOnline && len(finOps.OpenCostNamespaces) > 0 {
		children = append(children, layout.Rigid(layout.Spacer{Height: unit.Dp(12)}.Layout))
		children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			lbl := newCaption(theme, "OPENCOST CLUSTER (CPU BLUE / RAM VIOLET)")
			lbl.Color = color.NRGBA{R: 56, G: 189, B: 248, A: 255}
			lbl.Font.Weight = font.Bold
			return layout.Inset{Bottom: unit.Dp(6)}.Layout(gtx, lbl.Layout)
		}))
		maxCost := finOps.OpenCostNamespaces[0].TotalCost
		if maxCost <= 0 {
			maxCost = 1
		}
		limit := len(finOps.OpenCostNamespaces)
		if limit > 5 {
			limit = 5
		}
		for i := 0; i < limit; i++ {
			ns := finOps.OpenCostNamespaces[i]
			cpuRatio := float32(ns.CPUCost / maxCost)
			ramRatio := float32(ns.RAMCost / maxCost)
			totRatio := float32(ns.TotalCost / maxCost)
			if totRatio < 0.06 {
				totRatio = 0.06
			}
			children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layoutStackedCPURAMBarRow(gtx, theme,
					fmt.Sprintf("%s  (eff %.0f%%)", ns.Namespace, ns.Efficiency*100),
					fmt.Sprintf("$%.4f", ns.TotalCost),
					cpuRatio, ramRatio, totRatio,
				)
			}))
		}
	}

	return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
}

func layoutStackedShareChart(gtx layout.Context, theme *material.Theme, shares []costShareSlice, total float64) layout.Dimensions {
	cardBg := color.NRGBA{R: 20, G: 22, B: 28, A: 255}
	return layout.Stack{}.Layout(gtx,
		layout.Expanded(func(gtx layout.Context) layout.Dimensions {
			sz := gtx.Constraints.Min
			paint.FillShape(gtx.Ops, cardBg, clip.UniformRRect(image.Rectangle{Max: sz}, gtx.Dp(unit.Dp(10))).Op(gtx.Ops))
			return layout.Dimensions{Size: sz}
		}),
		layout.Stacked(func(gtx layout.Context) layout.Dimensions {
			return layout.UniformInset(unit.Dp(10)).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				var rows []layout.FlexChild
				rows = append(rows, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					gtx.Constraints.Min.X = gtx.Constraints.Max.X
					return layout.Flex{Axis: layout.Horizontal, Spacing: layout.SpaceBetween}.Layout(gtx,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							lbl := newCaption(theme, "FOCUS SHARE (24H)")
							lbl.Color = color.NRGBA{R: 170, G: 178, B: 194, A: 255}
							lbl.Font.Weight = font.Bold
							lbl.TextSize = unit.Sp(10)
							return lbl.Layout(gtx)
						}),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							lbl := newCaption(theme, fmt.Sprintf("$%.4f", total))
							lbl.Color = AppColors.Accent1
							lbl.Font.Weight = font.Bold
							lbl.TextSize = unit.Sp(10)
							return lbl.Layout(gtx)
						}),
					)
				}))
				rows = append(rows, layout.Rigid(layout.Spacer{Height: unit.Dp(6)}.Layout))

				// Proportional segmented bar
				rows = append(rows, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					w := gtx.Constraints.Max.X
					h := gtx.Dp(unit.Dp(10))
					if w < 10 {
						w = 10
					}
					track := image.Rectangle{Max: image.Pt(w, h)}
					paint.FillShape(gtx.Ops, color.NRGBA{R: 38, G: 42, B: 52, A: 255}, clip.UniformRRect(track, h/2).Op(gtx.Ops))
					clipStack := clip.UniformRRect(track, h/2).Push(gtx.Ops)
					x := 0
					for idx, s := range shares {
						segW := int(float64(w) * (s.USD / total))
						if idx == len(shares)-1 {
							segW = w - x
						} else if segW < 3 {
							segW = 3
						}
						if x+segW > w {
							segW = w - x
						}
						if segW > 0 {
							paint.FillShape(gtx.Ops, s.Color, clip.Rect(image.Rect(x, 0, x+segW, h)).Op())
							x += segW
						}
					}
					clipStack.Pop()
					return layout.Dimensions{Size: image.Pt(w, h)}
				}))
				rows = append(rows, layout.Rigid(layout.Spacer{Height: unit.Dp(8)}.Layout))

				maxUSD := shares[0].USD
				if maxUSD <= 0 {
					maxUSD = 1
				}
				for _, s := range shares {
					pct := (s.USD / total) * 100
					ratio := float32(s.USD / maxUSD)
					if ratio < 0.06 {
						ratio = 0.06
					}
					slice := s
					rows = append(rows, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return layoutCostBarRow(gtx, theme,
							fmt.Sprintf("%s  (%.0f%%)", slice.Name, pct),
							fmt.Sprintf("$%.4f", slice.USD),
							ratio,
							slice.Color,
						)
					}))
				}
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx, rows...)
			})
		}),
	)
}

func layoutHourlySpendChart(gtx layout.Context, theme *material.Theme, pts []FinOpsHourlyPoint) layout.Dimensions {
	maxVal := 0.0
	for _, p := range pts {
		if p.USD > maxVal {
			maxVal = p.USD
		}
	}
	if maxVal <= 0 {
		maxVal = 0.0001
	}

	cardBg := color.NRGBA{R: 20, G: 22, B: 28, A: 255}
	return layout.Stack{}.Layout(gtx,
		layout.Expanded(func(gtx layout.Context) layout.Dimensions {
			sz := gtx.Constraints.Min
			paint.FillShape(gtx.Ops, cardBg, clip.UniformRRect(image.Rectangle{Max: sz}, gtx.Dp(unit.Dp(10))).Op(gtx.Ops))
			return layout.Dimensions{Size: sz}
		}),
		layout.Stacked(func(gtx layout.Context) layout.Dimensions {
			return layout.UniformInset(unit.Dp(10)).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						gtx.Constraints.Min.X = gtx.Constraints.Max.X
						return layout.Flex{Axis: layout.Horizontal, Spacing: layout.SpaceBetween}.Layout(gtx,
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								lbl := newCaption(theme, "24H HOURLY BURN")
								lbl.Color = color.NRGBA{R: 170, G: 178, B: 194, A: 255}
								lbl.Font.Weight = font.Bold
								lbl.TextSize = unit.Sp(10)
								return lbl.Layout(gtx)
							}),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								lbl := newCaption(theme, fmt.Sprintf("Peak $%.4f/h", maxVal))
								lbl.Color = AppColors.Accent1
								lbl.Font.Weight = font.Bold
								lbl.TextSize = unit.Sp(10)
								return lbl.Layout(gtx)
							}),
						)
					}),
					layout.Rigid(layout.Spacer{Height: unit.Dp(8)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						w := gtx.Constraints.Max.X
						h := gtx.Dp(unit.Dp(64))
						if w < 40 {
							w = 40
						}
						// Subtle horizontal grid lines
						gridCol := color.NRGBA{R: 255, G: 255, B: 255, A: 18}
						paint.FillShape(gtx.Ops, gridCol, clip.Rect(image.Rect(0, h/2, w, h/2+1)).Op())
						paint.FillShape(gtx.Ops, gridCol, clip.Rect(image.Rect(0, h-1, w, h)).Op())

						n := len(pts)
						gap := gtx.Dp(unit.Dp(3))
						slotW := w / max(n, 1)
						barW := slotW - gap
						if barW > gtx.Dp(unit.Dp(18)) {
							barW = gtx.Dp(unit.Dp(18))
						}
						if barW < 4 {
							barW = 4
						}
						totalBarsW := n*barW + (n-1)*gap
						startX := 0
						if totalBarsW < w {
							startX = (w - totalBarsW) / 2
						}
						for i, p := range pts {
							bh := int(float64(h-6) * (p.USD / maxVal))
							if bh < 4 {
								bh = 4
							}
							x0 := startX + i*(barW+gap)
							x1 := x0 + barW
							if x1 > w {
								x1 = w
							}
							y0 := h - bh
							col := color.NRGBA{R: 255, G: 190, B: 20, A: 190}
							if i == n-1 {
								col = AppColors.Accent1
							}
							paint.FillShape(gtx.Ops, col, clip.UniformRRect(image.Rect(x0, y0, x1, h), 3).Op(gtx.Ops))
						}
						return layout.Dimensions{Size: image.Pt(w, h)}
					}),
					layout.Rigid(layout.Spacer{Height: unit.Dp(4)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						gtx.Constraints.Min.X = gtx.Constraints.Max.X
						firstLabel := pts[0].Hour
						lastLabel := pts[len(pts)-1].Hour
						return layout.Flex{Axis: layout.Horizontal, Spacing: layout.SpaceBetween}.Layout(gtx,
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								lbl := newCaption(theme, firstLabel)
								lbl.Color = color.NRGBA{R: 120, G: 128, B: 145, A: 255}
								lbl.TextSize = unit.Sp(9)
								return lbl.Layout(gtx)
							}),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								lbl := newCaption(theme, lastLabel)
								lbl.Color = color.NRGBA{R: 120, G: 128, B: 145, A: 255}
								lbl.TextSize = unit.Sp(9)
								return lbl.Layout(gtx)
							}),
						)
					}),
				)
			})
		}),
	)
}

func layoutStackedCPURAMBarRow(gtx layout.Context, theme *material.Theme, leftText, rightText string, cpuRatio, ramRatio, totalRatio float32) layout.Dimensions {
	if totalRatio > 1 {
		totalRatio = 1
	}
	return layout.Inset{Bottom: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				gtx.Constraints.Min.X = gtx.Constraints.Max.X
				return layout.Flex{Axis: layout.Horizontal, Spacing: layout.SpaceBetween}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						lbl := newCaption(theme, leftText)
						lbl.Color = color.NRGBA{R: 205, G: 210, B: 222, A: 255}
						return lbl.Layout(gtx)
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						lbl := newCaption(theme, rightText)
						lbl.Color = color.NRGBA{R: 245, G: 247, B: 252, A: 255}
						lbl.Font.Weight = font.Bold
						return lbl.Layout(gtx)
					}),
				)
			}),
			layout.Rigid(layout.Spacer{Height: unit.Dp(3)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				w := gtx.Constraints.Max.X
				h := gtx.Dp(unit.Dp(6))
				if h < 5 {
					h = 5
				}
				track := image.Rectangle{Max: image.Pt(w, h)}
				paint.FillShape(gtx.Ops, color.NRGBA{R: 40, G: 44, B: 56, A: 255}, clip.UniformRRect(track, h/2).Op(gtx.Ops))
				clipStack := clip.UniformRRect(track, h/2).Push(gtx.Ops)
				cpuW := int(float32(w) * cpuRatio)
				ramW := int(float32(w) * ramRatio)
				totW := int(float32(w) * totalRatio)
				if cpuW+ramW == 0 {
					cpuW = totW
				}
				if cpuW > 0 {
					paint.FillShape(gtx.Ops, color.NRGBA{R: 56, G: 189, B: 248, A: 255}, clip.Rect(image.Rect(0, 0, cpuW, h)).Op())
				}
				if ramW > 0 {
					end := cpuW + ramW
					if end > w {
						end = w
					}
					paint.FillShape(gtx.Ops, color.NRGBA{R: 168, G: 85, B: 247, A: 255}, clip.Rect(image.Rect(cpuW, 0, end, h)).Op())
				}
				clipStack.Pop()
				return layout.Dimensions{Size: image.Pt(w, h)}
			}),
		)
	})
}

func layoutCostBarRow(gtx layout.Context, theme *material.Theme, leftText, rightText string, ratio float32, barColor color.NRGBA) layout.Dimensions {
	if ratio > 1 {
		ratio = 1
	}
	return layout.Inset{Bottom: unit.Dp(7)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				gtx.Constraints.Min.X = gtx.Constraints.Max.X
				return layout.Flex{Axis: layout.Horizontal, Spacing: layout.SpaceBetween}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						lbl := newCaption(theme, leftText)
						lbl.Color = color.NRGBA{R: 205, G: 210, B: 222, A: 255}
						return lbl.Layout(gtx)
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						lbl := newCaption(theme, rightText)
						lbl.Color = color.NRGBA{R: 245, G: 247, B: 252, A: 255}
						lbl.Font.Weight = font.Bold
						return lbl.Layout(gtx)
					}),
				)
			}),
			layout.Rigid(layout.Spacer{Height: unit.Dp(3)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				w := gtx.Constraints.Max.X
				h := gtx.Dp(unit.Dp(5))
				if h < 4 {
					h = 4
				}
				bg := color.NRGBA{R: 40, G: 44, B: 56, A: 255}
				paint.FillShape(gtx.Ops, bg, clip.UniformRRect(image.Rectangle{Max: image.Pt(w, h)}, h/2).Op(gtx.Ops))
				fillW := int(float32(w) * ratio)
				if fillW < h {
					fillW = h
				}
				if fillW > w {
					fillW = w
				}
				paint.FillShape(gtx.Ops, barColor, clip.UniformRRect(image.Rectangle{Max: image.Pt(fillW, h)}, h/2).Op(gtx.Ops))
				return layout.Dimensions{Size: image.Pt(w, h)}
			}),
		)
	})
}

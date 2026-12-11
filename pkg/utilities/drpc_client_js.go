//go:build js && wasm

package utilities

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"syscall/js"
	"time"

	"gioui.org/app"

	pb "github.com/Niutaq/Gix/api/proto/v1"
)

func wasmOrigin() string {
	loc := js.Global().Get("location")
	if !loc.IsUndefined() && !loc.IsNull() {
		origin := strings.TrimRight(strings.TrimSpace(loc.Get("origin").String()), "/")
		if strings.HasPrefix(origin, "http://") || strings.HasPrefix(origin, "https://") {
			return origin
		}
	}
	return "http://127.0.0.1:8080"
}

// StartDRPCStream polls the same-origin Gix HTTP API in WebAssembly (browsers cannot open raw TCP dRPC sockets).
func StartDRPCStream(window *app.Window, state *AppState, _ string) {
	client := &http.Client{Timeout: 8 * time.Second}
	healthURL := wasmOrigin() + "/health"

	checkHealth := func() bool {
		resp, err := client.Get(healthURL)
		if err != nil {
			state.IsConnected.Store(false)
			window.Invalidate()
			return false
		}
		_ = resp.Body.Close()
		ok := resp.StatusCode == http.StatusOK
		state.IsConnected.Store(ok)
		window.Invalidate()
		return ok
	}

	checkHealth()
	ticker := time.NewTicker(20 * time.Second)
	defer ticker.Stop()
	for range ticker.C {
		if checkHealth() {
			curr := state.UI.Currency
			if curr == "" {
				curr = "EUR"
			}
			FetchAllRatesRPC(window, state, "", curr)
		}
	}
}

// FetchAllRatesRPC fetches rates for all loaded cantors over HTTP in WebAssembly.
func FetchAllRatesRPC(window *app.Window, state *AppState, _ string, currency string) {
	defer func() {
		state.IsLoading.Store(false)
		window.Invalidate()
	}()

	state.CantorsMu.RLock()
	ids := make([]int, 0, len(state.Cantors))
	for _, c := range state.Cantors {
		if c != nil && c.ID > 0 {
			ids = append(ids, c.ID)
		}
	}
	state.CantorsMu.RUnlock()
	if len(ids) == 0 {
		return
	}

	base := wasmOrigin() + "/api/v1/rates"
	client := &http.Client{Timeout: 10 * time.Second}

	var (
		wg      sync.WaitGroup
		mu      sync.Mutex
		results []*pb.RateResponse
		sem     = make(chan struct{}, 6)
	)

	for _, id := range ids {
		wg.Add(1)
		sem <- struct{}{}
		go func(cantorID int) {
			defer wg.Done()
			defer func() { <-sem }()

			u := fmt.Sprintf("%s?cantor_id=%d&currency=%s", base, cantorID, url.QueryEscape(currency))
			resp, err := client.Get(u)
			if err != nil {
				return
			}
			defer func() { _ = resp.Body.Close() }()
			if resp.StatusCode != http.StatusOK {
				return
			}
			var item struct {
				CantorID  int32  `json:"cantorId"`
				Currency  string `json:"currency"`
				BuyRate   string `json:"buyRate"`
				SellRate  string `json:"sellRate"`
				Change24H int64  `json:"change24h"`
			}
			if err := json.NewDecoder(resp.Body).Decode(&item); err != nil {
				return
			}
			cid := item.CantorID
			if cid == 0 {
				cid = int32(cantorID)
			}
			mu.Lock()
			results = append(results, &pb.RateResponse{
				CantorId:  cid,
				Currency:  currency,
				BuyRate:   item.BuyRate,
				SellRate:  item.SellRate,
				Change24H: item.Change24H,
			})
			mu.Unlock()
		}(id)
	}
	wg.Wait()

	if len(results) > 0 {
		state.IsConnected.Store(true)
		updateStateWithRates(state, results, currency)
		SaveCache(state)
	}
}

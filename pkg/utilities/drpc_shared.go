package utilities

import (
	"fmt"
	"net"
	"strings"
	"time"

	"gioui.org/app"

	pb "github.com/Niutaq/Gix/api/proto/v1"
	"github.com/Niutaq/Gix/pkg/scrapers"
)

// sanitizeIngestPair rejects inverted / out-of-band rates before they hit the vault UI.
func sanitizeIngestPair(currency, buy, sell string) (string, string, string) {
	ok, b, s := scrapers.SanitizePairForCurrency(currency, buy, sell)
	if !ok {
		return "", "", "bad_rate"
	}
	return b, s, ""
}

// updateStateWithRates updates rates in the shared vault.
func updateStateWithRates(state *AppState, results []*pb.RateResponse, currency string) {
	state.Vault.Mu.Lock()
	defer state.Vault.Mu.Unlock()

	if state.Vault.Rates == nil {
		state.Vault.Rates = make(map[string]map[string]*CantorEntry)
	}
	if state.Vault.Rates[currency] == nil {
		state.Vault.Rates[currency] = make(map[string]*CantorEntry)
	}

	for _, rate := range results {
		idStr := fmt.Sprintf("%d", rate.CantorId)

		entry, ok := state.Vault.Rates[currency][idStr]
		if !ok {
			entry = &CantorEntry{
				AppearanceSpring: Spring{Current: 0, Target: 1, Tension: 150, Friction: 22},
			}
			state.Vault.Rates[currency][idStr] = entry
		}

		buy, sell, errMsg := sanitizeIngestPair(currency, rate.BuyRate, rate.SellRate)
		if errMsg != "" {
			entry.Error = errMsg
			entry.Rate.BuyRate, entry.Rate.SellRate = "", ""
			RefreshDisplayStrings(entry)
			continue
		}

		entry.Rate.BuyRate = buy
		entry.Rate.SellRate = sell
		entry.Rate.Change24h = float64(rate.Change24H) / 100.0
		entry.LoadedAt = time.Now()
		entry.Error = ""
		RefreshDisplayStrings(entry)
	}
}

// UpdateStateWithRate safely updates the application state with a new rate and triggers a UI refresh.
func UpdateStateWithRate(window *app.Window, state *AppState, rate *pb.RateResponse) {
	state.Vault.Mu.Lock()
	defer state.Vault.Mu.Unlock()

	currency := rate.Currency
	if currency == "" {
		return
	}

	if state.Vault.Rates == nil {
		state.Vault.Rates = make(map[string]map[string]*CantorEntry)
	}
	if state.Vault.Rates[currency] == nil {
		state.Vault.Rates[currency] = make(map[string]*CantorEntry)
	}

	idStr := fmt.Sprintf("%d", rate.CantorId)

	entry, ok := state.Vault.Rates[currency][idStr]
	if !ok {
		entry = &CantorEntry{
			AppearanceSpring: Spring{Current: 0, Target: 1, Tension: 150, Friction: 22},
		}
		state.Vault.Rates[currency][idStr] = entry
	}

	buy, sell, errMsg := sanitizeIngestPair(currency, rate.BuyRate, rate.SellRate)
	if errMsg != "" {
		entry.Error = errMsg
		entry.Rate.BuyRate, entry.Rate.SellRate = "", ""
		RefreshDisplayStrings(entry)
		window.Invalidate()
		return
	}

	if entry.Rate.BuyRate != buy || entry.Rate.SellRate != sell {
		entry.UpdatePulse = 1.0
		entry.LastUpdate = time.Now()
	}

	entry.Rate.BuyRate = buy
	entry.Rate.SellRate = sell
	entry.Rate.Change24h = float64(rate.Change24H) / 100.0
	entry.LoadedAt = time.Now()
	entry.Error = ""
	RefreshDisplayStrings(entry)

	window.Invalidate()
}

// DeriveDRPCTarget parses the given API URL, extracts the host, and appends a default port of 8081 for dRPC connections.
func DeriveDRPCTarget(apiURL string) string {
	host := apiURL
	if strings.HasPrefix(host, "http://") {
		host = host[7:]
	} else if strings.HasPrefix(host, "https://") {
		host = host[8:]
	}

	if idx := strings.Index(host, "/"); idx != -1 {
		host = host[:idx]
	}

	h, _, err := net.SplitHostPort(host)
	if err != nil {
		if strings.Contains(err.Error(), "missing port") {
			h = host
		} else {
			return "localhost:8081"
		}
	}

	if h == "" {
		return "localhost:8081"
	}

	return h + ":8081"
}

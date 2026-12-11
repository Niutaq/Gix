package utilities

import (
	// Standard libraries
	"encoding/json"
	"log"
	"time"
)

// CachedData represents the cached application state.
type CachedData struct {
	Cantors  map[string]*CantorInfo             `json:"cantors"`
	Rates    map[string]map[string]*CantorEntry `json:"rates"`
	HomeCity string                             `json:"homeCity,omitempty"`
	HomeLat  float64                            `json:"homeLat,omitempty"`
	HomeLon  float64                            `json:"homeLon,omitempty"`
	SavedAt  time.Time                          `json:"savedAt"`
}

// SaveCache saves the current application state (cantors, rates, home city) to local storage.
func SaveCache(state *AppState) {
	state.CantorsMu.RLock()
	cantors := make(map[string]*CantorInfo, len(state.Cantors))
	for k, v := range state.Cantors {
		if v == nil {
			continue
		}
		copied := *v
		cantors[k] = &copied
	}
	state.CantorsMu.RUnlock()

	state.Vault.Mu.Lock()
	rates := make(map[string]map[string]*CantorEntry, len(state.Vault.Rates))
	for curr, currMap := range state.Vault.Rates {
		rates[curr] = make(map[string]*CantorEntry, len(currMap))
		for cantorID, entry := range currMap {
			if entry == nil {
				continue
			}
			copied := *entry
			rates[curr][cantorID] = &copied
		}
	}
	state.Vault.Mu.Unlock()

	data := CachedData{
		Cantors: cantors,
		Rates:   rates,
		SavedAt: time.Now(),
	}
	if !state.UI.UserLocation.IsApproximate && state.UI.UserLocation.Label != "" &&
		(state.UI.UserLocation.Latitude != 0 || state.UI.UserLocation.Longitude != 0) {
		data.HomeCity = state.UI.UserLocation.Label
		data.HomeLat = state.UI.UserLocation.Latitude
		data.HomeLon = state.UI.UserLocation.Longitude
	}

	raw, err := json.Marshal(data)
	if err != nil {
		log.Printf("Failed to encode cache: %v", err)
		return
	}
	if path, err := writeCacheBytes(raw); err != nil {
		log.Printf("Failed to save cache at %s: %v", path, err)
	} else {
		log.Printf("Cache saved to %s", path)
	}
}

// LoadCache loads the application state from local storage.
func LoadCache(state *AppState) {
	content, err := readCacheBytes()
	if err != nil {
		log.Println("No cache found or failed to open:", err)
		return
	}

	var data CachedData
	if err := json.Unmarshal(content, &data); err != nil {
		// Migration: try to load old format
		type oldCachedData struct {
			Cantors map[string]*CantorInfo  `json:"cantors"`
			Rates   map[string]*CantorEntry `json:"rates"`
			SavedAt time.Time               `json:"savedAt"`
		}
		var oldData oldCachedData
		if err2 := json.Unmarshal(content, &oldData); err2 == nil {
			log.Println("Migrating old cache format...")
			data.Cantors = oldData.Cantors
			data.SavedAt = oldData.SavedAt
			data.Rates = make(map[string]map[string]*CantorEntry)
			// Put old rates under EUR as a guess, or just leave empty and wait for first save
			data.Rates["EUR"] = oldData.Rates
		} else {
			log.Printf("Failed to decode cache (new and old format): %v", err)
			return
		}
	}

	if data.Rates == nil {
		data.Rates = make(map[string]map[string]*CantorEntry)
	}

	// Filter out 'alex' (legacy/performance issue)
	delete(data.Cantors, "alex")
	for curr := range data.Rates {
		if data.Rates[curr] == nil {
			data.Rates[curr] = make(map[string]*CantorEntry)
		}
		delete(data.Rates[curr], "alex")
	}

	state.CantorsMu.Lock()
	state.Cantors = make(map[string]*CantorInfo)
	for k, v := range data.Cantors {
		// Only migrate entries with numeric keys (IDs)
		if len(k) > 0 && k[0] >= '0' && k[0] <= '9' {
			state.Cantors[k] = v
		}
	}
	state.CantorsMu.Unlock()

	state.Vault.Mu.Lock()
	state.Vault.Rates = data.Rates
	// Reset animations so they "fly in" on startup
	for _, currMap := range state.Vault.Rates {
		for _, entry := range currMap {
			entry.AppearanceSpring.Current = 0
			entry.AppearanceSpring.Target = 1
			entry.AppearanceSpring.Velocity = 0
			entry.AppearanceSpring.Tension = 150
			entry.AppearanceSpring.Friction = 22
		}
	}
	state.Vault.Mu.Unlock()

	if data.HomeLat != 0 && data.HomeLon != 0 && InPoland(data.HomeLat, data.HomeLon) {
		state.UI.UserLocation.Latitude = data.HomeLat
		state.UI.UserLocation.Longitude = data.HomeLon
		state.UI.UserLocation.Active = true
		state.UI.UserLocation.IsApproximate = false
		state.UI.UserLocation.Label = data.HomeCity
		if data.HomeCity != "" {
			state.UI.HomeCityEditor.SetText(data.HomeCity)
		}
		log.Printf("Loaded saved home location: %s (%.4f, %.4f)", data.HomeCity, data.HomeLat, data.HomeLon)
	}

	log.Printf("Cache loaded successfully (SavedAt: %s). Cantors: %d, Currencies in cache: %d",
		data.SavedAt.Format(time.RFC3339), len(data.Cantors), len(data.Rates))
}

package utilities

import (
	// Standard libraries
	"encoding/json"
	"fmt"
	"io"
	"log"
	"math"
	"net/http"
	"net/url"
	"os"
	"runtime"
	"strconv"
	"strings"
	"time"

	"gioui.org/app"
)

// InPoland reports whether lat/lon fall inside a padded PL bounding box (Gix scope).
func InPoland(lat, lon float64) bool {
	return lat >= 49.0 && lat <= 55.1 && lon >= 14.07 && lon <= 24.25
}

// NormalizeLatLon fixes swapped PL coordinates (lon in the latitude slot).
func NormalizeLatLon(lat, lon float64) (float64, float64) {
	// Poland: lat ≈ 49–55, lon ≈ 14–24. Swapped pairs look like lat≈14–24, lon≈49–55.
	if lat >= 14.0 && lat <= 25.0 && lon >= 48.5 && lon <= 55.5 {
		return lon, lat
	}
	return lat, lon
}

// CalculateDistance returns the distance (in km) between two coordinates using the Haversine formula.
func CalculateDistance(lat1, lon1, lat2, lon2 float64) float64 {
	const R = 6371 // Radius of the Earth in km
	lat1, lon1 = NormalizeLatLon(lat1, lon1)
	lat2, lon2 = NormalizeLatLon(lat2, lon2)

	dLat := (lat2 - lat1) * (math.Pi / 180.0)
	dLon := (lon2 - lon1) * (math.Pi / 180.0)

	lat1Rad := lat1 * (math.Pi / 180.0)
	lat2Rad := lat2 * (math.Pi / 180.0)

	a := math.Sin(dLat/2)*math.Sin(dLat/2) +
		math.Sin(dLon/2)*math.Sin(dLon/2)*math.Cos(lat1Rad)*math.Cos(lat2Rad)
	c := 2 * math.Atan2(math.Sqrt(a), math.Sqrt(1-a))

	return R * c
}

// GeoLocationResponse matches the response structure from ip-api.com
type GeoLocationResponse struct {
	Status string  `json:"status"`
	City   string  `json:"city"`
	Lat    float64 `json:"lat"`
	Lon    float64 `json:"lon"`
}

// FetchUserLocation attempts to retrieve the user's real-world location.
func FetchUserLocation() (float64, float64, error) {
	lat, lon, _, err := FetchUserLocationWithSource()
	return lat, lon, err
}

// FetchUserLocationWithSource retrieves the user's location and reports whether it is approximate (IP-only).
// Order: explicit GIX_USE_DEV_COORDS=1 override → native OS location (in Poland) →
// configured GIX_DEV_COORDS fallback (when native GPS is unavailable on desktop CLI) → IP geolocation.
func FetchUserLocationWithSource() (float64, float64, bool, error) {
	if os.Getenv("GIX_USE_DEV_COORDS") == "1" {
		if lat, lon, ok := parseDevCoords(os.Getenv("GIX_DEV_COORDS")); ok {
			lat, lon = NormalizeLatLon(lat, lon)
			return lat, lon, false, nil
		}
	}

	lat, lon, err := fetchNativeLocation()
	if err == nil && lat != 0 && lon != 0 {
		lat, lon = NormalizeLatLon(lat, lon)
		if InPoland(lat, lon) {
			return lat, lon, false, nil
		}
	}

	if os.Getenv("GIX_USE_DEV_COORDS") != "0" {
		if dlat, dlon, ok := parseDevCoords(os.Getenv("GIX_DEV_COORDS")); ok {
			dlat, dlon = NormalizeLatLon(dlat, dlon)
			log.Printf("location: native GPS unavailable; using GIX_DEV_COORDS (%.4f, %.4f)", dlat, dlon)
			return dlat, dlon, false, nil
		}
	}

	lat, lon, err = fetchIPLocation()
	if err == nil && lat != 0 && lon != 0 {
		lat, lon = NormalizeLatLon(lat, lon)
		return lat, lon, true, nil
	}

	if err != nil {
		return 0, 0, true, err
	}
	return 0, 0, true, fmt.Errorf("location unavailable")
}

func parseDevCoords(envCoords string) (float64, float64, bool) {
	parts := strings.Split(envCoords, ",")
	if len(parts) != 2 {
		return 0, 0, false
	}
	lat, err1 := strconv.ParseFloat(strings.TrimSpace(parts[0]), 64)
	lon, err2 := strconv.ParseFloat(strings.TrimSpace(parts[1]), 64)
	if err1 != nil || err2 != nil {
		return 0, 0, false
	}
	return lat, lon, true
}

// DefaultStartupMaxDistanceKm is the geo filter radius applied after auto-locate on launch.
const DefaultStartupMaxDistanceKm = 50.0

// ApplyUserLocation recenters the map on lat/lon for sorting/distance.
// Pass maxDistanceKm == 0 to keep location active without hiding distant cantors.
// Clears city-search focus — Locate and city search are mutually exclusive owners of the map center.
func ApplyUserLocation(state *AppState, lat, lon float64, maxDistanceKm float64) {
	if lat == 0 && lon == 0 {
		return
	}
	lat, lon = NormalizeLatLon(lat, lon)

	state.UI.UserLocation.Latitude = lat
	state.UI.UserLocation.Longitude = lon
	state.UI.UserLocation.Active = true
	state.UI.MaxDistance = maxDistanceKm
	state.UI.DistanceSlider.Value = 0
	state.UI.MapFocus.CityName = ""
	state.UI.MapFocus.CityLat = 0
	state.UI.MapFocus.CityLon = 0
	state.UI.MapState.CenterLat = lat
	state.UI.MapState.CenterLon = lon
	state.UI.MapFocus.Latitude = lat
	state.UI.MapFocus.Longitude = lon
	if state.UI.MapState.Zoom == 0 {
		state.UI.MapState.Zoom = 12
	}
	state.UI.FilteredIDs = nil // force list re-filter
	syncGeoRadiusEditor(state)
}

// RelaxDistanceFilterIfEmpty widens/clears the radius when the current filter hides every cantor.
func RelaxDistanceFilterIfEmpty(state *AppState) {
	if !state.UI.UserLocation.Active || state.UI.MaxDistance <= 0 {
		return
	}
	if len(filterCantorList(state, state.UI.SearchEditor.Text())) > 0 {
		return
	}

	state.UI.MaxDistance = 0
	state.UI.DistanceSlider.Value = 0
	state.UI.FilteredIDs = nil
	syncGeoRadiusEditor(state)
}

// InitLocationOnStartup resolves the current device location in the background
// so every fresh launch starts centered on where the user actually is.
func InitLocationOnStartup(window *app.Window, state *AppState) {
	// Respect user's saved Home City (loaded from cache.json) instead of overwriting with coarse IP.
	if !state.UI.UserLocation.IsApproximate && state.UI.UserLocation.Label != "" &&
		(state.UI.UserLocation.Latitude != 0 || state.UI.UserLocation.Longitude != 0) {
		if state.UI.MapFocus.CityName == "" {
			ApplyUserLocation(state, state.UI.UserLocation.Latitude, state.UI.UserLocation.Longitude, 0)
			state.UI.SortMode = "DIST"
			RelaxDistanceFilterIfEmpty(state)
		}
		if window != nil {
			window.Invalidate()
		}
		return
	}

	go func() {
		lat, lon, approx, err := FetchUserLocationWithSource()
		if err != nil {
			log.Printf("startup location: %v", err)
			return
		}
		lat, lon = NormalizeLatLon(lat, lon)
		// Do not clobber a Home City set by the user while startup lookup was in flight.
		if !state.UI.UserLocation.IsApproximate && state.UI.UserLocation.Label != "" {
			return
		}
		state.UI.UserLocation.IsApproximate = approx
		// City search already owns the view — keep coords for distance, don't steal the map.
		if state.UI.MapFocus.CityName != "" {
			state.UI.UserLocation.Latitude = lat
			state.UI.UserLocation.Longitude = lon
			window.Invalidate()
			return
		}
		// Center on the user; do not hide distant seeded cantors (MaxDistance=0).
		ApplyUserLocation(state, lat, lon, 0)
		state.UI.UserLocation.IsApproximate = approx
		state.UI.SortMode = "DIST"
		RelaxDistanceFilterIfEmpty(state)
		window.Invalidate()
	}()
}

// SetHomeCityAsync geocodes a Polish city name and persists it as the user's exact Home Location.
func SetHomeCityAsync(window *app.Window, state *AppState, city string) {
	city = strings.TrimSpace(city)
	if city == "" {
		return
	}
	state.UI.HomeCityStatus = "Searching " + city + "…"
	if window != nil {
		window.Invalidate()
	}
	go func() {
		lat, lon, err := GeocodeCity(city)
		if err != nil {
			state.UI.HomeCityStatus = "Not found in Poland: " + city
			if window != nil {
				window.Invalidate()
			}
			return
		}
		state.UI.UserLocation.Latitude = lat
		state.UI.UserLocation.Longitude = lon
		state.UI.UserLocation.Active = true
		state.UI.UserLocation.IsApproximate = false
		state.UI.UserLocation.Label = city
		state.UI.HomeCityStatus = fmt.Sprintf("Saved: %s (%.4f, %.4f)", city, lat, lon)
		state.UI.FilteredIDs = nil
		SaveCache(state)
		if window != nil {
			window.Invalidate()
		}
	}()
}

// fetchIPLocation retrieves approximate location based on public IP address (HTTPS first, ip-api fallback).
func fetchIPLocation() (float64, float64, error) {
	client := http.Client{
		Timeout: 5 * time.Second,
	}

	if lat, lon, city, err := fetchIPWhoIs(&client); err == nil && InPoland(lat, lon) {
		log.Printf("location: IP geolocation (ipwho.is) resolved to %s (%.4f, %.4f) [approximate]", city, lat, lon)
		return lat, lon, nil
	}

	// Fallback: ip-api.com free tier (HTTP only).
	resp, err := client.Get("http://ip-api.com/json/") //NOSONAR
	if err != nil {
		return 0, 0, err
	}
	defer func(Body io.ReadCloser) {
		if err := Body.Close(); err != nil {
			log.Printf("location: close response: %v", err)
		}
	}(resp.Body)

	var loc GeoLocationResponse
	if err := json.NewDecoder(resp.Body).Decode(&loc); err != nil {
		return 0, 0, err
	}
	if loc.Status != "" && loc.Status != "success" {
		return 0, 0, fmt.Errorf("ip-api status: %s", loc.Status)
	}
	if !InPoland(loc.Lat, loc.Lon) {
		return 0, 0, fmt.Errorf("ip-api coordinates outside Poland: %.4f, %.4f", loc.Lat, loc.Lon)
	}

	log.Printf("location: IP geolocation (ip-api) resolved to %s (%.4f, %.4f) [approximate]", loc.City, loc.Lat, loc.Lon)
	return loc.Lat, loc.Lon, nil
}

func fetchIPWhoIs(client *http.Client) (float64, float64, string, error) {
	resp, err := client.Get("https://ipwho.is/")
	if err != nil {
		return 0, 0, "", err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return 0, 0, "", fmt.Errorf("ipwho.is status: %d", resp.StatusCode)
	}
	var out struct {
		Success   bool    `json:"success"`
		City      string  `json:"city"`
		Latitude  float64 `json:"latitude"`
		Longitude float64 `json:"longitude"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return 0, 0, "", err
	}
	if !out.Success || (out.Latitude == 0 && out.Longitude == 0) {
		return 0, 0, "", fmt.Errorf("ipwho.is lookup unsuccessful")
	}
	return out.Latitude, out.Longitude, out.City, nil
}

// NominatimResponse matches the OSM geocoding response
type NominatimResponse struct {
	Lat string `json:"lat"`
	Lon string `json:"lon"`
}

// GeocodeCity turns a city name into coordinates using OpenStreetMap Nominatim API
func GeocodeCity(city string) (float64, float64, error) {
	city = strings.TrimSpace(city)
	if city == "" {
		return 0, 0, fmt.Errorf("empty city name")
	}

	// Poland-only product: Gix is a PLN kantor monitor, not a global FX atlas.
	q := url.QueryEscape(city)
	endpoint := fmt.Sprintf("https://nominatim.openstreetmap.org/search?q=%s&format=json&limit=1&countrycodes=pl", q)

	req, err := http.NewRequest("GET", endpoint, nil)
	if err != nil {
		return 0, 0, err
	}
	if runtime.GOOS != "js" {
		req.Header.Set("User-Agent", UserAgentApp)
	}

	client := http.Client{Timeout: 5 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return 0, 0, err
	}
	defer func() { _ = resp.Body.Close() }()

	var results []NominatimResponse
	if err := json.NewDecoder(resp.Body).Decode(&results); err != nil {
		return 0, 0, err
	}

	if len(results) == 0 {
		return 0, 0, fmt.Errorf("city not found in Poland")
	}

	lat, _ := strconv.ParseFloat(results[0].Lat, 64)
	lon, _ := strconv.ParseFloat(results[0].Lon, 64)
	if !InPoland(lat, lon) {
		return 0, 0, fmt.Errorf("city outside Poland")
	}

	return lat, lon, nil
}

// syncGeoRadiusEditor keeps the Control Panel radius field aligned with MaxDistance.
func syncGeoRadiusEditor(state *AppState) {
	if state == nil {
		return
	}
	want := ""
	if state.UI.MaxDistance > 0 {
		want = strconv.FormatFloat(state.UI.MaxDistance, 'f', -1, 64)
	}
	if state.UI.GeoRadiusEditor.Text() != want {
		state.UI.GeoRadiusEditor.SetText(want)
	}
}

// applyGeoRadiusFromEditor parses the Control Panel radius field into MaxDistance (km).
// Empty / 0 = no distance filter. Invalid input is ignored until corrected.
func applyGeoRadiusFromEditor(state *AppState) {
	if state == nil {
		return
	}
	state.UI.GeoRadiusEditor.SingleLine = true
	text := strings.TrimSpace(state.UI.GeoRadiusEditor.Text())
	if text == "" {
		if state.UI.MaxDistance != 0 {
			state.UI.MaxDistance = 0
			state.UI.FilteredIDs = nil
		}
		return
	}
	km, err := strconv.ParseFloat(strings.ReplaceAll(text, ",", "."), 64)
	if err != nil || km < 0 {
		return
	}
	if km > 500 {
		km = 500
	}
	if state.UI.MaxDistance == km {
		return
	}
	state.UI.MaxDistance = km
	state.UI.FilteredIDs = nil
}

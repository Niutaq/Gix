/*
               __'                     ',:'/¯/`:,             __        '        _  '
         ,.·:'´::::::::`'·-.             /:/_/::::/';'      .:'´:::::/`:·.          /.;/';°
         '/::::::::::::::::::';           /:'     '`:/::;‘   '/::::::::/:::::/`:,     /::/:`'; °
      /;:· '´ ¯¯  `' ·-:::/'           ;         ';:';‘  /· '´ ¯¯ `'~·./:::::`;:´¯'`:;:/'
      /.'´      _         ';/' ‘          |         'i::i   '`·.             `·:;:'/      ,'/' '  ‚
   ,:     ,:'´::;'`·.,_.·'´.,    ‘       ';        ;'::i       `·.            '`'      ,·' '  '  ‚
   /     /':::::/;::::_::::::::;‘        'i        'i::i'          ';              .,·'´   °
   ,'     ;':::::'/·´¯     ¯'`·;:::¦‘        ;       'i::;'       ,·´               i:';
   'i     ';::::::'\             ';:';‘        ';       i:/'     ,·´      ,           ';::'`:., °
   ;      '`·:;:::::`'*;:'´      |/'          ';     ;/ °    ,'      ,':´';           ';::::::'`:*;'
   \          '`*^*'´         /'  ‘          ';   / °      i      ';::/ '`·,         '`·:;:::::/
      `·.,               ,.-·´                `'´       °  ';      ';/     '`·.,          '`*;/
         '`*^~·~^*'´                       ‘            '`~-·'´            `*^·–·^*'´

*/

package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	_ "net/http/pprof"
	"net/url"
	"os"
	"runtime"
	"runtime/trace"
	"time"

	"gioui.org/app"
	"gioui.org/io/key"
	"gioui.org/op"
	"gioui.org/text"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"github.com/Niutaq/Gix/pkg/types"
	"github.com/Niutaq/Gix/pkg/utilities"
)

const defaultLocalAPI = "http://127.0.0.1:8080"

// main is the entry point of the application that initializes configuration, sets up the main window, and starts the app loop.
func main() {
	apiBase := flag.String("api", defaultAPIBase(), "API base URL (default: local Gix-API or browser origin)")
	tracePath := flag.String("trace", "", "Path to write trace file")
	pprofAddr := flag.String("pprof", "", "Optional pprof listen address (e.g. 127.0.0.1:6060)")
	flag.Parse()

	if *tracePath != "" {
		f, err := os.Create(*tracePath)
		if err != nil {
			log.Fatalf("failed to create trace file: %v", err)
		}
		defer func() {
			if err := f.Close(); err != nil {
				log.Printf("failed to close trace file: %v", err)
			}
		}()
		if err := trace.Start(f); err != nil {
			log.Fatalf("failed to start trace: %v", err)
		}
		defer trace.Stop()
	}

	base := *apiBase
	if len(base) > 0 && base[len(base)-1] == '/' {
		base = base[:len(base)-1]
	}

	drpcBase := "localhost:8081"
	if parsed, err := url.Parse(base); err == nil && parsed.Hostname() != "" {
		drpcBase = net.JoinHostPort(parsed.Hostname(), "8081")
	}

	config := utilities.AppConfig{
		APICantorsURL:  base + "/api/v1/cantors",
		APIRatesURL:    base + "/api/v1/rates",
		APIHistoryURL:  base + "/api/v1/history",
		APIFinOpsURL:   base + "/api/v1/finops",
		APIDiscoverURL: base + "/api/v1/discover",
		DRPCServerURL:  drpcBase,
		MapTilerAPIKey: os.Getenv("MAPTILER_API_KEY"),
	}

	// Optional pprof server for local performance analysis (disabled by default).
	if *pprofAddr != "" {
		addr := *pprofAddr
		go func() {
			log.Printf("Pprof server started at %s", addr)
			srv := &http.Server{
				Addr:              addr,
				ReadHeaderTimeout: 10 * time.Second,
			}
			if err := srv.ListenAndServe(); err != nil {
				log.Printf("pprof server failed: %v", err)
			}
		}()
	}

	// Prepare window options
	opts := []app.Option{
		app.Title("Gix"),
		app.Size(unit.Dp(1800), unit.Dp(1280)),
	}

	window := new(app.Window)
	window.Option(opts...)

	go func() {
		if err := run(window, config); err != nil {
			log.Fatal(err)
		}
		os.Exit(0)
	}()

	app.Main()
}

// run starts the application event loop, handling window events, UI rendering, and asynchronous data loading.
func run(window *app.Window, config utilities.AppConfig) error {

	state, theme, cantorChan := setupApplication(window, config)

	// Start background services
	go utilities.StartDRPCStream(window, state, config.DRPCServerURL)
	go utilities.StartFinOpsMonitoring(window, state, config)
	utilities.InitLocationOnStartup(window, state)

	var ops op.Ops
	iconApplied := false
	for {
		switch e := window.Event().(type) {
		case app.DestroyEvent:
			return e.Err
		case app.FrameEvent:
			// Dock icon after NSApp exists (go run / Ghostty).
			if !iconApplied {
				utilities.ApplyAppIcon()
				iconApplied = true
			}
			handleFrame(window, &ops, e, state, config, cantorChan, theme)
		case key.Event:
			handleKeyEvent(window, state, e)
		}
	}
}

// handleKeyEvent handles global key shortcuts (Control Panel toggle / close).
func handleKeyEvent(window *app.Window, state *utilities.AppState, e key.Event) {
	if e.State != key.Press {
		return
	}
	// Language tumbler steals ↑↓ / Enter / Esc while open.
	if utilities.HandleLanguageWheelKey(state, window, e) {
		return
	}
	switch e.Name {
	case "F", "f":
		state.UI.IsFinOpsDashboardOpen = !state.UI.IsFinOpsDashboardOpen
		window.Invalidate()
	case key.NameEscape:
		state.UI.IsFinOpsDashboardOpen = false
		window.Invalidate()
	}
}

// setupApplication sets up the application state and theme, loading cantors asynchronously, and returns the theme and application state.
func setupApplication(window *app.Window, config utilities.AppConfig) (*utilities.AppState, *material.Theme, chan []utilities.ApiCantorResponse) {
	utilities.InitTranslations()

	state := initializeAppState(config)
	utilities.LoadCache(state)
	cantorChan := make(chan []utilities.ApiCantorResponse, 1)
	loadCantorsAsync(window, cantorChan, config)

	fonts, err := utilities.LoadFontCollection()
	if err != nil {
		log.Printf("Font load failed: %v", err)
	} else {
		log.Println("Font collection loaded successfully.")
	}

	theme := material.NewTheme()
	theme.Shaper = text.NewShaper(text.WithCollection(fonts))
	theme.FingerSize = 48

	log.Println("Application started.")
	return state, theme, cantorChan
}

// initializeAppState initializes the application state with default values.
func initializeAppState(config utilities.AppConfig) *utilities.AppState {
	state := &utilities.AppState{
		Vault: &utilities.CantorVault{
			Rates: make(map[string]map[string]*utilities.CantorEntry),
		},
		Cantors: make(map[string]*utilities.CantorInfo),
		UI: utilities.UIState{
			Language:              "EN",
			Currency:              "EUR",
			LanguageOptionButtons: make([]widget.Clickable, 16),
			CurrencyOptionButtons: make([]widget.Clickable, 17),
			ChartMode:             "BUY",
			ChartModeButtons:      make([]widget.Clickable, 2),
			SortMode:              "NAME",
			SortButtons:           make([]widget.Clickable, 4),
			Timeframe:             "7D",
			HistoryDays:           7,
			TimeframeButtons:      make([]widget.Clickable, 3),
			IntroAnim: utilities.IntroAnim{
				Active:    runtime.GOOS != "linux" && runtime.GOOS != "js",
				StartTime: time.Now(),
			},
			ControlPanelTabs: make([]widget.Clickable, 5),
			MapTilerAPIKey:   config.MapTilerAPIKey,
		},
	}
	setupUILists(state)
	return state
}

// setupUILists handles language and currency options
func setupUILists(state *utilities.AppState) {
	state.UI.LanguageOptions = types.GlobalLanguages
	state.UI.CurrencyOptions = types.GlobalCurrencies
}

// handleFrame processes the current frame event by updating state, adjusting scaling, and rendering the UI.
func handleFrame(window *app.Window, ops *op.Ops, e app.FrameEvent, state *utilities.AppState, config utilities.AppConfig, cantorChan chan []utilities.ApiCantorResponse, theme *material.Theme) {
	updateCantors(window, state, config, cantorChan)

	// Adjust scaling for Windows and Linux if UI is too small
	if runtime.GOOS == "windows" || runtime.GOOS == "linux" {
		e.Metric.PxPerDp *= 1.5
		e.Metric.PxPerSp *= 1.5
	}

	// Adjust scaling for iOS ONLY
	if runtime.GOOS == "ios" {
		e.Metric.PxPerDp *= 0.895
		e.Metric.PxPerSp *= 0.895
	}

	ops.Reset()
	gtx := app.NewContext(ops, e)

	utilities.LayoutUI(gtx, window, theme, state, config)

	e.Frame(gtx.Ops)
}

// updateCantors updates the list of cantors from the provided channel, if any.
func updateCantors(window *app.Window, state *utilities.AppState, config utilities.AppConfig, cantorChan chan []utilities.ApiCantorResponse) {
	select {
	case list := <-cantorChan:
		state.CantorsMu.Lock()

		// Clear existing cantors if we are doing a fresh discovery scan
		// This keeps the list small (max 5-10) and focused on the searched area
		if len(list) > 0 {
			for id := range state.Cantors {
				delete(state.Cantors, id)
			}
			// Also clear vault rates to avoid mixing stale data from previous cities
			state.Vault.Mu.Lock()
			for curr := range state.Vault.Rates {
				state.Vault.Rates[curr] = make(map[string]*utilities.CantorEntry)
			}
			state.Vault.Mu.Unlock()
		}

		// Keep track of active IDs
		activeIDs := make(map[string]bool)

		for _, c := range list {
			idStr := fmt.Sprintf("%d", c.ID)
			activeIDs[idStr] = true

			state.Cantors[idStr] = &utilities.CantorInfo{
				ID:          c.ID,
				DisplayName: c.DisplayName,
				Address:     c.Address,
				Latitude:    c.Latitude,
				Longitude:   c.Longitude,
				Strategy:    c.Strategy,
			}
		}

		// Remove stale cantors that were deleted on backend
		for idStr := range state.Cantors {
			if !activeIDs[idStr] {
				delete(state.Cantors, idStr)
			}
		}

		state.CantorsMu.Unlock()
		utilities.SaveCache(state)
		utilities.FetchAllRates(window, state, config)

	default:
	}
}

// loadCantorsAsync fetches cantor data from the API asynchronously, decodes it, and sends it to the provided channel.
func loadCantorsAsync(window *app.Window, out chan<- []utilities.ApiCantorResponse, config utilities.AppConfig) {
	go func() {
		client := http.Client{Timeout: 5 * time.Second}
		var list []utilities.ApiCantorResponse
		var lastErr error
		for attempt := 1; attempt <= 8; attempt++ {
			resp, err := client.Get(config.APICantorsURL)
			if err != nil {
				lastErr = err
				time.Sleep(time.Duration(attempt) * 500 * time.Millisecond)
				continue
			}
			decodeErr := json.NewDecoder(resp.Body).Decode(&list)
			_ = resp.Body.Close()
			if decodeErr != nil {
				lastErr = decodeErr
				time.Sleep(time.Duration(attempt) * 500 * time.Millisecond)
				continue
			}
			out <- list
			window.Invalidate()
			return
		}
		log.Printf("Could not fetch cantors after retries (is backend up?): %v", lastErr)
	}()
}

//go:build js && wasm

package utilities

import (
	"errors"
	"syscall/js"
	"time"
)

// fetchNativeLocation queries the browser Geolocation API (works on phones and desktops over HTTPS/localhost).
func fetchNativeLocation() (float64, float64, error) {
	nav := js.Global().Get("navigator")
	if nav.IsUndefined() || nav.IsNull() {
		return 0, 0, errors.New("navigator unavailable")
	}
	geo := nav.Get("geolocation")
	if geo.IsUndefined() || geo.IsNull() {
		return 0, 0, errors.New("geolocation unavailable")
	}

	type res struct {
		lat, lon float64
		err      error
	}
	ch := make(chan res, 1)

	onSuccess := js.FuncOf(func(_ js.Value, args []js.Value) any {
		if len(args) > 0 {
			coords := args[0].Get("coords")
			ch <- res{
				lat: coords.Get("latitude").Float(),
				lon: coords.Get("longitude").Float(),
			}
		}
		return nil
	})
	defer onSuccess.Release()

	onErr := js.FuncOf(func(_ js.Value, args []js.Value) any {
		msg := "geolocation denied"
		if len(args) > 0 && !args[0].Get("message").IsUndefined() {
			msg = args[0].Get("message").String()
		}
		ch <- res{err: errors.New(msg)}
		return nil
	})
	defer onErr.Release()

	opts := map[string]any{
		"enableHighAccuracy": true,
		"timeout":            6000,
		"maximumAge":         120000,
	}
	geo.Call("getCurrentPosition", onSuccess, onErr, opts)

	select {
	case out := <-ch:
		return out.lat, out.lon, out.err
	case <-time.After(7 * time.Second):
		return 0, 0, errors.New("geolocation timed out")
	}
}

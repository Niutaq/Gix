//go:build js && wasm

package main

import (
	"strings"
	"syscall/js"
)

func defaultAPIBase() string {
	loc := js.Global().Get("location")
	if !loc.IsUndefined() && !loc.IsNull() {
		origin := strings.TrimSpace(loc.Get("origin").String())
		if strings.HasPrefix(origin, "http://") || strings.HasPrefix(origin, "https://") {
			return origin
		}
	}
	return defaultLocalAPI
}

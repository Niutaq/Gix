//go:build !js || !wasm

package main

func defaultAPIBase() string {
	return defaultLocalAPI
}

//go:build js && wasm

package utilities

import (
	"errors"
	"syscall/js"
)

const wasmCacheStorageKey = "gix_cache_v1"

// GetCachePath returns the browser storage key name.
func GetCachePath() string {
	return "localStorage:" + wasmCacheStorageKey
}

func writeCacheBytes(content []byte) (string, error) {
	ls := js.Global().Get("localStorage")
	if ls.IsUndefined() || ls.IsNull() {
		return GetCachePath(), errors.New("localStorage unavailable")
	}
	ls.Call("setItem", wasmCacheStorageKey, string(content))
	return GetCachePath(), nil
}

func readCacheBytes() ([]byte, error) {
	ls := js.Global().Get("localStorage")
	if ls.IsUndefined() || ls.IsNull() {
		return nil, errors.New("localStorage unavailable")
	}
	v := ls.Call("getItem", wasmCacheStorageKey)
	if v.IsNull() || v.IsUndefined() {
		return nil, errors.New("cache empty")
	}
	return []byte(v.String()), nil
}

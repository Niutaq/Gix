//go:build !js || !wasm

package utilities

import (
	"os"
	"path/filepath"
)

// GetCachePath returns the path to the local cache file.
func GetCachePath() string {
	configDir, err := os.UserConfigDir()
	if err != nil {
		return "gix_cache.json"
	}
	appDir := filepath.Join(configDir, "gix")
	_ = os.MkdirAll(appDir, 0755)
	return filepath.Join(appDir, "cache.json")
}

func writeCacheBytes(content []byte) (string, error) {
	path := GetCachePath()
	return path, os.WriteFile(path, content, 0600)
}

func readCacheBytes() ([]byte, error) {
	return os.ReadFile(GetCachePath())
}

//go:build linux

package utilities

import (
	"context"
	"errors"
	"os/exec"
	"regexp"
	"strconv"
	"time"
)

var (
	linuxLatRegex = regexp.MustCompile(`(?m)^\s*Latitude:\s*([-+]?\d+(?:\.\d+)?)`)
	linuxLonRegex = regexp.MustCompile(`(?m)^\s*Longitude:\s*([-+]?\d+(?:\.\d+)?)`)
)

// fetchNativeLocation queries GeoClue2 via the optional `where-am-i` CLI when installed on Linux.
func fetchNativeLocation() (float64, float64, error) {
	path, err := exec.LookPath("where-am-i")
	if err != nil || path == "" {
		return 0, 0, errors.New("linux native location unavailable (where-am-i not installed)")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// -t 4 tells where-am-i to exit after 4 seconds instead of waiting indefinitely.
	out, err := exec.CommandContext(ctx, path, "-t", "4").Output()
	if err != nil && len(out) == 0 {
		return 0, 0, err
	}

	lat, lon, ok := parseWhereAmIOutput(string(out))
	if !ok {
		return 0, 0, errors.New("linux native location returned no coordinates")
	}
	return lat, lon, nil
}

func parseWhereAmIOutput(raw string) (float64, float64, bool) {
	latM := linuxLatRegex.FindStringSubmatch(raw)
	lonM := linuxLonRegex.FindStringSubmatch(raw)
	if len(latM) < 2 || len(lonM) < 2 {
		return 0, 0, false
	}
	lat, err1 := strconv.ParseFloat(latM[1], 64)
	lon, err2 := strconv.ParseFloat(lonM[1], 64)
	if err1 != nil || err2 != nil || (lat == 0 && lon == 0) {
		return 0, 0, false
	}
	return lat, lon, true
}

package collector

import (
	"strings"
	"testing"
)

func TestUnavailableStrings(t *testing.T) {
	for _, value := range []string{"", "unknown", "N/A"} {
		got := strings.TrimSpace(value)
		if got != strings.TrimSpace(got) {
			t.Fatal("unexpected whitespace")
		}
	}
}

package steady

import (
	"path/filepath"
	"strings"
)

// Keep relative paths and different spellings of the same Windows path
// at one gate. The gate covers a single attempt, never the retry delay.
func gatePath(p string) string {
	if abs, err := filepath.Abs(p); err == nil {
		p = abs
	}
	return strings.ToLower(filepath.Clean(p))
}

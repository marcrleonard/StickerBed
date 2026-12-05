package users

import (
	"regexp"
	"strings"
)

// Handles match the users.handle check constraint.
var handlePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_]{2,29}$`)

// maxHandleLen is the longest a handle can be.
const maxHandleLen = 30

func ValidHandle(h string) bool { return handlePattern.MatchString(h) }

// NormalizeHandle lowercases s and reduces it to letters, digits and single
// underscores. The result may still be too short to be valid.
func NormalizeHandle(s string) string {
	var b strings.Builder
	lastUnderscore := true // drops leading separators
	for _, r := range strings.ToLower(s) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
			lastUnderscore = false
		case r == '_' || r == '-' || r == '.' || r == ' ':
			if !lastUnderscore {
				b.WriteByte('_')
				lastUnderscore = true
			}
		}
	}
	h := strings.Trim(b.String(), "_")
	if len(h) > maxHandleLen {
		h = strings.TrimRight(h[:maxHandleLen], "_")
	}
	return h
}

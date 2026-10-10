package auth

import (
	"errors"
	"strings"
)

// NormalizePhone accepts a mainland mobile number, including a +86 prefix and separators.
func NormalizePhone(raw string) (string, error) {
	digits := strings.Map(func(r rune) rune {
		if r >= '0' && r <= '9' {
			return r
		}
		return -1
	}, strings.TrimSpace(raw))
	if strings.HasPrefix(digits, "86") && len(digits) == 13 {
		digits = digits[2:]
	}
	if len(digits) != 11 || digits[0] != '1' || digits[1] < '3' || digits[1] > '9' {
		return "", errors.New("invalid phone")
	}
	return digits, nil
}

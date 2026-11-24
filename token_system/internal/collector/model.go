package collector

import (
	"math"
	"strings"
	"unicode"
)

// builtInModels maps a DCGM modelName (compared without case) to the pool
// gpu_type reconcilePools matches with LOWER(model).
var builtInModels = map[string]string{
	"nvidia a100-sxm4-80gb":   "A100",
	"nvidia a100-sxm4-40gb":   "A100",
	"nvidia a100-pcie-80gb":   "A100",
	"nvidia a100-pcie-40gb":   "A100",
	"nvidia a100 80gb pcie":   "A100",
	"nvidia a100 40gb pcie":   "A100",
	"nvidia a100-sxm-80gb":    "A100",
	"nvidia h100 80gb hbm3":   "H100",
	"nvidia h100 pcie":        "H100",
	"nvidia h100 nvl":         "H100",
	"nvidia h200":             "H200",
	"nvidia h800":             "H800",
	"nvidia a800-sxm4-80gb":   "A800",
	"nvidia a800 80gb pcie":   "A800",
	"nvidia l40s":             "L40S",
	"nvidia l40":              "L40",
	"nvidia l4":               "L4",
	"nvidia a10":              "A10",
	"nvidia a30":              "A30",
	"nvidia a40":              "A40",
	"nvidia a10g":             "A10G",
	"nvidia t4":               "T4",
	"tesla t4":                "T4",
	"tesla v100-sxm2-16gb":    "V100",
	"tesla v100-sxm2-32gb":    "V100",
	"tesla v100-pcie-16gb":    "V100",
	"tesla v100-pcie-32gb":    "V100",
	"nvidia geforce rtx 4090": "RTX4090",
	"nvidia geforce rtx 3090": "RTX3090",
}

// tokens are matched longest-first so A100 is not read as A10, and L40S is not L40.
var modelTokens = []struct{ needle, canon string }{
	{"RTX 4090", "RTX4090"},
	{"RTX4090", "RTX4090"},
	{"RTX 3090", "RTX3090"},
	{"RTX3090", "RTX3090"},
	{"L40S", "L40S"},
	{"H200", "H200"},
	{"H800", "H800"},
	{"H100", "H100"},
	{"A800", "A800"},
	{"A100", "A100"},
	{"A10G", "A10G"},
	{"A40", "A40"},
	{"A30", "A30"},
	{"A10", "A10"},
	{"V100", "V100"},
	{"L40", "L40"},
	{"L4", "L4"},
	{"T4", "T4"},
}

// MapModel turns a DCGM modelName into the gpu_type a compute pool is named
// with. overrides win over the built-in table. An unknown string is returned
// trimmed, so a pool can still be named exactly that.
func MapModel(raw string, overrides map[string]string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if canon, ok := lookup(raw, overrides); ok && canon != "" {
		return canon
	}
	if canon, ok := builtInModels[strings.ToLower(raw)]; ok {
		return canon
	}
	if canon, ok := tokenCanon(raw); ok {
		return canon
	}
	return raw
}

func lookup(raw string, overrides map[string]string) (string, bool) {
	for k, v := range overrides {
		if strings.EqualFold(strings.TrimSpace(k), raw) {
			return strings.TrimSpace(v), true
		}
	}
	return "", false
}

func tokenCanon(raw string) (string, bool) {
	for _, tok := range modelTokens {
		if hasToken(raw, tok.needle) {
			return tok.canon, true
		}
	}
	return "", false
}

func hasToken(raw, needle string) bool {
	h := strings.ToLower(raw)
	n := strings.ToLower(needle)
	from := 0
	for {
		i := strings.Index(h[from:], n)
		if i < 0 {
			return false
		}
		i += from
		before := i == 0 || !isNameChar(rune(h[i-1]))
		after := i+len(n) == len(h) || !isNameChar(rune(h[i+len(n)]))
		if before && after {
			return true
		}
		from = i + 1
	}
}

func isNameChar(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsDigit(r)
}

// MemoryGB converts a DCGM framebuffer reading into gigabytes.
// DCGM_FI_DEV_FB_TOTAL is mebibytes; a value that can only be bytes
// (at least 1_000_000) is converted first. The result is rounded, so
// 81559 MiB (an H100) is 80.
func MemoryGB(raw float64) int {
	if raw <= 0 || math.IsNaN(raw) || math.IsInf(raw, 0) {
		return 0
	}
	mib := raw
	if raw >= 1_000_000 {
		mib = raw / (1024 * 1024)
	}
	gb := int(math.Round(mib / 1024))
	if gb < 1 {
		return 1
	}
	return gb
}

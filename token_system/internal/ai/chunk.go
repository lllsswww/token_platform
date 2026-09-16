package ai

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

type Chunk struct {
	Index   int
	Content string
}

func SplitText(text string, size, overlap int) []Chunk {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.TrimSpace(text)
	if text == "" {
		return nil
	}
	if size <= 0 {
		size = 500
	}
	if overlap < 0 || overlap >= size {
		overlap = size / 6
	}
	runes := []rune(text)
	out := make([]Chunk, 0)
	i := 0
	idx := 0
	for i < len(runes) {
		end := i + size
		if end > len(runes) {
			end = len(runes)
		}
		piece := strings.TrimSpace(string(runes[i:end]))
		if piece != "" {
			out = append(out, Chunk{Index: idx, Content: piece})
			idx++
		}
		if end == len(runes) {
			break
		}
		i = end - overlap
		if i <= 0 {
			i = end
		}
	}
	return out
}

func ExtractText(filename, contentType string, raw []byte) (string, bool) {
	name := strings.ToLower(filename)
	ct := strings.ToLower(contentType)
	switch {
	case strings.HasSuffix(name, ".txt"), strings.HasSuffix(name, ".md"), strings.HasSuffix(name, ".csv"),
		strings.HasSuffix(name, ".json"), strings.HasSuffix(name, ".log"),
		strings.Contains(ct, "text/"), strings.Contains(ct, "json"):
		if !utf8.Valid(raw) {
			return "", false
		}
		s := string(raw)
		if looksBinary(s) {
			return "", false
		}
		return s, true
	default:
		if utf8.Valid(raw) && !looksBinary(string(raw)) {
			return string(raw), true
		}
		return "", false
	}
}

func looksBinary(s string) bool {
	n := 0
	for _, r := range s {
		if r == 0 {
			return true
		}
		if !unicode.IsPrint(r) && !unicode.IsSpace(r) {
			n++
		}
	}
	if len(s) == 0 {
		return false
	}
	return n*100/len(s) > 5
}

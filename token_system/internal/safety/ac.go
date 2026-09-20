package safety

import (
	"unicode/utf8"
)

type acNode struct {
	next map[rune]*acNode
	fail *acNode
	out  []int
}

// Matcher is an Aho–Corasick automaton over UTF-8 runes.
type Matcher struct {
	root     *acNode
	patterns []string
}

type HitSpan struct {
	Start int
	End   int
	Index int
	Word  string
}

func NewMatcher(patterns []string) *Matcher {
	m := &Matcher{root: &acNode{next: map[rune]*acNode{}}, patterns: patterns}
	for i, p := range patterns {
		if p == "" {
			continue
		}
		n := m.root
		for _, r := range p {
			if n.next == nil {
				n.next = map[rune]*acNode{}
			}
			if n.next[r] == nil {
				n.next[r] = &acNode{next: map[rune]*acNode{}}
			}
			n = n.next[r]
		}
		n.out = append(n.out, i)
	}
	m.buildFail()
	return m
}

func (m *Matcher) buildFail() {
	q := make([]*acNode, 0)
	for _, child := range m.root.next {
		child.fail = m.root
		q = append(q, child)
	}
	for len(q) > 0 {
		cur := q[0]
		q = q[1:]
		for r, child := range cur.next {
			q = append(q, child)
			f := cur.fail
			for f != nil && f.next[r] == nil {
				f = f.fail
			}
			if f == nil {
				child.fail = m.root
			} else {
				child.fail = f.next[r]
			}
			if child.fail != nil && len(child.fail.out) > 0 {
				child.out = append(child.out, child.fail.out...)
			}
		}
	}
}

func (m *Matcher) Find(text string) []HitSpan {
	if m == nil || m.root == nil || text == "" {
		return nil
	}
	out := make([]HitSpan, 0)
	n := m.root
	bytePos := 0
	for _, r := range text {
		size := utf8.RuneLen(r)
		for n != m.root && n.next[r] == nil {
			n = n.fail
			if n == nil {
				n = m.root
				break
			}
		}
		if n.next[r] != nil {
			n = n.next[r]
		} else {
			n = m.root
		}
		end := bytePos + size
		for _, idx := range n.out {
			if idx < 0 || idx >= len(m.patterns) {
				continue
			}
			word := m.patterns[idx]
			start := end - len(word)
			if start < 0 {
				start = 0
			}
			out = append(out, HitSpan{Start: start, End: end, Index: idx, Word: word})
		}
		bytePos = end
	}
	return out
}

func ReplaceSpans(text string, spans []HitSpan, repl string) string {
	if len(spans) == 0 || text == "" {
		return text
	}
	if repl == "" {
		repl = "***"
	}
	merged := mergeSpans(spans)
	b := make([]byte, 0, len(text))
	cur := 0
	for _, sp := range merged {
		if sp.Start < cur {
			continue
		}
		if sp.Start > len(text) {
			break
		}
		end := sp.End
		if end > len(text) {
			end = len(text)
		}
		b = append(b, text[cur:sp.Start]...)
		b = append(b, repl...)
		cur = end
	}
	b = append(b, text[cur:]...)
	return string(b)
}

func mergeSpans(spans []HitSpan) []HitSpan {
	if len(spans) == 0 {
		return nil
	}
	out := append([]HitSpan(nil), spans...)
	for i := 0; i < len(out); i++ {
		for j := i + 1; j < len(out); j++ {
			if out[i].Start > out[j].Start || (out[i].Start == out[j].Start && out[i].End < out[j].End) {
				out[i], out[j] = out[j], out[i]
			}
		}
	}
	merged := []HitSpan{out[0]}
	for _, sp := range out[1:] {
		last := &merged[len(merged)-1]
		if sp.Start <= last.End {
			if sp.End > last.End {
				last.End = sp.End
			}
			continue
		}
		merged = append(merged, sp)
	}
	return merged
}

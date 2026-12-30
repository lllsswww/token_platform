package ai

import (
	"encoding/binary"
	"hash/fnv"
	"math"
	"strings"
	"unicode"
)

const EmbedDim = 256

type Embedder interface {
	Dim() int
	Embed(texts []string) [][]float32
}

// HashEmbedder is a deterministic bag-of-words hasher. Swap for a real model later.
// Han characters are unigrams and adjacent bigrams; Latin words stay whole.
// Reindex Chinese documents after this tokenizer change. English tokens are unchanged.
type HashEmbedder struct{}

func (HashEmbedder) Dim() int { return EmbedDim }

func (HashEmbedder) Embed(texts []string) [][]float32 {
	out := make([][]float32, len(texts))
	for i, t := range texts {
		out[i] = hashEmbed(t)
	}
	return out
}

func hashEmbed(text string) []float32 {
	vec := make([]float32, EmbedDim)
	for _, tok := range tokenize(text) {
		h := fnv.New32a()
		_, _ = h.Write([]byte(tok))
		idx := int(h.Sum32() % uint32(EmbedDim))
		vec[idx] += 1
		h2 := fnv.New32a()
		_, _ = h2.Write([]byte(tok + "#"))
		sign := float32(1)
		if h2.Sum32()%2 == 1 {
			sign = -1
		}
		vec[idx] *= sign
		if vec[idx] == 0 {
			vec[idx] = sign
		}
	}
	return l2norm(vec)
}

func tokenize(s string) []string {
	s = strings.ToLower(s)
	var b strings.Builder
	out := make([]string, 0, 32)
	flush := func() {
		t := strings.TrimSpace(b.String())
		b.Reset()
		if t == "" {
			return
		}
		out = append(out, t)
	}
	var prevHan rune
	for _, r := range s {
		if unicode.Is(unicode.Han, r) {
			flush()
			out = append(out, string(r))
			if prevHan != 0 {
				out = append(out, string([]rune{prevHan, r}))
			}
			prevHan = r
			continue
		}
		prevHan = 0
		if unicode.IsLetter(r) || unicode.IsNumber(r) {
			b.WriteRune(r)
			continue
		}
		flush()
	}
	flush()
	return out
}

func l2norm(v []float32) []float32 {
	var sum float64
	for _, x := range v {
		sum += float64(x) * float64(x)
	}
	if sum == 0 {
		return v
	}
	n := float32(math.Sqrt(sum))
	for i := range v {
		v[i] /= n
	}
	return v
}

func EncodeVector(v []float32) []byte {
	b := make([]byte, 4*len(v))
	for i, x := range v {
		binary.LittleEndian.PutUint32(b[i*4:], math.Float32bits(x))
	}
	return b
}

func DecodeVector(b []byte) []float32 {
	n := len(b) / 4
	v := make([]float32, n)
	for i := 0; i < n; i++ {
		v[i] = math.Float32frombits(binary.LittleEndian.Uint32(b[i*4:]))
	}
	return v
}

func Cosine(a, b []float32) float32 {
	n := len(a)
	if len(b) < n {
		n = len(b)
	}
	var sum float32
	for i := 0; i < n; i++ {
		sum += a[i] * b[i]
	}
	return sum
}

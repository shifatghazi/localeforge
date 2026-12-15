// Package tm is the translation memory: approved translations stored as
// vector embeddings so new strings can retrieve similar past translations
// (retrieval-augmented generation) through semantic search.
package tm

import (
	"context"
	"hash/fnv"
	"math"
	"sort"
	"strings"
	"sync"
	"unicode"
)

// Dim is the embedding size. It must match the vector(N) column in
// db/postgres/001_tm.sql.
const Dim = 256

// Embedder turns text into vectors.
type Embedder interface {
	Embed(ctx context.Context, texts []string) ([][]float32, error)
}

// Entry is one approved translation in memory.
type Entry struct {
	Locale string    `json:"locale"`
	Source string    `json:"source"`
	Target string    `json:"target"`
	Vector []float32 `json:"-"`
}

// Match is a retrieved entry with its cosine similarity to the query.
type Match struct {
	Source string  `json:"source"`
	Target string  `json:"target"`
	Score  float64 `json:"score"`
}

// Index stores and searches entries.
type Index interface {
	Add(ctx context.Context, e Entry) error
	Search(ctx context.Context, locale string, query []float32, k int, minScore float64) ([]Match, error)
}

// HashEmbedder is a dependency-free embedder using feature hashing over
// words and character trigrams. It captures lexical similarity, which is
// enough for UI strings ("Charge limit set to %1" vs "Charge limit: %1")
// and lets the pipeline run fully offline. Swap in an API embedder for
// deeper semantic matching.
type HashEmbedder struct{}

func (HashEmbedder) Embed(_ context.Context, texts []string) ([][]float32, error) {
	out := make([][]float32, len(texts))
	for i, t := range texts {
		out[i] = hashEmbed(t)
	}
	return out, nil
}

func hashEmbed(text string) []float32 {
	v := make([]float32, Dim)
	add := func(feature string, weight float32) {
		h := fnv.New64a()
		h.Write([]byte(feature))
		sum := h.Sum64()
		idx := sum % Dim
		if sum>>63 == 1 { // sign bit spreads collisions around zero
			weight = -weight
		}
		v[idx] += weight
	}
	words := strings.FieldsFunc(strings.ToLower(text), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '%'
	})
	for _, w := range words {
		add("w:"+w, 1.0)
		padded := []rune(" " + w + " ")
		for j := 0; j+3 <= len(padded); j++ {
			add("c:"+string(padded[j:j+3]), 0.5)
		}
	}
	normalize(v)
	return v
}

func normalize(v []float32) {
	var sum float64
	for _, x := range v {
		sum += float64(x) * float64(x)
	}
	if sum == 0 {
		return
	}
	n := float32(math.Sqrt(sum))
	for i := range v {
		v[i] /= n
	}
}

// Cosine returns the cosine similarity of two vectors.
func Cosine(a, b []float32) float64 {
	var dot, na, nb float64
	for i := range a {
		dot += float64(a[i]) * float64(b[i])
		na += float64(a[i]) * float64(a[i])
		nb += float64(b[i]) * float64(b[i])
	}
	if na == 0 || nb == 0 {
		return 0
	}
	return dot / (math.Sqrt(na) * math.Sqrt(nb))
}

// MemoryIndex is an in-process Index for tests and local development.
type MemoryIndex struct {
	mu      sync.RWMutex
	entries []Entry
}

func (m *MemoryIndex) Add(_ context.Context, e Entry) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i, x := range m.entries {
		if x.Locale == e.Locale && x.Source == e.Source {
			m.entries[i] = e // newest approval wins
			return nil
		}
	}
	m.entries = append(m.entries, e)
	return nil
}

func (m *MemoryIndex) Search(_ context.Context, locale string, q []float32, k int, minScore float64) ([]Match, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	var out []Match
	for _, e := range m.entries {
		if e.Locale != locale {
			continue
		}
		if s := Cosine(q, e.Vector); s >= minScore {
			out = append(out, Match{Source: e.Source, Target: e.Target, Score: s})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Score > out[j].Score })
	if len(out) > k {
		out = out[:k]
	}
	return out, nil
}

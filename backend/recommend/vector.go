package recommend

import (
	"encoding/binary"
	"fmt"
	"math"
)

// Vectors are float32 slices. Stored vectors are L2-normalized, so cosine
// similarity is a plain dot product.

// EncodeVector packs v as little-endian float32 for a BLOB column.
func EncodeVector(v []float32) []byte {
	out := make([]byte, 4*len(v))
	for i, f := range v {
		binary.LittleEndian.PutUint32(out[4*i:], math.Float32bits(f))
	}
	return out
}

// DecodeVector unpacks a BLOB written by EncodeVector.
func DecodeVector(raw []byte, dims int) ([]float32, error) {
	if dims <= 0 || len(raw) != 4*dims {
		return nil, fmt.Errorf("vector blob has %d bytes, want %d", len(raw), 4*dims)
	}
	out := make([]float32, dims)
	for i := range out {
		out[i] = math.Float32frombits(binary.LittleEndian.Uint32(raw[4*i:]))
	}
	return out, nil
}

// normalize returns v scaled to unit length, or nil for a zero vector.
func normalize(v []float32) []float32 {
	var sum float64
	for _, f := range v {
		sum += float64(f) * float64(f)
	}
	if sum == 0 || math.IsNaN(sum) || math.IsInf(sum, 0) {
		return nil
	}
	n := float32(1 / math.Sqrt(sum))
	out := make([]float32, len(v))
	for i, f := range v {
		out[i] = f * n
	}
	return out
}

// dot is the cosine of two unit vectors; 0 when the lengths differ.
func dot(a, b []float32) float64 {
	if len(a) != len(b) || len(a) == 0 {
		return 0
	}
	var s float64
	for i := range a {
		s += float64(a[i]) * float64(b[i])
	}
	return s
}

// accumulator sums weighted vectors of one dimension.
type accumulator struct {
	sum    []float64
	weight float64
}

func (a *accumulator) add(v []float32, w float64) bool {
	if len(v) == 0 || w <= 0 {
		return false
	}
	if a.sum == nil {
		a.sum = make([]float64, len(v))
	}
	if len(v) != len(a.sum) {
		return false
	}
	for i, f := range v {
		a.sum[i] += float64(f) * w
	}
	a.weight += w
	return true
}

// mean returns the normalized weighted mean, or nil when nothing was added.
func (a *accumulator) mean() []float32 {
	if a.weight == 0 {
		return nil
	}
	out := make([]float32, len(a.sum))
	for i, s := range a.sum {
		out[i] = float32(s / a.weight)
	}
	return normalize(out)
}

// mix returns normalize(wa·a + (1-wa)·b) for unit vectors; either side may be
// nil, then the other is returned.
func mix(a []float32, wa float64, b []float32) []float32 {
	switch {
	case len(a) == 0:
		return b
	case len(b) == 0 || len(a) != len(b):
		return a
	}
	out := make([]float32, len(a))
	for i := range a {
		out[i] = float32(wa*float64(a[i]) + (1-wa)*float64(b[i]))
	}
	return normalize(out)
}

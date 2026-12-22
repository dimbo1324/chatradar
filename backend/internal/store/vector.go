package store

import (
	"fmt"
	"math"

	"github.com/pgvector/pgvector-go"
)

// Dimensions of the stored embeddings.
const Dimensions = 1024

// ToHalf makes the stored form of an embedding.
func ToHalf(values []float32) (pgvector.HalfVector, error) {
	if len(values) != Dimensions {
		return pgvector.HalfVector{}, fmt.Errorf(
			"a vector of %d dimensions where %d are stored", len(values), Dimensions)
	}

	return pgvector.NewHalfVector(values), nil
}

// Cosine is the similarity of two vectors, 0 for a zero vector.
func Cosine(a, b []float32) float32 {
	var dot, normA, normB float32
	for index := range min(len(a), len(b)) {
		dot += a[index] * b[index]
		normA += a[index] * a[index]
		normB += b[index] * b[index]
	}
	if normA == 0 || normB == 0 {
		return 0
	}

	return dot / (float32(math.Sqrt(float64(normA))) * float32(math.Sqrt(float64(normB))))
}

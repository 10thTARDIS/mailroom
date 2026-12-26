// SPDX-License-Identifier: AGPL-3.0-only

// Package embed turns text into vectors for search by meaning (ADR-067), with a
// static model: every piece of a word has a fixed vector, and a text is their
// average. It is plain Go and never reaches the network.
//
// A vector is made from a message and can give part of it away. Treat it as message
// content: not in logs, metrics or the API.
package embed

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
)

// Embedder turns texts into vectors.
type Embedder interface {
	// Embed returns one vector of length 1 for each text, in order. A text with no
	// word the model knows gets a vector of zeros, which is like nothing.
	Embed(ctx context.Context, texts []string) ([][]float32, error)
	// ModelID names the model and everything else that changes its vectors. Vectors
	// with different ids must not be compared.
	ModelID() string
	Dims() int
}

// ErrUnavailable means that the model is missing or is not the one expected. Search
// by meaning is off then, and everything else works.
var ErrUnavailable = errors.New("the model for search by meaning is not available")

// file is one file of a model, as pinned in this source.
type file struct {
	name   string
	size   int64
	sha256 string
}

// Dims is how many numbers a vector of the model has.
const Dims = 256

// source is a model that this version can load.
type source struct {
	id               string
	weights, wording file
}

// potion is potion-base-8M (MIT) at revision bf8b056651a2c21b8d2565580b8569da283cab23.
// The number at the end of the id goes up when this package computes something else
// from the same files.
var potion = source{
	id:      "potion-base-8M/bf8b0566/1",
	weights: file{"model.safetensors", 30236760, "f65d0f325faadc1e121c319e2faa41170d3fa07d8c89abd48ca5358d9a223de2"},
	wording: file{"tokenizer.json", 683666, "e67e803f624fb4d67dea1c730d06e1067e1b14d830e2c2202569e3ef0f70bb50"},
}

// Model is a loaded model. It is safe to use from many goroutines.
type Model struct {
	id     string
	dims   int
	tok    *tokenizer
	rows   []int8    // dims for each token
	scales []float32 // what a row is multiplied by
}

var _ Embedder = (*Model)(nil)

// Load reads the model from a directory. Any failure is an ErrUnavailable.
func Load(dir string) (*Model, error) { return load(dir, potion) }

func load(dir string, src source) (*Model, error) {
	wording, err := src.wording.read(dir)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	weights, err := src.weights.read(dir)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	m := &Model{id: src.id}
	if m.tok, err = parseTokenizer(wording); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	if err := m.table(weights); err != nil {
		return nil, fmt.Errorf("%w: %s: %w", ErrUnavailable, src.weights.name, err)
	}
	for piece, id := range m.tok.ids {
		if id < 0 || int(id) >= len(m.scales) {
			return nil, fmt.Errorf("%w: no vector for the piece %q", ErrUnavailable, piece)
		}
	}
	return m, nil
}

// read returns the file's bytes if they are the expected ones.
func (f file) read(dir string) ([]byte, error) {
	path := filepath.Join(dir, f.name)
	r, err := os.Open(path) //nolint:gosec // the directory comes from the operator's settings
	if err != nil {
		return nil, err
	}
	defer func() { _ = r.Close() }()
	raw, err := io.ReadAll(io.LimitReader(r, f.size+1))
	if err != nil {
		return nil, err
	}
	if sum := sha256.Sum256(raw); int64(len(raw)) != f.size || hex.EncodeToString(sum[:]) != f.sha256 {
		return nil, fmt.Errorf("%s is damaged or is another version", path)
	}
	return raw, nil
}

// table reads the vectors from a safetensors file and keeps them as 8-bit numbers,
// each row with a scale of its own: common words have much shorter vectors than rare
// ones, and one scale for all would round them away.
func (m *Model) table(raw []byte) error {
	if len(raw) < 8 {
		return errors.New("no header")
	}
	size := binary.LittleEndian.Uint64(raw)
	raw = raw[8:]
	if size > uint64(len(raw)) {
		return errors.New("no header")
	}
	var head map[string]struct {
		DType   string `json:"dtype"`
		Shape   []int  `json:"shape"`
		Offsets []int  `json:"data_offsets"`
	}
	if err := json.Unmarshal(raw[:size], &head); err != nil {
		return err
	}
	raw = raw[size:]
	e, ok := head["embeddings"]
	if !ok || len(head) != 1 || e.DType != "F32" || len(e.Shape) != 2 || len(e.Offsets) != 2 || e.Offsets[0] != 0 || e.Offsets[1] != len(raw) ||
		e.Shape[0] <= 0 || e.Shape[1] <= 0 || len(raw)%4 != 0 || len(raw)/4%e.Shape[1] != 0 || len(raw)/4/e.Shape[1] != e.Shape[0] {
		return errors.New("not one table of vectors")
	}
	m.dims = e.Shape[1]
	m.rows, m.scales = make([]int8, len(raw)/4), make([]float32, e.Shape[0])
	row := make([]float32, m.dims)
	for i := range m.scales {
		var most float32
		for j := range row {
			row[j] = math.Float32frombits(binary.LittleEndian.Uint32(raw[4*(i*m.dims+j):]))
			most = max(most, float32(math.Abs(float64(row[j]))))
		}
		if math.IsNaN(float64(most)) || math.IsInf(float64(most), 0) {
			return errors.New("a vector is not a number")
		}
		if most == 0 {
			continue
		}
		m.scales[i] = most / 127
		for j, x := range row {
			m.rows[i*m.dims+j] = int8(math.Round(float64(x) / float64(m.scales[i])))
		}
	}
	return nil
}

// ModelID implements Embedder.
func (m *Model) ModelID() string { return m.id }

// Dims implements Embedder.
func (m *Model) Dims() int { return m.dims }

// Embed implements Embedder.
func (m *Model) Embed(ctx context.Context, texts []string) ([][]float32, error) {
	out := make([][]float32, len(texts))
	sum := make([]float64, m.dims)
	for i, text := range texts {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		clear(sum)
		m.tok.tokens(text, func(id int32) {
			scale := float64(m.scales[id])
			for j, x := range m.rows[int(id)*m.dims : (int(id)+1)*m.dims] {
				// The conversion keeps the two steps apart. Joined into one, as some
				// processors can, they would round differently there.
				sum[j] += float64(scale * float64(x))
			}
		})
		var length float64
		for _, x := range sum {
			length += float64(x * x)
		}
		out[i] = make([]float32, m.dims)
		if length = math.Sqrt(length); length > 0 {
			for j, x := range sum {
				out[i][j] = float32(x / length)
			}
		}
	}
	return out, nil
}

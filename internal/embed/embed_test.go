// SPDX-License-Identifier: AGPL-3.0-only

package embed

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
)

// pin describes a file as it is, for a model that is not one of the pinned ones.
func pin(t testing.TB, dir, name string) file {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(raw)
	return file{name, int64(len(raw)), hex.EncodeToString(sum[:])}
}

func pinned(t testing.TB, dir string) source {
	return source{id: "test", weights: pin(t, dir, "model.safetensors"), wording: pin(t, dir, "tokenizer.json")}
}

func small(t testing.TB) *Model {
	t.Helper()
	m, err := load("testdata", pinned(t, "testdata"))
	if err != nil {
		t.Fatal(err)
	}
	return m
}

type reference struct {
	Cases []struct {
		Text   string    `json:"text"`
		Pieces []string  `json:"pieces"`
		Vector []float64 `json:"vector"`
	} `json:"cases"`
}

func readReference(t testing.TB) reference {
	t.Helper()
	raw, err := os.ReadFile("testdata/reference.json")
	if err != nil {
		t.Fatal(err)
	}
	var ref reference
	if err := json.Unmarshal(raw, &ref); err != nil {
		t.Fatal(err)
	}
	if len(ref.Cases) < 30 {
		t.Fatalf("%d reference texts", len(ref.Cases))
	}
	return ref
}

// tolerance is how far one number of a vector may be from the reference's: what
// keeping the table as 8-bit numbers costs.
const tolerance = 0.002

// differences lists where a model and the reference disagree.
func differences(t testing.TB, m *Model, ref reference) (out []string, worst float64) {
	t.Helper()
	names := map[int32]string{}
	for piece, id := range m.tok.ids {
		names[id] = piece
	}
	for i, c := range ref.Cases {
		pieces := []string{}
		m.tok.tokens(c.Text, func(id int32) { pieces = append(pieces, names[id]) })
		if !slices.Equal(pieces, c.Pieces) {
			out = append(out, fmt.Sprintf("text %d %.40q:\n got %q\nwant %q", i, c.Text, pieces, c.Pieces))
		}
		got, err := m.Embed(t.Context(), []string{c.Text})
		if err != nil || len(got) != 1 || len(got[0]) != len(c.Vector) {
			t.Fatalf("text %d: %d vectors, %v", i, len(got), err)
		}
		var most float64
		for j, x := range got[0] {
			most = max(most, math.Abs(float64(x)-c.Vector[j]))
		}
		worst = max(worst, most)
		if most > tolerance {
			out = append(out, fmt.Sprintf("text %d %.40q: a number is off by %f", i, c.Text, most))
		}
	}
	return out, worst
}

// The vectors are those of model2vec, the model's own library.
func TestSameAsReference(t *testing.T) {
	diff, worst := differences(t, small(t), readReference(t))
	for _, d := range diff {
		t.Error(d)
	}
	t.Logf("largest difference in one number: %f", worst)
}

// And the comparison can tell: a tokenizer that knows no parts of words is found
// out.
func TestReferenceNoticesAnotherTokenizer(t *testing.T) {
	m := small(t)
	ids := map[string]int32{}
	for piece, id := range m.tok.ids {
		if !strings.HasPrefix(piece, "##") {
			ids[piece] = id
		}
	}
	m.tok.ids = ids
	diff, _ := differences(t, m, readReference(t))
	var pieces, vectors int
	for _, d := range diff {
		if strings.Contains(d, "is off by") {
			vectors++
		} else {
			pieces++
		}
	}
	if pieces < 5 || vectors < 5 {
		t.Errorf("without parts of words only %d lists of pieces and %d vectors differ", pieces, vectors)
	}
}

// The full model, when a folder with it is given. Everything else here uses a small
// one with the same vectors for the pieces it has.
func TestFullModel(t *testing.T) {
	dir := os.Getenv("MAILROOM_TEST_SEARCH_MODEL_DIR")
	if dir == "" {
		t.Skip("MAILROOM_TEST_SEARCH_MODEL_DIR is not set")
	}
	m, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if m.Dims() != 256 || len(m.scales) != 29528 || m.ModelID() != potion.id {
		t.Errorf("%s: %d vectors of %d", m.ModelID(), len(m.scales), m.Dims())
	}
	diff, worst := differences(t, m, readReference(t))
	for _, d := range diff {
		t.Error(d)
	}
	t.Logf("largest difference in one number: %f", worst)
}

func TestVectors(t *testing.T) {
	m := small(t)
	texts := []string{"The plumber found the leak", "", "Your invoice for March", "The plumber found the leak"}
	got, err := m.Embed(t.Context(), texts)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got[0], got[3]) {
		t.Error("the same text has two vectors")
	}
	for i, v := range got {
		var sum float64
		for _, x := range v {
			sum += float64(x) * float64(x)
		}
		if want := map[bool]float64{true: 0, false: 1}[texts[i] == ""]; math.Abs(sum-want) > 1e-6 {
			t.Errorf("%q: length² %f, want %f", texts[i], sum, want)
		}
	}
	// Many at a time, as the indexer and searches will.
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			if again, err := m.Embed(context.Background(), texts); err != nil || !slices.Equal(again[0], got[0]) || !slices.Equal(again[2], got[2]) {
				t.Errorf("at the same time: another vector, %v", err)
			}
		})
	}
	wg.Wait()

	stopped, cancel := context.WithCancel(t.Context())
	cancel()
	if v, err := m.Embed(stopped, texts); !errors.Is(err, context.Canceled) || v != nil {
		t.Errorf("stopped: %v, %v", v, err)
	}
	if v, err := m.Embed(t.Context(), nil); err != nil || len(v) != 0 {
		t.Errorf("nothing: %v, %v", v, err)
	}
}

// A model that is not exactly the expected one is not used.
func TestLoadRefuses(t *testing.T) {
	src := pinned(t, "testdata")
	files := map[string][]byte{}
	for _, name := range []string{src.weights.name, src.wording.name} {
		raw, err := os.ReadFile(filepath.Join("testdata", name))
		if err != nil {
			t.Fatal(err)
		}
		files[name] = raw
	}
	try := func(name string, change func([]byte) []byte) error {
		dir := t.TempDir()
		for n, raw := range files {
			if n == name {
				raw = change(slices.Clone(raw))
			}
			if raw == nil {
				continue
			}
			if err := os.WriteFile(filepath.Join(dir, n), raw, 0o600); err != nil {
				t.Fatal(err)
			}
		}
		m, err := load(dir, src)
		if (m == nil) != (err != nil) {
			t.Errorf("%s: a model and %v", name, err)
		}
		return err
	}
	if err := try("", nil); err != nil {
		t.Fatalf("unchanged: %v", err)
	}
	for _, name := range []string{src.weights.name, src.wording.name} {
		for what, change := range map[string]func([]byte) []byte{
			"missing":     func([]byte) []byte { return nil },
			"empty":       func([]byte) []byte { return []byte{} },
			"cut off":     func(b []byte) []byte { return b[:len(b)-1] },
			"longer":      func(b []byte) []byte { return append(b, 0) },
			"one changed": func(b []byte) []byte { b[len(b)/2] ^= 1; return b },
		} {
			if err := try(name, change); !errors.Is(err, ErrUnavailable) {
				t.Errorf("%s, %s: %v", name, what, err)
			}
		}
	}
	if _, err := Load(filepath.Join(t.TempDir(), "none")); !errors.Is(err, ErrUnavailable) || !errors.Is(err, os.ErrNotExist) {
		t.Errorf("no folder: %v", err)
	}
	if _, err := Load("testdata"); !errors.Is(err, ErrUnavailable) {
		t.Errorf("the small model passes for the real one: %v", err)
	}
}

// The checksum already keeps other files out. These would be mistakes in what is
// pinned, and get an error and not a crash.
func TestTableRefuses(t *testing.T) {
	table := func(head string, data int) []byte {
		out := binary.LittleEndian.AppendUint64(nil, uint64(len(head)))
		return append(append(out, head...), make([]byte, data)...)
	}
	const good = `{"embeddings":{"dtype":"F32","shape":[2,3],"data_offsets":[0,24]}}`
	if err := new(Model).table(table(good, 24)); err != nil {
		t.Fatal(err)
	}
	bad := table(good, 24)
	binary.LittleEndian.PutUint32(bad[len(bad)-4:], math.Float32bits(float32(math.Inf(1))))
	for name, raw := range map[string][]byte{
		"nothing":     nil,
		"a long head": binary.LittleEndian.AppendUint64(nil, math.MaxUint64),
		"short":       table(good, 20),
		"no shape":    table(`{"embeddings":{"dtype":"F32","data_offsets":[0,24]}}`, 24),
		"zero":        table(`{"embeddings":{"dtype":"F32","shape":[0,0],"data_offsets":[0,0]}}`, 0),
		"negative":    table(`{"embeddings":{"dtype":"F32","shape":[-2,-3],"data_offsets":[0,24]}}`, 24),
		"overflow":    table(`{"embeddings":{"dtype":"F32","shape":[4611686018427387906,3],"data_offsets":[0,24]}}`, 24),
		"half floats": table(`{"embeddings":{"dtype":"F16","shape":[2,3],"data_offsets":[0,24]}}`, 24),
		"two tables":  table(`{"embeddings":{"dtype":"F32","shape":[2,3],"data_offsets":[0,24]},"weights":{}}`, 24),
		"not a head":  table(`{`, 24),
		"infinite":    bad,
	} {
		if err := new(Model).table(raw); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

// Text comes from strangers. None may make this slow or crash it.
func FuzzEmbed(f *testing.F) {
	for _, c := range readReference(f).Cases {
		f.Add(c.Text)
	}
	f.Add("\xff\xfe\x80[SEP]\xc3")
	m := small(f)
	f.Fuzz(func(t *testing.T, text string) {
		got, err := m.Embed(t.Context(), []string{text})
		if err != nil {
			t.Fatal(err)
		}
		for _, x := range got[0] {
			if !(x >= -1.0001 && x <= 1.0001) {
				t.Fatalf("%q: %f", text, x)
			}
		}
	})
}

func BenchmarkEmbed(b *testing.B) {
	m := small(b)
	if dir := os.Getenv("MAILROOM_TEST_SEARCH_MODEL_DIR"); dir != "" {
		var err error
		if m, err = Load(dir); err != nil {
			b.Fatal(err)
		}
	}
	sentence := "The plumber found the leak under the kitchen sink and repairs cost less than expected. "
	for _, c := range []struct{ name, text string }{
		{"a piece of 1000", strings.Repeat(sentence, 12)[:1000]},
		{"100 kB", strings.Repeat(sentence, 1200)[:100_000]},
		{"100 kB without a space", strings.Repeat("a", 100_000)},
		{"100 kB of special pieces", strings.Repeat("[SEP]", 20_000)},
		{"100 kB of brackets", strings.Repeat("[", 100_000)},
		{"100 kB of long words", strings.Repeat(strings.Repeat("ß", 100)+" ", 497)},
		{"100 kB of accents", "a" + strings.Repeat("\u0301", 50_000)},
	} {
		b.Run(c.name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				if _, err := m.Embed(b.Context(), []string{c.text}); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

// The image and the tests get the model from a script, which has the sums again.
func TestScriptFetchesTheExpectedModel(t *testing.T) {
	raw, err := os.ReadFile("../../scripts/search-model.sh")
	if err != nil {
		t.Fatal(err)
	}
	script := string(raw)
	for _, f := range []file{potion.weights, potion.wording} {
		if !strings.Contains(script, "\n"+f.sha256+" "+f.name+"\n") {
			t.Errorf("the script fetches another %s", f.name)
		}
	}
	if !strings.Contains(script, "/bf8b056651a2c21b8d2565580b8569da283cab23\n") {
		t.Error("the script fetches another revision")
	}
}

func TestDims(t *testing.T) {
	if got := small(t).Dims(); got != Dims {
		t.Errorf("%d numbers, not %d", got, Dims)
	}
}

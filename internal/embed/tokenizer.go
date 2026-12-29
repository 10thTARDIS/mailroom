// SPDX-License-Identifier: AGPL-3.0-only

package embed

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

// maxWord is the longest word, in characters, that is looked up at all.
const maxWord = 100

// tokenizer splits text the way BERT's uncased WordPiece does: clean, lower-case
// and strip accents, split at spaces and punctuation, then take the longest known
// piece from the left of each word.
type tokenizer struct {
	ids     map[string]int32
	longest int      // bytes of the longest piece, so that no longer one is looked up
	special []string // "[SEP]" and the like: written out in a text, they stand for themselves
	unknown int32
}

// tokenizerFile is the part of a tokenizer.json that is read. Everything that
// changes the result is checked against what this file implements.
type tokenizerFile struct {
	Normalizer struct {
		Type         string `json:"type"`
		CleanText    bool   `json:"clean_text"`
		Chinese      bool   `json:"handle_chinese_chars"`
		StripAccents *bool  `json:"strip_accents"`
		Lowercase    bool   `json:"lowercase"`
	} `json:"normalizer"`
	PreTokenizer struct {
		Type string `json:"type"`
	} `json:"pre_tokenizer"`
	AddedTokens []struct {
		ID         int32  `json:"id"`
		Content    string `json:"content"`
		SingleWord bool   `json:"single_word"`
		LStrip     bool   `json:"lstrip"`
		RStrip     bool   `json:"rstrip"`
		Normalized bool   `json:"normalized"`
	} `json:"added_tokens"`
	Model struct {
		Type    string           `json:"type"`
		Unknown string           `json:"unk_token"`
		Prefix  string           `json:"continuing_subword_prefix"`
		MaxWord int              `json:"max_input_chars_per_word"`
		Vocab   map[string]int32 `json:"vocab"`
	} `json:"model"`
}

func parseTokenizer(raw []byte) (*tokenizer, error) {
	var f tokenizerFile
	if err := json.Unmarshal(raw, &f); err != nil {
		return nil, fmt.Errorf("tokenizer: %w", err)
	}
	n := f.Normalizer
	if n.Type != "BertNormalizer" || !n.CleanText || !n.Chinese || !n.Lowercase || n.StripAccents != nil && !*n.StripAccents ||
		f.PreTokenizer.Type != "BertPreTokenizer" || f.Model.Type != "WordPiece" || f.Model.Prefix != "##" || f.Model.MaxWord != maxWord {
		return nil, errors.New("tokenizer: not the kind this version reads")
	}
	t := &tokenizer{ids: f.Model.Vocab}
	var ok bool
	if t.unknown, ok = t.ids[f.Model.Unknown]; !ok {
		return nil, errors.New("tokenizer: no token for unknown words")
	}
	for piece := range t.ids {
		t.longest = max(t.longest, len(piece))
	}
	for _, a := range f.AddedTokens {
		if a.SingleWord || a.LStrip || a.RStrip || a.Normalized || !strings.HasPrefix(a.Content, "[") || t.ids[a.Content] != a.ID {
			return nil, fmt.Errorf("tokenizer: added token %q is not the kind this version reads", a.Content)
		}
		t.special = append(t.special, a.Content)
	}
	return t, nil
}

// tokens calls yield with the id of each piece of text. Unknown words are left out.
func (t *tokenizer) tokens(text string, yield func(int32)) {
	from := 0
	for i := 0; i < len(text); {
		size := 0
		if text[i] == '[' {
			for _, s := range t.special {
				if strings.HasPrefix(text[i:], s) {
					t.words(text[from:i], yield)
					if id := t.ids[s]; id != t.unknown {
						yield(id)
					}
					size = len(s)
					break
				}
			}
		}
		i += max(size, 1)
		if size > 0 {
			from = i
		}
	}
	t.words(text[from:], yield)
}

func (t *tokenizer) words(text string, yield func(int32)) {
	word := make([]byte, 0, 64)
	end := func() {
		if len(word) > 0 {
			t.pieces(string(word), yield)
			word = word[:0]
		}
	}
	for _, r := range norm.NFD.String(clean(text)) {
		switch {
		case unicode.Is(unicode.Mn, r):
		case unicode.IsSpace(r):
			end()
		case isPunct(r) || isChinese(r):
			end()
			t.pieces(string(unicode.ToLower(r)), yield)
		default:
			word = utf8.AppendRune(word, unicode.ToLower(r))
		}
	}
	end()
}

// pieces takes the longest known piece from the left, again and again. A word with
// a part that no piece fits is unknown as a whole.
func (t *tokenizer) pieces(word string, yield func(int32)) {
	if utf8.RuneCountInString(word) > maxWord {
		return
	}
	var ids [maxWord]int32
	n := 0
	key := make([]byte, 0, 2+len(word))
	for start := 0; start < len(word); {
		key = key[:0]
		if start > 0 {
			key = append(key, "##"...)
		}
		prefix := len(key)
		key = append(key, word[start:min(len(word), start+t.longest)]...)
		found := false
		for len(key) > prefix {
			if id, ok := t.ids[string(key)]; ok {
				ids[n], found = id, true
				n++
				start += len(key) - prefix
				break
			}
			_, size := utf8.DecodeLastRune(key[prefix:])
			key = key[:len(key)-size]
		}
		if !found {
			return
		}
	}
	for _, id := range ids[:n] {
		if id != t.unknown {
			yield(id)
		}
	}
}

// clean drops control characters. Compared with the reference (tokenizers 0.23.3) on
// every character there is, this file differs on 568: marks and punctuation of rare
// scripts that joined Unicode after 2015, which the reference's tables do not have.
func clean(text string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r == '\t' || r == '\n' || r == '\r':
			return ' '
		case r == 0 || r == utf8.RuneError || unicode.In(r, unicode.Cc, unicode.Cf, unicode.Co):
			return -1
		}
		return r
	}, text)
}

func isPunct(r rune) bool {
	if r < 0x80 { // symbols such as + and $ too
		return r > ' ' && r < 0x7f && !unicode.IsLetter(r) && !unicode.IsDigit(r)
	}
	return unicode.IsPunct(r)
}

// isChinese reports the characters that are words of their own.
func isChinese(r rune) bool {
	return r >= 0x4E00 && r <= 0x9FFF || r >= 0x3400 && r <= 0x4DBF || r >= 0x20000 && r <= 0x2A6DF ||
		r >= 0x2A700 && r <= 0x2B73F || r >= 0x2B740 && r <= 0x2B81F || r >= 0x2B920 && r <= 0x2CEAF ||
		r >= 0xF900 && r <= 0xFAFF || r >= 0x2F800 && r <= 0x2FA1F
}

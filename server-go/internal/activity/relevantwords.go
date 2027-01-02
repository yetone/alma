package activity

import (
	_ "embed"
	"math"
	"sort"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"github.com/yetone/alma/server-go/internal/tokenizer"
)

// Which past activity a message is about (postmortem/873). The embedding
// score alone cannot tell: multilingual-e5-small puts any two texts at
// 0.72–0.90, so "over 0.75" was nearly everything. A frame now counts when
// its score is very high, or when it stands out from this message's usual
// score AND shows the words the message is about. The Node twin is
// electron/services/activityRelevance.ts.
const (
	relSure      = 0.90    // related on the score alone
	relAbove     = 0.02    // over the message's usual score, with a third of its words
	relFar       = 0.05    // over it by this much, a sixth of them will do
	relUsual     = 0.84    // the usual score with too few frames to tell
	relUsualMin  = 0.82    // and never taken for less: two languages score low together
	relUsualFrom = 30      // frames it takes to tell
	relShare     = 1.0 / 3 // of the message's words, by weight, on the screen
	relShareFar  = 1.0 / 6
	relWordSum   = 0.5 // and at least this much weight
	relWordFloor = 0.3 // a word on every screen still says a little
	relRead      = 400 // best frames whose text is read
	relSample    = 300 // frames the words' rarity is counted in
)

// relevant_stop.txt: words that say nothing about a subject, and the verbs
// and nouns every request to an agent is made of.
//
//go:embed relevant_stop.txt
var relStopText string

var relStop = sync.OnceValue(func() map[string]bool {
	m := map[string]bool{}
	for _, w := range strings.Fields(relStopText) {
		m[w] = true
	}
	return m
})

func relCJK(r rune) bool {
	return r >= 0x3040 && r <= 0x30ff || r >= 0x3400 && r <= 0x4dbf || r >= 0x4e00 && r <= 0x9fff || r >= 0xac00 && r <= 0xd7af
}

// relWords are the words a message is about, lower case, each once.
// ok=false: the text is Node's to split (tokenizer.ForIndex).
func relWords(text string) (words []string, ok bool) {
	cut, ok := tokenizer.ForIndex(text)
	if !ok {
		return nil, false
	}
	seen := map[string]bool{}
	for _, w := range strings.FieldsFunc(strings.ToLower(cut), func(r rune) bool {
		return !(unicode.IsLetter(r) || unicode.IsNumber(r) || unicode.IsMark(r) || r == '_' || r == '-' || r == '.')
	}) {
		w = strings.Trim(w, ".-_")
		first, _ := utf8.DecodeRuneInString(w)
		least := 3
		if relCJK(first) {
			least = 2
		}
		if utf8.RuneCountInString(w) < least || seen[w] || relStop()[w] ||
			strings.IndexFunc(w, func(r rune) bool { return r < 0x3040 || r > 0x309f }) < 0 { // only hiragana: grammar
			continue
		}
		seen[w] = true
		words = append(words, w)
	}
	return words, true
}

// relShows says that a screen's text (lower case) has the word: CJK
// anywhere, other scripts as a whole word.
func relShows(text, word string) bool {
	if first, _ := utf8.DecodeRuneInString(word); relCJK(first) {
		return strings.Contains(text, word)
	}
	in := func(r rune) bool { return (unicode.IsLetter(r) || unicode.IsNumber(r)) && !relCJK(r) }
	for at := 0; ; {
		i := strings.Index(text[at:], word)
		if i < 0 {
			return false
		}
		from, to := at+i, at+i+len(word)
		before, _ := utf8.DecodeLastRuneInString(text[:from])
		after, _ := utf8.DecodeRuneInString(text[to:])
		if (from == 0 || !in(before)) && (to == len(text) || !in(after)) {
			return true
		}
		at = to
	}
}

// relWeights: 1 for a word on none of the sampled screens, less the more
// of them show it.
func relWeights(words, sample []string) []float64 {
	n := float64(len(sample) + 51)
	out := make([]float64, len(words))
	for i, w := range words {
		d := 1.0
		for _, t := range sample {
			if relShows(t, w) {
				d++
			}
		}
		out[i] = max(relWordFloor, math.Log(n/d)/math.Log(n))
	}
	return out
}

// relAboutWords says that the screen, over the message's usual score by
// above, shows enough of its words.
func relAboutWords(text string, above float64, words []string, weights []float64) bool {
	if above < relAbove {
		return false
	}
	var sum, all float64
	for i, w := range words {
		all += weights[i]
		if relShows(text, w) {
			sum += weights[i]
		}
	}
	share := relShare
	if above >= relFar {
		share = relShareFar
	}
	return sum >= relWordSum && sum >= all*share
}

// relUsualScore is the middle of this message's scores.
func relUsualScore(scores []float64) float64 {
	if len(scores) < relUsualFrom {
		return relUsual
	}
	s := append([]float64(nil), scores...)
	sort.Float64s(s)
	return max(s[len(s)/2], relUsualMin)
}

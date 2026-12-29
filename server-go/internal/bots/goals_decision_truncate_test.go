package bots

import (
	"context"
	"strings"
	"testing"
	"unicode/utf8"
)

// Regression test for gtask_eae10aa540 defect #3: goal decisions were cut
// at exactly 600 bytes with byte slicing, which can split a multi-byte
// UTF-8 sequence; the invalid tail then became U+FFFD when the decisions
// slice was JSON-encoded into bot_goals, so stored rows ended with U+FFFD.

// A >600B decision whose byte 600 splits a rune must persist as a
// valid-UTF-8 prefix, without any U+FFFD introduced by JSON encoding.
func TestAddDecisionTruncationStaysValidUTF8(t *testing.T) {
	gb, roomID, botID := newTruncateTestBoard(t)
	ctx := context.Background()
	// 2 ASCII bytes + 250 x 3-byte runes = 752B; byte 600 splits rune #199.
	text := "ab" + strings.Repeat("证", 250)
	goal, err := gb.AddDecision(ctx, roomID, text, botID)
	if err != nil {
		t.Fatalf("AddDecision: %v", err)
	}
	if len(goal.Decisions) == 0 {
		t.Fatalf("decision not persisted")
	}
	dec := goal.Decisions[len(goal.Decisions)-1]
	if len(dec.Text) > 600 {
		t.Fatalf("decision exceeds cap: %d", len(dec.Text))
	}
	if strings.ContainsRune(dec.Text, '\uFFFD') {
		tail := dec.Text
		if len(tail) > 9 {
			tail = tail[len(tail)-9:]
		}
		t.Fatalf("DEFECT #3 RED: decision text contains U+FFFD (len=%d, tail=%q)", len(dec.Text), tail)
	}
	if !utf8.ValidString(dec.Text) {
		t.Fatalf("decision text is invalid UTF-8")
	}
	if !strings.HasPrefix(text, dec.Text) {
		t.Fatalf("decision text is not a prefix of the input (len=%d)", len(dec.Text))
	}
	// Exact-boundary input (600B = 200 x 3-byte runes) passes untouched.
	exact := strings.Repeat("设", 200)
	g2, err := gb.AddDecision(ctx, roomID, exact, botID)
	if err != nil {
		t.Fatalf("AddDecision exact: %v", err)
	}
	if got := g2.Decisions[len(g2.Decisions)-1].Text; got != exact {
		t.Fatalf("exact 600B decision was altered (len=%d)", len(got))
	}
}

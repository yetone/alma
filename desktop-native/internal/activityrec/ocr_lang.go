package activityrec

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

var (
	errWinOCRUnavailable = errors.New("windows OCR unavailable")
	errWinOCRClosed      = errors.New("windows OCR closed")
)

// winOCRLangSelection describes the Windows.Media.Ocr language chosen for
// the configured ocrLanguages against AvailableRecognizerLanguages.
type winOCRLangSelection struct {
	Selected     string
	Available    []string
	Matched      []string
	Skipped      []string
	UsedFallback bool
}

type bcp47Tag struct {
	raw    string
	norm   string
	lang   string
	script string
	region string
}

func parseBCP47(raw string) bcp47Tag {
	t := strings.TrimSpace(raw)
	if t == "" {
		return bcp47Tag{}
	}
	norm := strings.ToLower(strings.ReplaceAll(t, "_", "-"))
	parts := strings.Split(norm, "-")
	out := bcp47Tag{raw: t, norm: norm, lang: parts[0]}
	for _, p := range parts[1:] {
		if len(p) == 1 {
			// Stop at BCP-47 singleton extensions (e.g. -u-..., -x-...).
			break
		}
		if out.script == "" && len(p) == 4 && isASCIILetters(p) {
			out.script = p
			continue
		}
		if out.region == "" && ((len(p) == 2 && isASCIILetters(p)) || (len(p) == 3 && isASCIIDigits(p))) {
			out.region = p
			continue
		}
	}
	// Map legacy Chinese region tags so zh-CN matches zh-Hans-CN and
	// zh-TW/zh-HK match zh-Hant-TW/zh-Hant-HK, while zh-Hans never
	// accidentally matches zh-Hant-*.
	if out.lang == "zh" && out.script == "" {
		switch out.region {
		case "cn", "sg":
			out.script = "hans"
		case "tw", "hk", "mo":
			out.script = "hant"
		}
	}
	return out
}

func isASCIILetters(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < 'a' || s[i] > 'z' {
			return false
		}
	}
	return len(s) > 0
}

func isASCIIDigits(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return len(s) > 0
}

// parseOCRLanguages splits a comma-separated ocrLanguages string into
// trimmed, non-empty BCP-47 tags.
func parseOCRLanguages(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	var out []string
	for _, part := range strings.Split(raw, ",") {
		if s := strings.TrimSpace(part); s != "" {
			out = append(out, s)
		}
	}
	return out
}

func matchAvailableLang(req bcp47Tag, avail []bcp47Tag) (string, bool) {
	if req.lang == "" || len(avail) == 0 {
		return "", false
	}
	// Tier 1: exact normalized tag (e.g. en-US == en-US, ja == ja).
	for _, a := range avail {
		if a.norm == req.norm {
			return a.raw, true
		}
	}
	// Tier 2: same language, script, and region (e.g. zh-CN -> zh-Hans-CN).
	if req.region != "" {
		for _, a := range avail {
			if a.lang == req.lang && a.region == req.region && scriptsCompatible(req.script, a.script) {
				return a.raw, true
			}
		}
	}
	// Tier 3: same language and explicit script (e.g. zh-Hans -> zh-Hans-CN,
	// zh-Hant -> zh-Hant-TW; never crosses Hans <-> Hant).
	if req.script != "" {
		for _, a := range avail {
			if a.lang == req.lang && a.script == req.script {
				return a.raw, true
			}
		}
		return "", false
	}
	// Tier 4: same base language when script wasn't constrained (e.g. ja <-> ja-JP,
	// en-US -> en-GB when only en-GB is installed, zh -> zh-Hans-CN).
	for _, a := range avail {
		if a.lang == req.lang {
			return a.raw, true
		}
	}
	return "", false
}

func scriptsCompatible(a, b string) bool {
	return a == "" || b == "" || a == b
}

// isNonLatinOCRLang reports whether a Windows OCR language recognizer covers
// a non-Latin script (plus ASCII/Latin). On bilingual Windows machines where
// both en-US and zh-Hans-CN are installed and configured, Windows' single-
// language OcrEngine must pick the non-Latin recognizer because en-US cannot
// recognize CJK/non-Latin characters whereas CJK recognizers also read Latin.
func isNonLatinOCRLang(tag string) bool {
	p := parseBCP47(tag)
	if p.script == "latn" {
		return false
	}
	switch p.lang {
	case "zh", "ja", "ko", "ar", "he", "ru", "uk", "bg", "sr", "el",
		"th", "hi", "bn", "ta", "te", "ml", "kn", "gu", "pa", "mr",
		"ur", "fa", "ka", "hy", "am", "my", "km", "lo", "si":
		return true
	}
	return false
}

// selectWinOCRLanguage filters requested ocrLanguages against Windows'
// AvailableRecognizerLanguages and chooses the single best OcrEngine
// language. Uninstalled tags (e.g. zh-Hant on a Simplified-Chinese-only
// machine) are skipped rather than causing engine creation to fail. If no
// configured language is installed, it falls back to userProfileTag
// (TryCreateFromUserProfileLanguages) or the first installed recognizer.
func selectWinOCRLanguage(requested, available []string, userProfileTag string) winOCRLangSelection {
	var availParsed []bcp47Tag
	var availClean []string
	seenAvail := map[string]bool{}
	for _, raw := range available {
		p := parseBCP47(raw)
		if p.lang == "" || seenAvail[p.norm] {
			continue
		}
		seenAvail[p.norm] = true
		availParsed = append(availParsed, p)
		availClean = append(availClean, p.raw)
	}

	sel := winOCRLangSelection{Available: availClean}

	seenMatched := map[string]bool{}
	for _, raw := range requested {
		p := parseBCP47(raw)
		if p.lang == "" {
			continue
		}
		if m, ok := matchAvailableLang(p, availParsed); ok {
			if !seenMatched[m] {
				seenMatched[m] = true
				sel.Matched = append(sel.Matched, m)
			}
		} else {
			sel.Skipped = append(sel.Skipped, p.raw)
		}
	}

	profileCanonical := strings.TrimSpace(userProfileTag)
	if profileCanonical != "" {
		if m, ok := matchAvailableLang(parseBCP47(profileCanonical), availParsed); ok {
			profileCanonical = m
		}
	}

	if len(sel.Matched) > 0 {
		firstNonLatin := ""
		for _, m := range sel.Matched {
			if isNonLatinOCRLang(m) {
				firstNonLatin = m
				break
			}
		}
		switch {
		case profileCanonical != "" && slices.Contains(sel.Matched, profileCanonical) &&
			(isNonLatinOCRLang(profileCanonical) || firstNonLatin == ""):
			sel.Selected = profileCanonical
		case firstNonLatin != "":
			sel.Selected = firstNonLatin
		default:
			sel.Selected = sel.Matched[0]
		}
		return sel
	}

	// No configured language matched an installed pack (or requested was empty).
	sel.UsedFallback = len(requested) > 0
	if profileCanonical != "" {
		sel.Selected = profileCanonical
	} else if len(availClean) > 0 {
		sel.Selected = availClean[0]
	}
	return sel
}

// formatWinOCRReadyLog formats a single clear startup diagnostic line for
// Windows OCR initialization.
func formatWinOCRReadyLog(sel winOCRLangSelection) string {
	var details []string
	if sel.UsedFallback {
		details = append(details, "fallback to profile/default")
	}
	if len(sel.Available) > 0 {
		details = append(details, "available: "+strings.Join(sel.Available, ", "))
	}
	if len(sel.Skipped) > 0 {
		details = append(details, "skipped uninstalled: "+strings.Join(sel.Skipped, ", "))
	}
	if len(details) == 0 {
		return fmt.Sprintf("[ActivityRecorder] Windows OCR ready: using %s", sel.Selected)
	}
	return fmt.Sprintf("[ActivityRecorder] Windows OCR ready: using %s (%s)", sel.Selected, strings.Join(details, "; "))
}

// joinWinOCRLineWords joins Windows.Media.Ocr words from one OcrLine into
// natural text. Windows' CJK recognizers emit each ideograph/kana character as
// a separate OcrWord and OcrLine.Text joins them with spaces ("活 动 记 录"),
// which breaks trigram/LIKE search and bloats tokens; omitting spaces between
// adjacent no-space CJK runes restores natural text while preserving spaces
// between Latin/Hangul words.
func joinWinOCRLineWords(words []string) string {
	var b strings.Builder
	var prevLast rune
	hasPrev := false
	for _, raw := range words {
		w := strings.TrimSpace(raw)
		if w == "" {
			continue
		}
		first, _ := utf8.DecodeRuneInString(w)
		last, _ := utf8.DecodeLastRuneInString(w)
		if hasPrev {
			if !(isNoSpaceCJKRune(prevLast) && isNoSpaceCJKRune(first)) {
				b.WriteByte(' ')
			}
		}
		b.WriteString(w)
		prevLast = last
		hasPrev = true
	}
	return b.String()
}

func isNoSpaceCJKRune(r rune) bool {
	if unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Bopomofo) {
		return true
	}
	// CJK symbols & punctuation (。、「」【】《》), CJK compatibility forms,
	// fullwidth ASCII punctuation/variants (，。：；！？（）).
	return (r >= 0x3000 && r <= 0x303F) ||
		(r >= 0xFE30 && r <= 0xFE4F) ||
		(r >= 0xFF01 && r <= 0xFF60) ||
		(r >= 0xFFE0 && r <= 0xFFE6)
}

func formatWinOCRLines(lines []string) string {
	var out []string
	for _, l := range lines {
		if t := strings.TrimSpace(l); t != "" {
			out = append(out, t)
		}
	}
	return strings.Join(out, "\n")
}

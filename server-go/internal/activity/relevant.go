package activity

import (
	"context"
	"database/sql"
	"errors"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

// RELEVANCE_DEFAULTS and ActivityEmbedder's OCR_SEARCH_MAX_CANDIDATES.
const (
	relTopK       = 3
	relLookbackMs = 24 * 60 * 60 * 1000
	relMaxChars   = 800
	relCandidates = 5000
)

// errRelBlob is an embedding blob bufferToFloat32 throws on (a length that
// is not whole float32s): the search throws, so the turn gets nothing.
var errRelBlob = errors.New("activity: embedding blob is not float32s")

// errArrayLen is the RangeError search throws for a limit parseInt makes
// NaN (G266).
var errArrayLen = errors.New("Invalid array length")

// RelevantContext is getRelevantActivityContext(store, embedder, userMessage)
// with the query embedded by embed (G264): "" when no session is about the
// message (relevantwords.go). An error other than ErrDefer is a search Node's caller would
// catch (the turn gets nothing); ErrDefer is a row or text this port does
// not reproduce.
func RelevantContext(ctx context.Context, db *sql.DB, now time.Time, userMessage string,
	embed func(ctx context.Context, text string) ([]float32, error)) (string, error) {
	u := toU16(userMessage)
	if u.lone() {
		return "", errDefer
	}
	text := u.trim().String()
	if text == "" {
		return "", nil
	}
	nowMs := float64(now.UnixMilli())
	since := nowMs - relLookbackMs
	if none, err := noFramesSince(ctx, db, since); err != nil || none {
		return "", err // nothing to find: the message is not embedded
	}
	var seen relSeen
	matches, err := relSearch(ctx, db, text, relRead, since, embed, &seen)
	if err != nil || len(matches) == 0 {
		return "", err
	}
	if matches, err = relAbout(ctx, db, text, matches, seen); err != nil {
		return "", err
	}
	type best struct {
		id    string
		score float64
	}
	var order []best
	at := map[string]int{}
	for _, m := range matches {
		if math.IsNaN(m.score) || math.IsInf(m.score, 0) || m.createdAt < since {
			continue
		}
		if i, ok := at[m.sessionID]; ok {
			if m.score > order[i].score {
				order[i].score = m.score
			}
			continue
		}
		at[m.sessionID] = len(order)
		order = append(order, best{m.sessionID, m.score})
	}
	if len(order) == 0 {
		return "", nil
	}
	sort.SliceStable(order, func(i, j int) bool { return order[i].score > order[j].score })
	order = order[:min(len(order), relTopK)]

	lines := []string{"## Relevant past activity (matched to your message)"}
	for _, b := range order {
		rw, err := getSession(db, b.id)
		if err != nil {
			return "", err
		}
		if rw == nil {
			continue
		}
		s, err := toDigestSession(rw)
		if err != nil {
			return "", err
		}
		if !jsonx.Truthy(s.title) {
			continue // still pending analysis: nothing to render
		}
		ageMin := max(0, jsRound((nowMs-s.startedAt)/60000))
		dur := 0.0
		if s.durationMs != nil {
			dur = *s.durationMs
		}
		desc := ""
		switch d := s.obj.Val("analysisDescription").(type) {
		case nil:
		case string:
			var ok bool
			if desc, ok = jsSlice(collapse(d), 160); !ok {
				return "", errDefer
			}
		default:
			return "", errDefer // (x ?? '').replace of a non-string throws
		}
		when := num(ageMin) + "m ago"
		if ageMin >= 60 {
			when = num(jsRound(ageMin/60)) + "h ago"
		}
		tag := ""
		if p := s.obj.Val("project"); jsonx.Truthy(p) {
			tag = " _[" + jsonx.ToString(p) + "]_"
		}
		lines = append(lines, "- "+when+", ~"+num(jsRound(dur/60000))+"m: **"+jsonx.ToString(s.title)+"**"+tag+
			" — "+desc+" _(score "+relFixed2(b.score)+")_")
	}
	if len(lines) == 1 {
		return "", nil // renderRelevantActivityContext([]) is ''
	}
	out := strings.Join(lines, "\n")
	if len(toU16(out)) > relMaxChars {
		head, ok := jsSlice(out, relMaxChars-15)
		if !ok {
			return "", errDefer
		}
		out = head + "\n… [truncated]"
	}
	if toU16(out).lone() {
		return "", errDefer
	}
	return out, nil
}

type relMatch struct {
	sessionID string
	createdAt float64
	score     float64
	// The rest of the frame's row, as the driver reads it (G266's answer).
	id               string
	snapshotID, text any
}

// relSeen is every frame a search scored, newest first.
type relSeen struct {
	ids    []string
	scores []float64
}

// relAbout keeps the matches the message is about.
func relAbout(ctx context.Context, db *sql.DB, message string, matches []relMatch, seen relSeen) ([]relMatch, error) {
	words, ok := relWords(message)
	if !ok {
		return nil, errDefer
	}
	usual := relUsualScore(seen.scores)
	var weights []float64
	if len(words) > 0 && matches[0].score-usual >= relAbove {
		sample, err := relTexts(ctx, db, seen.ids)
		if err != nil {
			return nil, err
		}
		weights = relWeights(words, sample)
	}
	var out []relMatch
	for _, m := range matches {
		t, _ := m.text.(string)
		if m.score >= relSure || weights != nil && relAboutWords(strings.ToLower(t), m.score-usual, words, weights) {
			out = append(out, m)
		}
	}
	return out, nil
}

// relTexts are the texts of frames spread evenly over ids, lower case.
func relTexts(ctx context.Context, db *sql.DB, ids []string) ([]string, error) {
	step := max(1, (len(ids)+relSample-1)/relSample)
	var args []any
	for i := 0; i < len(ids); i += step {
		args = append(args, ids[i])
	}
	rows, err := db.QueryContext(ctx, `SELECT text FROM activity_ocr_frames WHERE id IN (?`+strings.Repeat(",?", len(args)-1)+`)`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var t sql.NullString
		if err := rows.Scan(&t); err != nil {
			return nil, err
		}
		out = append(out, strings.ToLower(t.String))
	}
	return out, rows.Err()
}

// noFramesSince says that the search has nothing to look through: no frame
// with a vector, or none as young as since.
func noFramesSince(ctx context.Context, db *sql.DB, since float64) (bool, error) {
	var created any
	err := db.QueryRowContext(ctx, `SELECT created_at FROM activity_ocr_frames WHERE embedding IS NOT NULL ORDER BY created_at DESC LIMIT 1`).Scan(&created)
	if errors.Is(err, sql.ErrNoRows) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	ts, ok := relNum(created)
	return ok && ts < since, nil
}

// relSearch is ActivityEmbedder.search(query, limit, since) on its
// normalized vector index: the newest 5000 embedded frames, each scaled to
// unit length in float32, scored by a four-lane dot product with the
// unit-length float32 query, until a frame older than since; the best limit,
// ties kept in index order. With seen, every score is noted there and limit
// is not held to 100.
func relSearch(ctx context.Context, db *sql.DB, query string, limit, since float64,
	embed func(ctx context.Context, text string) ([]float32, error), seen *relSeen) ([]relMatch, error) {
	qv, err := embed(ctx, query)
	if err != nil {
		return nil, err
	}
	dim := len(qv)
	var qNorm float64
	for _, v := range qv {
		qNorm += float64(v) * float64(v)
	}
	qMag := math.Sqrt(qNorm)
	if qMag == 0 || math.IsNaN(qMag) || math.IsInf(qMag, 0) {
		return nil, nil
	}
	if math.IsNaN(limit) {
		return nil, errArrayLen // new Array(NaN)
	}
	invQ := 1 / qMag
	q := make([]float32, dim)
	for i, v := range qv {
		q[i] = float32(float64(v) * invQ)
	}
	rows, err := db.QueryContext(ctx, `SELECT id, created_at, embedding FROM activity_ocr_frames WHERE embedding IS NOT NULL ORDER BY created_at DESC LIMIT ?`, relCandidates)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	topK := int(math.Min(math.Max(limit, 1), 100))
	if seen != nil {
		topK = int(limit)
	}
	var topIDs []string
	var topScores []float64
	push := func(id string, sc float64) {
		if math.IsNaN(sc) || math.IsInf(sc, 0) {
			return
		}
		if len(topIDs) == topK && sc <= topScores[topK-1] {
			return
		}
		pos := len(topIDs)
		if pos < topK {
			topIDs, topScores = append(topIDs, ""), append(topScores, 0)
		} else {
			pos = topK - 1
		}
		for pos > 0 && sc > topScores[pos-1] {
			topScores[pos], topIDs[pos] = topScores[pos-1], topIDs[pos-1]
			pos--
		}
		topScores[pos], topIDs[pos] = sc, id
	}
	vec := make([]float32, dim)
	d4 := dim &^ 3
	for rows.Next() {
		var id string
		var created any
		var blob []byte
		if err := rows.Scan(&id, &created, &blob); err != nil {
			return nil, err
		}
		if len(blob) == 0 {
			continue // a zero-length Buffer is truthy but holds no vector
		}
		if len(blob)%4 != 0 {
			return nil, errRelBlob
		}
		ts, ok := relNum(created)
		if !ok {
			return nil, errDefer
		}
		if len(blob)/4 != dim {
			continue
		}
		if ts < since {
			break
		}
		var nb float64
		for j := range dim {
			x := float64(math.Float32frombits(leU32(blob[4*j:])))
			vec[j] = float32(x)
			nb += x * x
		}
		mag := math.Sqrt(nb)
		if mag > 0 && !math.IsInf(mag, 0) && !math.IsNaN(mag) {
			inv := 1 / mag
			for j := range dim {
				vec[j] = float32(float64(vec[j]) * inv)
			}
		} else {
			clear(vec)
		}
		var s0, s1, s2, s3 float64
		for j := 0; j < d4; j += 4 {
			s0 += float64(q[j]) * float64(vec[j])
			s1 += float64(q[j+1]) * float64(vec[j+1])
			s2 += float64(q[j+2]) * float64(vec[j+2])
			s3 += float64(q[j+3]) * float64(vec[j+3])
		}
		dot := s0 + s1 + s2 + s3
		for j := d4; j < dim; j++ {
			dot += float64(q[j]) * float64(vec[j])
		}
		push(id, dot)
		if seen != nil {
			seen.ids, seen.scores = append(seen.ids, id), append(seen.scores, dot)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()
	if len(topIDs) == 0 {
		return nil, nil
	}
	// getOcrFramesByIds: the winners' rows.
	args := make([]any, len(topIDs))
	for i, id := range topIDs {
		args[i] = id
	}
	frames, err := db.QueryContext(ctx, `SELECT id, session_id, created_at, snapshot_id, text FROM activity_ocr_frames WHERE id IN (?`+strings.Repeat(",?", len(args)-1)+`)`, args...)
	if err != nil {
		return nil, err
	}
	defer frames.Close()
	byID := map[string]relMatch{}
	for frames.Next() {
		var id string
		var sid, created, snap, text any
		if err := frames.Scan(&id, &sid, &created, &snap, &text); err != nil {
			return nil, err
		}
		str, ok := sid.(string)
		ts, ok2 := relNum(created)
		if !ok || !ok2 {
			return nil, errDefer
		}
		byID[id] = relMatch{sessionID: str, createdAt: ts, id: id, snapshotID: snap, text: text}
	}
	if err := frames.Err(); err != nil {
		return nil, err
	}
	var out []relMatch
	for i, id := range topIDs {
		if m, ok := byID[id]; ok {
			m.score = topScores[i]
			out = append(out, m)
		}
	}
	return out, nil
}

func relNum(v any) (float64, bool) {
	switch x := v.(type) {
	case int64:
		return float64(x), true
	case float64:
		return x, true
	}
	return 0, false
}

func leU32(b []byte) uint32 {
	return uint32(b[0]) | uint32(b[1])<<8 | uint32(b[2])<<16 | uint32(b[3])<<24
}

// relFixed2 is score.toFixed(2) for a finite score: the nearer of the two
// hundredths around its exact value, the larger on a tie.
func relFixed2(x float64) string {
	neg := x < 0
	if neg {
		x = -x
	}
	exact := strconv.FormatFloat(x, 'f', 1100, 64)
	dot := strings.IndexByte(exact, '.')
	digits := []byte(exact[:dot] + exact[dot+1:dot+3])
	if exact[dot+3] >= '5' {
		i := len(digits) - 1
		for ; i >= 0 && digits[i] == '9'; i-- {
			digits[i] = '0'
		}
		if i < 0 {
			digits = append([]byte{'1'}, digits...)
		} else {
			digits[i]++
		}
	}
	s := string(digits[:len(digits)-2]) + "." + string(digits[len(digits)-2:])
	if neg {
		s = "-" + s // x < 0 keeps its sign even when it rounds to zero
	}
	return s
}

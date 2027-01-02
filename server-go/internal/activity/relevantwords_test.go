package activity

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/yetone/alma/server-go/internal/routetest"
)

// testdata/relevance.json is read by the Node twin's test too
// (electron/services/activityRelevance.test.ts).
type relFixture struct {
	Words []struct {
		Text string
		Want []string
	}
	Picks []struct {
		Why, Message string
		Usual        float64
		Frames       [][3]any
		Want         []string
	}
}

func TestRelevanceFixture(t *testing.T) {
	raw, err := os.ReadFile("testdata/relevance.json")
	if err != nil {
		t.Fatal(err)
	}
	var fx relFixture
	if err := json.Unmarshal(raw, &fx); err != nil {
		t.Fatal(err)
	}
	for _, c := range fx.Words {
		if got, ok := relWords(c.Text); !ok || !slices.Equal(got, c.Want) && len(got)+len(c.Want) > 0 {
			t.Errorf("%q: %q, want %q", c.Text, got, c.Want)
		}
	}
	for _, c := range fx.Picks {
		// The whole way through the database: 40 screens at the usual score,
		// then these.
		db := routetest.DB(t, schema)
		now := time.UnixMilli(100_000_000_000)
		n := 0
		add := func(id, text string, score float64) {
			n++
			v := relBlob(float32(score), float32(math.Sqrt(1-score*score)), 0, 0)
			if _, err := db.Exec(`INSERT INTO activity_ocr_frames (id, snapshot_id, session_id, text, created_at, embedding) VALUES (?, 'p', ?, ?, ?, ?)`,
				fmt.Sprint(id, n), id, text, now.UnixMilli()-int64(n)*9000, v); err != nil {
				t.Fatal(err)
			}
			if _, err := db.Exec(`INSERT OR IGNORE INTO activity_sessions (id, started_at, app_names, analysis_status, analysis_title, created_at, updated_at) VALUES (?, ?, '[]', 'analyzed', ?, 1, 1)`,
				id, now.UnixMilli()-3_600_000, id); err != nil {
				t.Fatal(err)
			}
		}
		for range 40 {
			add("usual", "File Edit View 菜单 窗口 帮助", c.Usual)
		}
		for _, f := range c.Frames {
			add(f[0].(string), f[2].(string), f[1].(float64))
		}
		out, err := RelevantContext(context.Background(), db, now, c.Message,
			func(context.Context, string) ([]float32, error) { return []float32{1, 0, 0, 0}, nil })
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, l := range strings.Split(out, "\n") {
			if p := strings.Split(l, "**"); len(p) == 3 {
				got = append(got, p[1])
			}
		}
		if !slices.Equal(got, c.Want) && len(got)+len(c.Want) > 0 {
			t.Errorf("%s: %q brought %q, want %q", c.Why, c.Message, got, c.Want)
		}
	}
}

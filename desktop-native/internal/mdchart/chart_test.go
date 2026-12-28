package mdchart

import (
	"math"
	"strings"
	"testing"
)

func mustParse(t *testing.T, src string) *Spec {
	t.Helper()
	s, ok := Parse(src)
	if !ok {
		t.Fatalf("Parse failed: %s", src)
	}
	return s
}

func mustFail(t *testing.T, src string) {
	t.Helper()
	if s, ok := Parse(src); ok {
		t.Fatalf("Parse should fail: %s -> %+v", src, s)
	}
}

func sameFloats(a, b []float64) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] && !(math.IsNaN(a[i]) && math.IsNaN(b[i])) {
			return false
		}
	}
	return true
}

func sameStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestParseAllKindsJSONAndYAML(t *testing.T) {
	cases := []struct {
		name, json, yaml, kind string
		pie                    bool
	}{
		{
			"bars",
			`{"kind":"bars","title":"Bars","labels":["A","B"],"series":[1,3]}`,
			"kind: bars\ntitle: Bars\nlabels: [A, B]\nseries: [1, 3]\n",
			"bars", false,
		},
		{
			"bar-alias",
			`{"kind":"bar","series":[1,2]}`,
			"kind: bar\nseries: [1, 2]\n",
			"bars", false,
		},
		{
			"default-bars",
			`{"series":[1,2]}`,
			"series: [1, 2]\n",
			"bars", false,
		},
		{
			"line",
			`{"kind":"line","title":"Line","labels":["A","B","C"],"series":[1,4,2]}`,
			"kind: line\ntitle: Line\nlabels: [A, B, C]\nseries: [1, 4, 2]\n",
			"line", false,
		},
		{
			"area",
			`{"kind":"area","title":"Area","labels":["A","B"],"series":[2,5]}`,
			"kind: area\ntitle: Area\nlabels:\n  - A\n  - B\nseries: [2, 5]\n",
			"area", false,
		},
		{
			"donut",
			`{"kind":"donut","title":"Donut","series":[{"label":"a","value":2},{"label":"b","value":3}]}`,
			"kind: donut\ntitle: Donut\nseries:\n  - label: a\n    value: 2\n  - label: b\n    value: 3\n",
			"donut", false,
		},
		{
			"pie",
			`{"kind":"pie","series":[{"label":"a","value":1},{"label":"b","value":2}]}`,
			"kind: pie\nseries:\n  - label: a\n    value: 1\n  - label: b\n    value: 2\n",
			"donut", true,
		},
		{
			"spark",
			`{"kind":"spark","title":"Spark","series":[1,2,3]}`,
			"kind: spark\ntitle: Spark\nseries: [1, 2, 3]\n",
			"spark", false,
		},
		{
			"sparkline",
			`{"kind":"sparkline","series":[0,2,1]}`,
			"kind: sparkline\nseries: [0, 2, 1]\n",
			"spark", false,
		},
		{
			"heatmap",
			`{"kind":"heatmap","title":"Heat","rows":["r1","r2"],"cells":[[0,2],[4,1]]}`,
			"kind: heatmap\ntitle: Heat\nrows: [r1, r2]\ncells:\n  - [0, 2]\n  - [4, 1]\n",
			"heatmap", false,
		},
		{
			"scatter",
			`{"kind":"scatter","title":"Scatter","points":[{"id":"a","x":1,"y":2},{"id":"b","x":3,"y":4}]}`,
			"kind: scatter\ntitle: Scatter\npoints:\n  - id: a\n    x: 1\n    y: 2\n  - id: b\n    x: 3\n    y: 4\n",
			"scatter", false,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			for _, src := range []string{tc.json, tc.yaml} {
				s, ok := Parse(src)
				if !ok {
					t.Fatalf("Parse failed: %s", src)
				}
				if s.Kind != tc.kind || s.Pie != tc.pie {
					t.Fatalf("kind=%q pie=%v, want %q %v (%s)", s.Kind, s.Pie, tc.kind, tc.pie, src)
				}
			}
		})
	}
}

func TestSeriesForms(t *testing.T) {
	s := mustParse(t, `{"kind":"bars","labels":["A","B"],"series":[1,3]}`)
	if !sameStrings(s.Labels, []string{"A", "B"}) || len(s.Series) != 1 || !sameFloats(s.Series[0].Values, []float64{1, 3}) {
		t.Fatalf("plain bars = %+v", s)
	}

	s = mustParse(t, `{"kind":"line","series":[1,2,3]}`)
	if !sameStrings(s.Labels, []string{"0", "1", "2"}) {
		t.Fatalf("padded labels = %v", s.Labels)
	}

	s = mustParse(t, `{"kind":"line","labels":["x"],"series":[1,2,3]}`)
	if !sameStrings(s.Labels, []string{"x", "1", "2"}) {
		t.Fatalf("partly padded labels = %v", s.Labels)
	}

	s = mustParse(t, `{"kind":"bars","series":{"label":"api","values":[1,2],"token":"t"}}`)
	if len(s.Series) != 1 || s.Series[0].Label != "api" || s.Series[0].Token != "t" ||
		!sameFloats(s.Series[0].Values, []float64{1, 2}) || !sameStrings(s.Labels, []string{"0", "1"}) {
		t.Fatalf("map series = %+v", s)
	}

	s = mustParse(t, `{"kind":"donut","series":{"label":"a","value":5}}`)
	if len(s.Series) != 1 || !sameFloats(s.Series[0].Values, []float64{5}) ||
		!sameStrings(s.Series[0].Titles, []string{"a"}) || !sameStrings(s.Labels, []string{"a"}) {
		t.Fatalf("map point series = %+v", s)
	}

	for _, src := range []string{`{"kind":"bars","values":[4,5]}`, `{"kind":"line","data":[6,7]}`} {
		s = mustParse(t, src)
		if len(s.Series) != 1 || len(s.Series[0].Values) != 2 {
			t.Fatalf("root list fallback %s = %+v", src, s)
		}
	}

	s = mustParse(t, `{"kind":"bars","labels":["a","b"],"stacked":true,"series":[{"label":"api","values":[1,2]},{"label":"web","values":[3,4]}]}`)
	if !s.Stacked || len(s.Series) != 2 || s.Series[0].Label != "api" || s.Series[1].Label != "web" ||
		!sameFloats(s.Series[1].Values, []float64{3, 4}) {
		t.Fatalf("stacked series = %+v", s)
	}

	s = mustParse(t, `{"kind":"line","series":[{"label":"a","data":[1,2]},{"label":"b","data":[3,4],"titles":["p","q"],"token":"tok"}]}`)
	if len(s.Series) != 2 || !sameFloats(s.Series[0].Values, []float64{1, 2}) ||
		!sameStrings(s.Series[1].Titles, []string{"p", "q"}) || s.Series[1].Token != "tok" {
		t.Fatalf("data series = %+v", s)
	}

	s = mustParse(t, `{"kind":"line","series":[{"label":"a","values":[1]},2,{"label":"b"}]}`)
	if len(s.Series) != 1 || s.Series[0].Label != "a" {
		t.Fatalf("skipped invalid series = %+v", s)
	}

	s = mustParse(t, `{"kind":"bars","labels":["L1","L2"],"series":[{"value":1},{"value":2,"label":"own"}]}`)
	if len(s.Series) != 1 || !sameFloats(s.Series[0].Values, []float64{1, 2}) ||
		!sameStrings(s.Series[0].Titles, []string{"L1", "own"}) || !sameStrings(s.Labels, []string{"L1", "L2"}) {
		t.Fatalf("point items = %+v", s)
	}

	s = mustParse(t, `{"kind":"donut","series":[{"value":1,"series":"grp","token":"tk"},{"value":2,"series":"other","token":"other"}]}`)
	if len(s.Series) != 1 || s.Series[0].Label != "grp" || s.Series[0].Token != "tk" ||
		!sameFloats(s.Series[0].Values, []float64{1, 2}) {
		t.Fatalf("point item group = %+v", s)
	}

	s = mustParse(t, `{"kind":"bars","series":[{"value":7}]}`)
	if !sameStrings(s.Series[0].Titles, []string{""}) || !sameStrings(s.Labels, []string{""}) {
		t.Fatalf("unlabeled point item = %+v", s)
	}

	s = mustParse(t, `{"kind":"line","labels":["a","b","c"],"series":[1,null,3],"marks":[2],"unit":"ms"}`)
	if !sameFloats(s.Series[0].Values, []float64{1, math.NaN(), 3}) || len(s.Marks) != 1 ||
		s.Marks[0].Value != 2 || s.Unit != "ms" {
		t.Fatalf("null series = %+v", s)
	}
}

func TestFlagsAndCoercion(t *testing.T) {
	s := mustParse(t, `{"kind":"bars","title":123,"unit":"ms","caption":"cap","summary":"sum","total":42,
		"frontier":"  LOWER Case ","stacked":"true","last":"false","min":"0","max":"10","ylog":true,"xlog":false,
		"marks":[{"value":"2.5","title":"goal"},3,"4",{"title":"skip"}],
		"series":[{"label":"a","values":[1,2]}]}`)
	if s.Title != "123" || s.Total != "42" || s.Caption != "cap" || s.Summary != "sum" ||
		s.Frontier != "lower case" || !s.Stacked || s.Last || !s.HasMin || s.Min != 0 ||
		!s.HasMax || s.Max != 10 || !s.YLog || s.XLog {
		t.Fatalf("flags = %+v", s)
	}
	if len(s.Marks) != 3 || s.Marks[0].Value != 2.5 || s.Marks[0].Title != "goal" ||
		s.Marks[1].Value != 3 || s.Marks[2].Value != 4 {
		t.Fatalf("marks = %+v", s.Marks)
	}

	s = mustParse(t, `{"kind":"bars","series":[1]}`)
	if !s.Last {
		t.Fatal("Last should default to true")
	}

	s = mustParse(t, `{"kind":"bars","stacked":"TRUE","last":"False","series":[1]}`)
	if !s.Stacked || s.Last {
		t.Fatalf("case-insensitive bools = %+v", s)
	}

	s = mustParse(t, `{"kind":"bars","last":"yes","min":"x","max":"NaN","series":[1]}`)
	if !s.Last || s.HasMin || s.HasMax {
		t.Fatalf("invalid flags ignored = %+v", s)
	}

	s = mustParse(t, `{"kind":"bars","labels":[1,2.5,0.25,null,true],"series":[1,2,3,4,5]}`)
	if !sameStrings(s.Labels, []string{"1", "2.5", "0.25", "", ""}) {
		t.Fatalf("coerced labels = %v", s.Labels)
	}
}

func TestHeatmap(t *testing.T) {
	s := mustParse(t, `{"kind":"heatmap","rows":["r1","r2"],"cols":["c1","c2"],"cells":[[0,2],[4,1]]}`)
	if !sameStrings(s.Rows, []string{"r1", "r2"}) || !sameStrings(s.Cols, []string{"c1", "c2"}) ||
		len(s.Cells) != 2 || !sameFloats(s.Cells[0], []float64{0, 2}) || !sameFloats(s.Cells[1], []float64{4, 1}) {
		t.Fatalf("heatmap = %+v", s)
	}

	s = mustParse(t, `{"kind":"heatmap","rows":["r1"],"labels":["c1"],"cells":[[1],[2,3,4]]}`)
	if !sameStrings(s.Rows, []string{"r1", "1"}) || !sameStrings(s.Cols, []string{"c1", "1", "2"}) ||
		!sameFloats(s.Cells[0], []float64{1, math.NaN(), math.NaN()}) || !sameFloats(s.Cells[1], []float64{2, 3, 4}) {
		t.Fatalf("padded heatmap = %+v", s)
	}

	s = mustParse(t, `{"kind":"heatmap","values":[1,2,3]}`)
	if !sameStrings(s.Rows, []string{"0"}) || !sameStrings(s.Cols, []string{"0", "1", "2"}) ||
		!sameFloats(s.Cells[0], []float64{1, 2, 3}) {
		t.Fatalf("flat heatmap = %+v", s)
	}

	s = mustParse(t, `{"cells":[[1,null],[2,3]]}`)
	if s.Kind != "heatmap" || !sameFloats(s.Cells[0], []float64{1, math.NaN()}) {
		t.Fatalf("inferred heatmap = %+v", s)
	}

	s = mustParse(t, `{"kind":"heatmap","cols":["only"],"cells":[[1,2]]}`)
	if !sameStrings(s.Cols, []string{"only", "1"}) {
		t.Fatalf("cols padded = %v", s.Cols)
	}

	row := func(n int) string {
		return "[" + strings.TrimSuffix(strings.Repeat("1,", n), ",") + "]"
	}
	rows := func(n int) string {
		return "[" + strings.TrimSuffix(strings.Repeat(row(1)+",", n), ",") + "]"
	}
	mustParse(t, `{"kind":"heatmap","cells":`+rows(100)+`}`)
	mustParse(t, `{"kind":"heatmap","cells":[`+row(100)+`]}`)
	mustFail(t, `{"kind":"heatmap","cells":`+rows(101)+`}`)
	mustFail(t, `{"kind":"heatmap","cells":[`+row(101)+`]}`)

	for _, src := range []string{
		`{"kind":"heatmap"}`,
		`{"kind":"heatmap","cells":[]}`,
		`{"kind":"heatmap","cells":"x"}`,
		`{"kind":"heatmap","cells":[["a"]]}`,
		`{"kind":"heatmap","cells":[[null]]}`,
	} {
		mustFail(t, src)
	}
}

func TestScatter(t *testing.T) {
	s := mustParse(t, `{"kind":"scatter","points":[{"id":"a","label":"A","group":"g1","token":"t1","x":1,"y":2},{"x":"3","y":"4"}]}`)
	if len(s.Points) != 2 {
		t.Fatalf("points = %+v", s.Points)
	}
	if p := s.Points[0]; p.ID != "a" || p.Label != "A" || p.Group != "g1" || p.Token != "t1" || p.X != 1 || p.Y != 2 {
		t.Fatalf("point 0 = %+v", p)
	}
	if p := s.Points[1]; p.ID != "" || p.Label != "" || p.Group != "" || p.Token != "" || p.X != 3 || p.Y != 4 {
		t.Fatalf("point 1 = %+v", p)
	}

	s = mustParse(t, `{"kind":"scatter","points":[
		{"label":"G","token":"T","points":[{"id":"a","x":1,"y":2},{"id":"b","x":3,"y":4,"group":"inner","token":"inner-t"}]},
		{"label":"H","points":[{"x":5,"y":6}]},
		{"points":[{"x":7,"y":8,"group":"ig","token":"it"}]}]}`)
	if len(s.Points) != 4 {
		t.Fatalf("grouped points = %+v", s.Points)
	}
	if s.Points[0].Group != "G" || s.Points[0].Token != "T" ||
		s.Points[1].Group != "G" || s.Points[1].Token != "T" ||
		s.Points[2].Group != "H" || s.Points[3].Group != "ig" || s.Points[3].Token != "it" {
		t.Fatalf("groups = %+v", s.Points)
	}

	s = mustParse(t, `{"kind":"scatter","points":[{"points":[],"x":1,"y":2}]}`)
	if len(s.Points) != 1 || s.Points[0].X != 1 {
		t.Fatalf("empty nested points = %+v", s.Points)
	}

	s = mustParse(t, `{"kind":"scatter","series":[{"x":1,"y":2}]}`)
	if len(s.Points) != 1 {
		t.Fatalf("series fallback = %+v", s.Points)
	}

	s = mustParse(t, `{"points":[{"x":1,"y":2}]}`)
	if s.Kind != "scatter" {
		t.Fatalf("inferred scatter = %+v", s)
	}

	s = mustParse(t, `{"kind":"scatter","points":[{"x":1,"y":2},{"x":"bad","y":3},{"y":4},{"x":5,"y":6}]}`)
	if len(s.Points) != 2 || s.Points[0].X != 1 || s.Points[1].X != 5 {
		t.Fatalf("invalid points skipped = %+v", s.Points)
	}

	for _, src := range []string{
		`{"kind":"scatter"}`,
		`{"kind":"scatter","points":[]}`,
		`{"kind":"scatter","points":"x"}`,
		`{"kind":"scatter","points":[{"x":1}]}`,
		`{"kind":"scatter","points":[{"x":"a","y":1}]}`,
	} {
		mustFail(t, src)
	}

	pt := `{"x":1,"y":2}`
	okPoints := `{"kind":"scatter","points":[` + strings.TrimSuffix(strings.Repeat(pt+",", 5000), ",") + `]}`
	tooMany := `{"kind":"scatter","points":[` + strings.TrimSuffix(strings.Repeat(pt+",", 5001), ",") + `]}`
	mustParse(t, okPoints)
	mustFail(t, tooMany)

	s = mustParse(t, `{"kind":"scatter","xLog":true,"yLog":true,"points":[{"x":1,"y":1},{"x":10,"y":100},{"x":0,"y":5},{"x":5,"y":0}]}`)
	pts := ScatterPoints(s)
	if !s.XLog || !s.YLog || len(pts) != 2 || pts[0].X != 1 || pts[1].Y != 100 {
		t.Fatalf("log scatter points = %+v", pts)
	}

	s = mustParse(t, `{"kind":"scatter","xLog":true,"points":[{"x":0,"y":5},{"x":-1,"y":2},{"x":2,"y":-3}]}`)
	if pts = ScatterPoints(s); len(pts) != 1 || pts[0].X != 2 || pts[0].Y != -3 {
		t.Fatalf("xLog only points = %+v", pts)
	}

	manual := &Spec{Points: []Point{{X: math.NaN(), Y: 1}, {X: 1, Y: math.Inf(1)}, {X: 2, Y: 3}}}
	if pts = ScatterPoints(manual); len(pts) != 1 || pts[0].X != 2 {
		t.Fatalf("non-finite points = %+v", pts)
	}
}

func TestLogValidation(t *testing.T) {
	valid := []string{
		`{"kind":"line","labels":["a","b","c","d"],"series":[1,10,100,1000],"yLog":true}`,
		`{"kind":"bars","labels":["a","b","c"],"series":[10,0,-1],"yLog":true,"min":1,"max":100}`,
		`{"kind":"line","series":[1,10],"ylog":true}`,
		`{"kind":"area","series":[1,10],"yLog":true}`,
		`{"kind":"spark","series":[1,10],"yLog":true}`,
		`{"kind":"line","series":[0],"marks":[10],"yLog":true}`,
		`{"kind":"line","series":[5],"min":5,"yLog":true}`,
		`{"kind":"line","series":[5],"max":5,"yLog":true}`,
		`{"kind":"scatter","xLog":true,"yLog":true,"points":[{"x":1,"y":1},{"x":10,"y":100}]}`,
		`{"kind":"scatter","xLog":true,"points":[{"x":1,"y":-2}]}`,
		`{"kind":"scatter","yLog":true,"points":[{"x":-1,"y":2}]}`,
		`{"kind":"scatter","min":5,"max":1,"points":[{"x":1,"y":2}]}`,
		`{"kind":"bars","min":5,"max":1,"series":[1]}`,
	}
	for _, src := range valid {
		s := mustParse(t, src)
		if strings.Contains(src, `"yLog":true`) && !s.YLog {
			t.Fatalf("YLog not set: %s", src)
		}
	}

	invalid := []string{
		`{"kind":"line","yLog":true,"series":[0,-1]}`,
		`{"kind":"line","xLog":true,"series":[1,10]}`,
		`{"kind":"bars","xLog":true,"series":[1,10]}`,
		`{"kind":"area","xLog":true,"series":[1,10]}`,
		`{"kind":"spark","xLog":true,"series":[1,10]}`,
		`{"kind":"donut","yLog":true,"series":[{"label":"a","value":1}]}`,
		`{"kind":"heatmap","yLog":true,"cells":[[1]]}`,
		`{"kind":"scatter","yLog":true,"points":[{"x":1,"y":0}]}`,
		`{"kind":"scatter","xLog":true,"points":[{"x":0,"y":1}]}`,
		`{"kind":"scatter","xLog":true,"min":5,"max":1,"points":[{"x":1,"y":1}]}`,
		`{"kind":"scatter","yLog":true,"min":5,"max":5,"points":[{"x":1,"y":5}]}`,
		`{"kind":"line","yLog":true,"series":[5],"min":5,"max":5}`,
		`{"kind":"line","yLog":true,"series":[5],"min":10,"max":1}`,
	}
	for _, src := range invalid {
		mustFail(t, src)
	}
}

func TestFailClosed(t *testing.T) {
	for _, src := range []string{
		"", "   ", "{not json", "[]", "[1]", "123", "true", `"str"`, "null",
		"hello",
		`{"kind":"radar","series":[1]}`,
		`{"kind":"BarChart","series":[1]}`,
		`{"kind":5,"series":[1]}`,
		`{"kind":"bars"}`,
		`{"kind":"line"}`,
		`{"kind":"area"}`,
		`{"kind":"spark"}`,
		`{"kind":"donut"}`,
		`{"kind":"bars","series":[]}`,
		`{"kind":"bars","series":{}}`,
		`{"kind":"bars","series":[{}]}`,
		`{"kind":"bars","series":"x"}`,
		`{"kind":"bars","series":[true]}`,
		`{"kind":"bars","series":[null]}`,
		`{"kind":"bars","series":[{"label":"a","values":[]}]}`,
		`{"kind":"bars","series":[{"label":"a","values":[null]}]}`,
	} {
		mustFail(t, src)
	}
}

func TestYAMLSubset(t *testing.T) {
	s := mustParse(t, `kind: bars
title: YAML chart
labels: [Jan, Feb]
series:
  - label: API
    values: [10, 20]
`)
	if s.Kind != "bars" || s.Title != "YAML chart" || !sameStrings(s.Labels, []string{"Jan", "Feb"}) ||
		len(s.Series) != 1 || s.Series[0].Label != "API" || !sameFloats(s.Series[0].Values, []float64{10, 20}) {
		t.Fatalf("yaml chart = %+v", s)
	}

	s = mustParse(t, "---\r\n# leading comment\r\nkind: line   # trailing\r\ntitle: \"Line # chart: \\\"one\\\"\" # comment\r\ncaption: 'single quoted'\r\nlabels:\r\n  - \"A:1\"\r\n  - B #2\r\nseries: [1, 2]\r\n...\r\n")
	if s.Kind != "line" || s.Title != `Line # chart: "one"` || s.Caption != "single quoted" ||
		!sameStrings(s.Labels, []string{"A:1", "B"}) || !sameFloats(s.Series[0].Values, []float64{1, 2}) {
		t.Fatalf("yaml comments/quotes/crlf = %+v", s)
	}

	s = mustParse(t, "kind: bars\nlabels:\n\t- A\n\t- B\nseries: [1, 2]\n")
	if !sameStrings(s.Labels, []string{"A", "B"}) {
		t.Fatalf("tab indent = %+v", s)
	}

	s = mustParse(t, `kind: line
labels: [a, b]
series: [{label: API, values: [10, 20]}, {label: Web, data: [30, 40]}]
marks: [{value: 25, title: "goal"}, 30]
`)
	if len(s.Series) != 2 || s.Series[0].Label != "API" || s.Series[1].Label != "Web" ||
		!sameFloats(s.Series[1].Values, []float64{30, 40}) || len(s.Marks) != 2 ||
		s.Marks[0].Value != 25 || s.Marks[0].Title != "goal" || s.Marks[1].Value != 30 {
		t.Fatalf("yaml flow = %+v", s)
	}

	s = mustParse(t, "kind: bars\nseries: [{\"label\": \"a: b\", values: [1]}]\n")
	if len(s.Series) != 1 || s.Series[0].Label != "a: b" {
		t.Fatalf("yaml quoted flow key = %+v", s)
	}

	s = mustParse(t, "kind: bars\ntitle: \"a: b # c\"\nseries: [1]\n")
	if s.Title != "a: b # c" {
		t.Fatalf("yaml quoted colon = %q", s.Title)
	}

	s = mustParse(t, "kind: bars\nstacked: True\nmin: 0\nmax: 10\nlabels: [1, 2.5, null, true]\nseries: [1, null, 3]\nlast: false\n")
	if !s.Stacked || !s.HasMin || s.Min != 0 || !s.HasMax || s.Max != 10 || s.Last ||
		!sameStrings(s.Labels, []string{"1", "2.5", "", ""}) || !sameFloats(s.Series[0].Values, []float64{1, math.NaN(), 3}) {
		t.Fatalf("yaml scalars = %+v", s)
	}

	s = mustParse(t, "kind: bars\nseries: {label: API, values: [1, 2]}\n")
	if len(s.Series) != 1 || s.Series[0].Label != "API" || !sameFloats(s.Series[0].Values, []float64{1, 2}) {
		t.Fatalf("yaml flow series map = %+v", s)
	}

	s = mustParse(t, `kind: line
series:
  - label: A
    values:
      - 1
      - 2
  - label: B
    values: [3, 4]
`)
	if len(s.Series) != 2 || s.Series[0].Label != "A" || !sameFloats(s.Series[0].Values, []float64{1, 2}) ||
		!sameFloats(s.Series[1].Values, []float64{3, 4}) {
		t.Fatalf("yaml nested values = %+v", s)
	}

	s = mustParse(t, "kind: bars\nlabels:\n  -\n  - B\nseries: [1, 2]\n")
	if !sameStrings(s.Labels, []string{"", "B"}) {
		t.Fatalf("yaml empty list item = %v", s.Labels)
	}

	s = mustParse(t, "kind: bars\ntitle: ~\nseries: [\"10\", \"20\"]\n")
	if s.Title != "" || !sameFloats(s.Series[0].Values, []float64{10, 20}) {
		t.Fatalf("yaml null and quoted numbers = %+v", s)
	}

	for _, src := range []string{
		"kind: bars\n  title: x\nseries: [1]\n",
		"kind: bars\nlabels: [a, b\nseries: [1]\n",
		"kind: bars\nseries: [1]\ntitle: a\tb\n",
		"- a\n- b\n",
		"kind: bars\nseries: [1]\n  bad\n",
	} {
		mustFail(t, src)
	}
}

func TestPortedRenderCases(t *testing.T) {
	for _, src := range []string{
		`{"kind":"bars","title":"Bars","labels":["A","B"],"series":[1,3]}`,
		`{"kind":"line","title":"Line","labels":["A","B","C"],"series":[1,4,2]}`,
		`{"kind":"area","title":"Area","labels":["A","B"],"series":[2,5]}`,
		`{"kind":"donut","title":"Donut","series":[{"label":"a","value":2},{"label":"b","value":3}]}`,
		`{"kind":"spark","title":"Spark","series":[1,2,3]}`,
		`{"kind":"heatmap","title":"Heat","rows":["r1","r2"],"cells":[[0,2],[4,1]]}`,
		`{"kind":"scatter","title":"Scatter","points":[{"id":"a","x":1,"y":2},{"id":"b","x":3,"y":4}]}`,
		`{"kind":"line","labels":["a","b","c"],"series":[1,null,3],"marks":[2],"unit":"ms"}`,
		`{"kind":"bars","labels":["a","b"],"stacked":true,"series":[{"label":"api","values":[1,2]},{"label":"web","values":[3,4]}]}`,
		`{"kind":"pie","series":[{"label":"a","value":1},{"label":"b","value":2}]}`,
		`{"kind":"sparkline","series":[0,2,1]}`,
		`{"kind":"bars","title":"Latency","labels":["Jan","Feb"],"unit":"ms","series":[{"label":"API","values":[10,20]}]}`,
	} {
		mustParse(t, src)
	}
}

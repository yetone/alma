// Package mdchart parses compact JSON/YAML chart descriptions into a Spec.
package mdchart

import (
	"math"
	"strconv"
	"strings"
)

type Series struct {
	Label  string
	Values []float64
	Titles []string
	Token  string
}

type Mark struct {
	Value float64
	Title string
}

type Point struct {
	ID, Label, Group, Token string
	X, Y                    float64
}

type Spec struct {
	Kind, Title, Unit, Caption, Summary, Total, Frontier string
	Pie                                                  bool
	Labels                                               []string
	Series                                               []Series
	Marks                                                []Mark
	Min, Max                                             float64
	HasMin, HasMax, Stacked, YLog, XLog, Last            bool
	Rows, Cols                                           []string
	Cells                                                [][]float64
	Points                                               []Point
}

// Parse decodes a chart spec from JSON or the YAML subset and validates it.
func Parse(src string) (*Spec, bool) {
	v, ok := decode(src)
	if !ok {
		return nil, false
	}
	root, ok := v.(map[string]any)
	if !ok {
		return nil, false
	}
	s := &Spec{
		Last:     true,
		Title:    str(root["title"]),
		Unit:     str(root["unit"]),
		Caption:  str(root["caption"]),
		Summary:  str(root["summary"]),
		Total:    str(root["total"]),
		Frontier: strings.ToLower(strings.TrimSpace(str(root["frontier"]))),
		Labels:   stringList(root["labels"]),
		Marks:    parseMarks(root["marks"]),
		Stacked:  boolean(root["stacked"]),
		YLog:     boolean(root["yLog"]) || boolean(root["ylog"]),
		XLog:     boolean(root["xLog"]) || boolean(root["xlog"]),
	}
	s.Min, s.HasMin = num(root["min"])
	s.Max, s.HasMax = num(root["max"])
	if b, ok := booleanOK(root["last"]); ok {
		s.Last = b
	}
	rawKind := strings.ToLower(strings.TrimSpace(str(root["kind"])))
	switch rawKind {
	case "", "bar", "bars":
		s.Kind = "bars"
	case "line", "area", "spark", "heatmap", "scatter":
		s.Kind = rawKind
	case "sparkline":
		s.Kind = "spark"
	case "donut", "pie":
		s.Kind, s.Pie = "donut", rawKind == "pie"
	default:
		return nil, false
	}
	if rawKind == "" {
		switch {
		case root["points"] != nil:
			s.Kind = "scatter"
		case root["cells"] != nil:
			s.Kind = "heatmap"
		}
	}
	switch s.Kind {
	case "bars", "line", "area", "spark", "donut":
		series, ok := parseSeries(root, s.Labels)
		if !ok {
			return nil, false
		}
		s.Series = series
		n := 0
		for _, se := range series {
			n = max(n, len(se.Values))
		}
		if len(s.Labels) == 0 && len(series) == 1 && len(series[0].Titles) > 0 {
			s.Labels = append([]string(nil), series[0].Titles...)
		}
		s.Labels = padNames(s.Labels, n)
	case "heatmap":
		rows, cols, cells, ok := parseHeatmap(root, s.Labels)
		if !ok {
			return nil, false
		}
		s.Rows, s.Cols, s.Cells = rows, cols, cells
	case "scatter":
		points, ok := parseScatter(root)
		if !ok {
			return nil, false
		}
		s.Points = points
	}
	if !logSupported(s) {
		return nil, false
	}
	return s, true
}

// ScatterPoints returns the points usable by log axes (positive and finite).
func ScatterPoints(spec *Spec) []Point {
	out := make([]Point, 0, len(spec.Points))
	for _, pt := range spec.Points {
		if spec.XLog && pt.X <= 0 || spec.YLog && pt.Y <= 0 || !finite(pt.X) || !finite(pt.Y) {
			continue
		}
		out = append(out, pt)
	}
	return out
}

func parseSeries(root map[string]any, labels []string) ([]Series, bool) {
	raw := first(root, "series", "values", "data")
	if raw == nil {
		return nil, false
	}
	if m, ok := raw.(map[string]any); ok {
		if vals := numberList(m["values"]); len(vals) > 0 {
			return []Series{{Label: str(m["label"]), Values: vals, Token: str(m["token"])}}, true
		}
		if n, ok := num(m["value"]); ok {
			return []Series{{Values: []float64{n}, Titles: []string{str(m["label"])}, Token: str(m["token"])}}, true
		}
		return nil, false
	}
	items, ok := raw.([]any)
	if !ok || len(items) == 0 {
		return nil, false
	}
	if m, ok := items[0].(map[string]any); ok {
		if _, multi := m["values"]; multi || m["data"] != nil {
			var out []Series
			for _, it := range items {
				mm, ok := it.(map[string]any)
				if !ok {
					continue
				}
				vals := numberList(mm["values"])
				if vals == nil {
					vals = numberList(mm["data"])
				}
				if len(vals) > 0 {
					out = append(out, Series{
						Label: str(mm["label"]), Values: vals,
						Titles: stringList(mm["titles"]), Token: str(mm["token"]),
					})
				}
			}
			return out, len(out) > 0
		}
		var se Series
		for i, it := range items {
			mm, ok := it.(map[string]any)
			if !ok {
				continue
			}
			v, ok := num(mm["value"])
			if !ok {
				continue
			}
			se.Values = append(se.Values, v)
			lab := str(mm["label"])
			if lab == "" && i < len(labels) {
				lab = labels[i]
			}
			se.Titles = append(se.Titles, lab)
			if se.Label == "" {
				se.Label, se.Token = str(mm["series"]), str(mm["token"])
			}
		}
		if len(se.Values) == 0 {
			return nil, false
		}
		return []Series{se}, true
	}
	vals := numberList(raw)
	if len(vals) == 0 {
		return nil, false
	}
	return []Series{{Values: vals}}, true
}

func parseMarks(v any) []Mark {
	var out []Mark
	for _, it := range slice(v) {
		if m, ok := it.(map[string]any); ok {
			if n, ok := num(m["value"]); ok {
				out = append(out, Mark{Value: n, Title: str(m["title"])})
			}
		} else if n, ok := num(it); ok {
			out = append(out, Mark{Value: n})
		}
	}
	return out
}

func parseHeatmap(root map[string]any, labels []string) ([]string, []string, [][]float64, bool) {
	raw := first(root, "cells", "values")
	var cells [][]float64
	for _, r := range slice(raw) {
		if vals := numberList(r); len(vals) > 0 {
			cells = append(cells, vals)
		}
	}
	if len(cells) == 0 {
		if vals := numberList(raw); len(vals) > 0 {
			cells = [][]float64{vals}
		}
	}
	if len(cells) == 0 || len(cells) > 100 {
		return nil, nil, nil, false
	}
	maxCols := 0
	for _, row := range cells {
		if len(row) > 100 {
			return nil, nil, nil, false
		}
		maxCols = max(maxCols, len(row))
	}
	rows := padNames(stringList(root["rows"]), len(cells))
	cols := stringList(root["cols"])
	if len(cols) == 0 {
		cols = append([]string(nil), labels...)
	}
	cols = padNames(cols, maxCols)
	for i, row := range cells {
		for range maxCols - len(row) {
			row = append(row, math.NaN())
		}
		cells[i] = row
	}
	return rows, cols, cells, true
}

func parseScatter(root map[string]any) ([]Point, bool) {
	var out []Point
	add := func(v any, group, token string) {
		m, ok := v.(map[string]any)
		if !ok {
			return
		}
		x, okx := num(m["x"])
		y, oky := num(m["y"])
		if !okx || !oky {
			return
		}
		if group == "" {
			group = str(m["group"])
		}
		if token == "" {
			token = str(m["token"])
		}
		out = append(out, Point{ID: str(m["id"]), Label: str(m["label"]), Group: group, Token: token, X: x, Y: y})
	}
	for _, it := range slice(first(root, "points", "series")) {
		if m, ok := it.(map[string]any); ok {
			if pts := slice(m["points"]); len(pts) > 0 {
				for _, pt := range pts {
					add(pt, str(m["label"]), str(m["token"]))
				}
				continue
			}
		}
		add(it, "", "")
	}
	if len(out) == 0 || len(out) > 5000 {
		return nil, false
	}
	return out, true
}

func logSupported(s *Spec) bool {
	if !s.YLog && !s.XLog {
		return true
	}
	switch s.Kind {
	case "bars", "line", "area", "spark":
		if s.XLog {
			return false
		}
		var values []float64
		for _, se := range s.Series {
			values = append(values, se.Values...)
		}
		_, _, ok := s.YRange(values, s.Marks, true)
		return ok
	case "scatter":
		points := ScatterPoints(s)
		if len(points) == 0 {
			return false
		}
		xs, ys := make([]float64, 0, len(points)), make([]float64, 0, len(points))
		for _, pt := range points {
			xs, ys = append(xs, pt.X), append(ys, pt.Y)
		}
		if s.XLog {
			lo, hi := extent(xs...)
			if _, _, ok := LogRange(lo, hi, false, false); !ok {
				return false
			}
		}
		_, _, ok := s.YRange(ys, nil, false)
		return ok
	default:
		return false
	}
}

// YRange resolves the data extent, marks and explicit bounds. Log axes
// ignore nonpositive values; includeZero anchors linear bars at zero.
// Parsing and painting share this rule so accepted charts stay drawable.
func (s *Spec) YRange(values []float64, marks []Mark, includeZero bool) (lo, hi float64, ok bool) {
	all := append([]float64(nil), values...)
	for _, m := range marks {
		all = append(all, m.Value)
	}
	if s.YLog {
		var pos []float64
		for _, v := range all {
			if v > 0 && finite(v) {
				pos = append(pos, v)
			}
		}
		if len(pos) > 0 {
			lo, hi = extent(pos...)
		}
		hasMin, hasMax := s.HasMin && s.Min > 0, s.HasMax && s.Max > 0
		if hasMin {
			lo = s.Min
		}
		if hasMax {
			hi = s.Max
		}
		return LogRange(lo, hi, hasMin, hasMax)
	}
	lo, hi = extent(all...)
	if includeZero && !s.HasMin && lo > 0 {
		lo = 0
	}
	if includeZero && !s.HasMax && hi < 0 {
		hi = 0
	}
	if s.HasMin {
		lo = s.Min
	}
	if s.HasMax {
		hi = s.Max
	}
	if hi < lo {
		return 0, 0, false
	}
	if lo == hi {
		switch {
		case !includeZero:
			lo, hi = lo-1, hi+1
		case lo == 0:
			hi = 1
		case lo > 0:
			lo = 0
		default:
			hi = 0
		}
	}
	return lo, hi, true
}

func extent(values ...float64) (lo, hi float64) {
	if len(values) == 0 {
		return 0, 1
	}
	lo, hi = math.Inf(1), math.Inf(-1)
	for _, v := range values {
		if !math.IsNaN(v) {
			lo, hi = min(lo, v), max(hi, v)
		}
	}
	if lo > hi {
		return 0, 1
	}
	return lo, hi
}

// LogRange expands a single positive value to a decade, unless both
// bounds were fixed. Nonpositive or inverted extents fail closed.
func LogRange(lo, hi float64, hasMin, hasMax bool) (float64, float64, bool) {
	if !(lo > 0) || !(hi > 0) {
		if lo > 0 {
			hi = lo * 10
		} else if hi > 0 {
			lo = hi / 10
		} else {
			return 0, 0, false
		}
	}
	if lo == hi {
		if hasMin && hasMax {
			return 0, 0, false
		}
		p := math.Pow(10, math.Floor(math.Log10(lo)))
		if p >= lo {
			p /= 10
		}
		if p <= 0 {
			p = 1
		}
		lo, hi = p, p*10
	}
	return lo, hi, hi >= lo
}

func first(m map[string]any, keys ...string) any {
	for _, k := range keys {
		if v := m[k]; v != nil {
			return v
		}
	}
	return nil
}

func padNames(names []string, n int) []string {
	for len(names) < n {
		names = append(names, strconv.Itoa(len(names)))
	}
	return names
}

func slice(v any) []any {
	s, _ := v.([]any)
	return s
}

func str(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case float64:
		return formatFloat(x)
	case int:
		return strconv.Itoa(x)
	}
	return ""
}

func formatFloat(v float64) string {
	if v == 0 {
		return "0"
	}
	if v > -1e12 && v < 1e12 && v == float64(int64(v)) {
		return strconv.FormatInt(int64(v), 10)
	}
	s := strings.TrimRight(strings.TrimRight(strconv.FormatFloat(v, 'f', 2, 64), "0"), ".")
	if s == "-0" {
		return "0"
	}
	return s
}

func num(v any) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, finite(x)
	case int:
		return float64(x), true
	case string:
		n, err := strconv.ParseFloat(strings.TrimSpace(x), 64)
		return n, err == nil && finite(n)
	}
	return 0, false
}

func finite(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0)
}

func boolean(v any) bool {
	b, _ := booleanOK(v)
	return b
}

func booleanOK(v any) (bool, bool) {
	switch x := v.(type) {
	case bool:
		return x, true
	case string:
		if b := strings.EqualFold(x, "true"); b || strings.EqualFold(x, "false") {
			return b, true
		}
	}
	return false, false
}

func stringList(v any) []string {
	items := slice(v)
	out := make([]string, 0, len(items))
	for _, it := range items {
		out = append(out, str(it))
	}
	return out
}

func numberList(v any) []float64 {
	items := slice(v)
	if len(items) == 0 {
		return nil
	}
	out := make([]float64, len(items))
	anyNum := false
	for i, it := range items {
		n, ok := num(it)
		if !ok {
			n = math.NaN()
		}
		out[i], anyNum = n, anyNum || ok
	}
	if !anyNum {
		return nil
	}
	return out
}

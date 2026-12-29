package board

import (
	"time"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

// 只合并本次传来的计划字段。改象限不影响日期、估时和标签。
func cardPlan(in, previous *jsonx.Object) (*jsonx.Object, error) {
	if !in.Has("plan") {
		return previous, nil
	}
	patch, ok := jsonx.AsObject(in.Val("plan"))
	if !ok {
		return nil, bad("invalid card plan")
	}
	out := jsonx.NewRecord(6)
	if previous != nil {
		out = previous.Clone()
	}
	for _, key := range patch.Keys() {
		v := patch.Val(key)
		switch key {
		case "important", "urgent":
			_, ok = v.(bool)
		case "minutes":
			n, number := v.(float64)
			ok = number && n >= 0 && n <= 525600 && n == float64(int(n))
		case "date", "project", "tags":
			s, text := v.(string)
			ok = text && len16(s) <= 500
			if key == "date" && ok && s != "" {
				_, err := time.Parse(time.DateOnly, s)
				ok = err == nil
			}
		default:
			continue
		}
		if !ok {
			return nil, bad("invalid card plan")
		}
		out.Set(key, v)
	}
	return out, nil
}

func (c *Card) putPlan(o *jsonx.Object) {
	if c.Manual {
		o.Set("manual", true)
	}
	if c.Plan != nil {
		o.Set("plan", c.Plan)
	}
}

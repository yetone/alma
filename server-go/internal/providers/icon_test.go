package providers

import (
	"testing"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

func TestIconOf(t *testing.T) {
	row := func(kv ...any) *jsonx.Object {
		o := jsonx.NewObject()
		for i := 0; i < len(kv); i += 2 {
			o.Set(kv[i].(string), kv[i+1])
		}
		return o
	}
	for _, c := range []struct {
		row  *jsonx.Object
		want any
	}{
		{row("id", "x", "icon", "deepseek", "baseURL", "http://127.0.0.1:3425/v1"), "deepseek"},
		{row("id", "magpie", "icon", nil), "magpie"},
		{row("id", "muq", "type", "openai", "icon", nil, "baseURL", "http://127.0.0.1:3425/v1"), "magpie"},
		{row("id", "muq", "baseURL", "http://localhost:3425"), "magpie"},
		{row("id", "trustedrouter", "type", "custom", "icon", nil, "baseURL", "https://api.trustedrouter.com/v1"), "trustedrouter"},
		{row("id", "trustedrouter", "icon", "deepseek"), "deepseek"},
		{row("id", "o", "baseURL", "https://api.openai.com/v1"), nil},
		{row("id", "o", "baseURL", "http://127.0.0.1:34250/v1"), nil},
		{row("id", "o", "baseURL", "http://10.0.0.2:3425/v1"), nil},
	} {
		if got := IconOf(c.row); got != c.want {
			t.Errorf("%v: %v, want %v", c.row, got, c.want)
		}
	}
}

package providers

import (
	"net/url"
	"strings"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

// IconOf is providerIconOf (electron/provider-icon.ts): the icon the user
// picked; otherwise Magpie's mark for the Magpie preset and for any
// provider, of any type, whose base URL is Magpie's local gateway; or the
// TrustedRouter preset's own.
func IconOf(row *jsonx.Object) any {
	if v := row.Val("icon"); jsonx.Truthy(v) {
		return v
	}
	base, _ := row.Val("baseURL").(string)
	if row.Val("id") == "magpie" || AtMagpieGateway(base) {
		return "magpie"
	}
	if row.Val("id") == "trustedrouter" {
		return "trustedrouter"
	}
	return nil
}

// AtMagpieGateway says u is Magpie's local gateway on this computer.
func AtMagpieGateway(u string) bool {
	x, err := url.Parse(strings.TrimSpace(u))
	if err != nil || x.Port() != "3425" {
		return false
	}
	switch x.Hostname() {
	case "127.0.0.1", "localhost", "::1":
		return true
	}
	return false
}

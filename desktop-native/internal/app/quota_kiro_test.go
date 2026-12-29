package app

import (
	"testing"

	"github.com/yetone/alma/desktop-native/internal/api"
)

// A spent Kiro month is not a spent account: the foot shows the pool of
// credits with the most left.
func TestQuotaKiroShowsThePoolWithTheMostLeft(t *testing.T) {
	q := &api.QuotaAccount{Provider: "kiro", Windows: []api.GatewayQuotaWindow{
		{Name: "Monthly", Used: 100},
		{Name: "Expires 33d", Group: "Kiro holiday credits", Used: 80},
		{Name: "Expires 358d", Group: "Trial credits", Used: 99.9},
	}}
	if text, low := quotaFigure(q); text != "20%" || low {
		t.Errorf("figure %q, low %v", text, low)
	}
}

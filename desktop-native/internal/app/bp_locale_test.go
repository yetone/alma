package app

import (
	"encoding/json"
	"testing"
)

func TestBrowserLanguageOverride(t *testing.T) {
	for tag, want := range map[string]string{"zh": "zh-CN,zh", "zh-TW": "zh-TW,zh", "en": "en-US,en", "ja": "ja"} {
		t.Run(tag, func(t *testing.T) {
			err := bpSetPageLanguage(func(method string, params json.RawMessage) (json.RawMessage, error) {
				var p map[string]string
				if err := json.Unmarshal(params, &p); err != nil {
					return nil, err
				}
				if ua, ok := p["userAgent"]; method != "Emulation.setUserAgentOverride" || p["acceptLanguage"] != want || !ok || ua != "" {
					t.Fatalf("unexpected command %s %s", method, params)
				}
				return nil, nil
			}, fxChromiumLocale(tag))
			if err != nil {
				t.Fatal(err)
			}
		})
	}
}

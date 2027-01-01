package app

import (
	"reflect"
	"testing"
)

func TestFrQsGuess(t *testing.T) {
	for key, want := range map[string]string{
		"sk-ant-api03-abc":                       "anthropic",
		"sk-or-v1-abc":                           "openrouter",
		"sk-tr-v1-abc":                           "trustedrouter",
		"AIzaSyA-abc":                            "gemini",
		"sk-proj-Abc":                            "openai",
		"sk-0123456789abcdef0123456789abcdef":    "deepseek",
		"sk-0123456789abcdef0123456789abcdefXYZ": "openai",
		"  sk-ant-x  ":                           "anthropic",
		"hello":                                  "",
		"":                                       "",
	} {
		if got := frQsGuess(key); got != want {
			t.Errorf("frQsGuess(%q) = %q, want %q", key, got, want)
		}
	}
}

func TestFrQsPickModels(t *testing.T) {
	got := frQsPickModels("openai", []string{
		"text-embedding-3-small", "gpt-4o", "dall-e-3", "gpt-5", "gpt-5.1", "babbage-002", "gpt-4o-mini-tts", "o3",
	})
	want := []string{"gpt-5.1", "gpt-5", "gpt-4o", "o3", "babbage-002"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("openai: got %v, want %v", got, want)
	}
	// Unknown providers keep their own order, capped.
	got = frQsPickModels("ollama", []string{"a", "b", "a", "c", "d", "e", "f", "g", "nomic-embed-text"})
	if want := []string{"a", "b", "c", "d", "e", "f"}; !reflect.DeepEqual(got, want) {
		t.Errorf("ollama: got %v, want %v", got, want)
	}
	if got := frQsPickModels("deepseek", nil); len(got) != 0 {
		t.Errorf("empty: got %v", got)
	}
}

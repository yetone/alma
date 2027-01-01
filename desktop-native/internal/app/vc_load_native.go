//go:build !js

package app

import (
	"context"
	"os"

	"github.com/egoist/mygo/audio"

	"github.com/yetone/alma/desktop-native/internal/api"
)

func vcLoad(a *App, ctx context.Context, v api.Voice) (*audio.Player, bool, error) {
	path, err := vcFetch(a, ctx, v)
	if err != nil {
		return nil, false, err
	}
	pl, err := vcOpen(path)
	if err != nil {
		os.Remove(path) // a bad download is fetched again next time
		return nil, true, err
	}
	return pl, false, nil
}

//go:build !darwin

package chatpic

import "context"

func extractWithPlatform(context.Context, string, int) ([]byte, error) {
	return nil, errNoVideoExtractor
}

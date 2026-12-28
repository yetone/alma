//go:build !windows

package activityrec

import "context"

type winOcrRunner struct{}

func winOcrSupported() bool { return false }

func newWinOcrRunner(func(string, ...any)) *winOcrRunner { return nil }

func (*winOcrRunner) Init(context.Context, string) (winOCRLangSelection, error) {
	return winOCRLangSelection{}, errWinOCRUnavailable
}

func (*winOcrRunner) Recognize(context.Context, *bitmap, string, string) (string, error) {
	return "", errWinOCRUnavailable
}

func (*winOcrRunner) closeAsync() {}

func (*winOcrRunner) wait() {}

func (*winOcrRunner) isDone() bool { return true }

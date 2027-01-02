package app

import "testing"

func enableTouchForTest(t *testing.T) {
	t.Helper()
	old := directTouchLayout.Swap(true)
	t.Cleanup(func() { directTouchLayout.Store(old) })
}

//go:build windows

package activityrec

import "os"

var sigterm os.Signal = os.Kill

func signalName(*os.ProcessState) string { return "" }

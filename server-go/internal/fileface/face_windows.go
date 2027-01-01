package fileface

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"syscall"
	"time"
)

var kinds = set("pdf")

// script draws a PDF's first page with the engine Windows itself has
// (Windows.Data.Pdf, since 8.1). The names come in the environment: a path
// is never part of the script.
const script = `$ErrorActionPreference = 'Stop'
Add-Type -AssemblyName System.Runtime.WindowsRuntime
$null = [Windows.Storage.StorageFile, Windows.Storage, ContentType = WindowsRuntime]
$null = [Windows.Data.Pdf.PdfDocument, Windows.Data.Pdf, ContentType = WindowsRuntime]
$ext = [System.WindowsRuntimeSystemExtensions].GetMethods() | Where-Object { $_.Name -eq 'AsTask' -and $_.GetParameters().Count -eq 1 }
$op = ($ext | Where-Object { $_.GetParameters()[0].ParameterType.Name -eq 'IAsyncOperation` + "`" + `1' })[0]
$act = ($ext | Where-Object { $_.GetParameters()[0].ParameterType.Name -eq 'IAsyncAction' })[0]
function Await($o, $t) { $k = $op.MakeGenericMethod($t).Invoke($null, @($o)); $k.Wait(); $k.Result }
$file = Await ([Windows.Storage.StorageFile]::GetFileFromPathAsync($env:ALMA_FACE_FILE)) ([Windows.Storage.StorageFile])
$doc = Await ([Windows.Data.Pdf.PdfDocument]::LoadFromFileAsync($file)) ([Windows.Data.Pdf.PdfDocument])
$page = $doc.GetPage(0)
$by = [double]$env:ALMA_FACE_SIDE / [Math]::Max($page.Size.Width, $page.Size.Height)
$how = New-Object Windows.Data.Pdf.PdfPageRenderOptions
$how.DestinationWidth = [uint32][Math]::Max(1, [Math]::Round($page.Size.Width * $by))
$how.DestinationHeight = [uint32][Math]::Max(1, [Math]::Round($page.Size.Height * $by))
$mem = New-Object System.IO.MemoryStream
$to = [System.IO.WindowsRuntimeStreamExtensions]::AsRandomAccessStream($mem)
$act.Invoke($null, @($page.RenderToStreamAsync($to, $how))).Wait()
[System.IO.File]::WriteAllBytes($env:ALMA_FACE_OUT, $mem.ToArray())`

func drawFace(ctx context.Context, file, dir string) (string, error) {
	out := filepath.Join(dir, "face.png")
	shell := filepath.Join(os.Getenv("SystemRoot"), "System32", "WindowsPowerShell", "v1.0", "powershell.exe")
	cmd := exec.CommandContext(ctx, shell, "-NoProfile", "-NonInteractive", "-Command", script)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
	cmd.Env = append(os.Environ(), "ALMA_FACE_FILE="+filepath.Clean(file), "ALMA_FACE_OUT="+out, "ALMA_FACE_SIDE="+strconv.Itoa(drawn))
	cmd.WaitDelay = time.Second
	return out, cmd.Run()
}

// away: a OneDrive file that is in the cloud only.
func away(st os.FileInfo) bool {
	d, ok := st.Sys().(*syscall.Win32FileAttributeData)
	const recall = 0x00400000 | 0x00040000 // RECALL_ON_DATA_ACCESS, RECALL_ON_OPEN
	return ok && d.FileAttributes&recall != 0
}

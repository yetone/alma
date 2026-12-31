package app

import (
	_ "embed"
	"sync"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

var (
	//go:embed pix_assets/appicon.png
	pixAppIconPNG []byte
	//go:embed pix_assets/avatar.png
	pixAvatarPNG []byte
	//go:embed pix_assets/tray-color.png
	pixTrayColorPNG []byte
	//go:embed pix_assets/tray-light.png
	pixTrayLightPNG []byte
	//go:embed pix_assets/tray-dark.png
	pixTrayDarkPNG []byte
)

var (
	pixAssetsOnce sync.Once
	pixAppIconImg ui.ImageSource
	pixAvatarBM   *ui.Bitmap
)

func loadPixAssets() {
	pixAssetsOnce.Do(func() {
		pixAppIconImg, _ = ui.DecodeImage(pixAppIconPNG)
		pixAvatarBM, _ = ui.DecodeBitmap(pixAvatarPNG)
	})
}

func pixAppIcon() ui.ImageSource {
	loadPixAssets()
	return pixAppIconImg
}

func pixAvatar() *ui.Bitmap {
	loadPixAssets()
	return pixAvatarBM
}

func pixTrayIcon(goos, style string, dark bool) ([]byte, bool) {
	if goos == "darwin" || goos == "windows" && style == trayIconStyleMonochrome {
		if dark {
			return pixTrayDarkPNG, true
		}
		return pixTrayLightPNG, true
	}
	return pixTrayColorPNG, false
}

func (a *App) brandIcon() ui.ImageSource {
	if a.easytierMode {
		if img := pixAppIcon(); img != nil {
			return img
		}
	}
	return theme.AlmaIcon()
}

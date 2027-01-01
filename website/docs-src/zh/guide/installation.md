---
description: 在 macOS（Apple Silicon 与 Intel）、Windows 和 Linux 上下载安装 Alma，以及通过 TestFlight 安装 iPhone 公测版和 Android 版。
---

# 安装

在你的电脑上安装 Alma。

## 下载

访问 [alma.now](https://alma.now) 下载适合你操作系统的最新版本。

### macOS
- 下载 `.dmg` 文件
- 打开 DMG 并将 Alma 拖到应用程序文件夹
- 首次启动时，右键点击并选择"打开"（仅需一次）

### Windows
- 下载 `.exe` 安装程序
- 运行安装程序并按照提示操作
- 从开始菜单或桌面启动 Alma

### Linux
- 下载 `.AppImage` 或 `.deb` 包
- AppImage：设置为可执行并运行
- DEB：使用 `dpkg -i alma.deb` 安装

### iPhone（公测）

1. 通过 [TestFlight](https://testflight.apple.com/join/rSzrhtBH) 加入公测并安装 Alma
2. 在电脑上打开 Alma 的 **设置 › 远程访问**，显示配对码
3. 用 iPhone 版扫描它

配对后，手机上就有你的对话和 [herdr Agent](/zh/features/herdr)，端到端加密。

### Android

在[下载页](https://alma.now/zh/#download)下载 APK 并安装，用同样的方式配对。详见 [iPhone 和 Android](/zh/guide/mobile)。

### Linux 服务器（无桌面）

想在服务器上运行 Alma，再用手机或浏览器访问，请看 [Alma Server](/zh/guide/server)。

## 首次启动

1. 启动 Alma
2. 进入设置配置你的第一个 AI 服务商
3. 开始聊天！

## 故障排查

### Linux 下 Alma 启动后没有显示窗口

先完全退出 Alma，包括系统托盘中的程序。可以试着用软件渲染启动桌面版，检查问题是否与 GPU 渲染有关。例如，在 AppImage 所在的目录执行以下命令，把文件名换成实际下载的文件名。

```bash
MYGO_GPU=0 ./Alma.AppImage
```

请使用桌面版的可执行文件或 AppImage 测试。终端里的 `alma` 命令可能指向命令行工具。

如果窗口正常显示，可以让应用菜单中的快捷方式也使用软件渲染。将 Alma 的 `.desktop` 文件同名复制到用户应用目录（通常是 `~/.local/share/applications/`）。如果已有用户副本，直接编辑它。

在主区段 `[Desktop Entry]` 的 `Exec=` 后插入 `/usr/bin/env MYGO_GPU=0` 和一个空格，保留原来的程序路径、引号和参数。例如，原来执行 `/opt/alma/alma %U` 的一行应改为

```ini
Exec=/usr/bin/env MYGO_GPU=0 /opt/alma/alma %U
```

这样不会改动安装文件。要恢复默认渲染方式，删除添加的前缀，完全退出后重新启动 Alma。

## 更新

Alma 支持自动更新。当新版本可用时，你会收到通知。

你也可以在 **设置** → **关于** 中手动检查更新。

## 卸载

### macOS
将 Alma 从应用程序文件夹移到废纸篓。

### Windows
使用"添加或删除程序"卸载 Alma。

### Linux
- AppImage：删除 AppImage 文件
- DEB：`sudo dpkg -r alma`

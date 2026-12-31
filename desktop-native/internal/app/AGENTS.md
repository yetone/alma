# app/ · 桌面语音输入
> L2 | Parent: [Alma](../../../AGENTS.md)

- `speech.go` 在开始录音时固定识别引擎和语言。转写完成后写入原会话草稿。
- `speech_capture.go` 采集麦克风信号，重采样并编码 WAV。
- `speech_whisper.go` 定义本地识别接口和子进程通信。Whisper 通过原生模块转写。
- `speech_tinyasr.go` 向 [TinyASR](../tinyasr/AGENTS.md) 传递语言包和 WAV。不调用云端接口。
- `settings_whisper.go` 展示语音服务选择和样音测试。仅本地 Whisper 轮询服务器端模型状态。
- `settings_speechprov.go` 定义云端服务及密钥配置。
- `settings_tinyasr.go` 按语言选择本机文件。语言包下载进度由桌面端保存。
- `speech_tinyasr_test.go` 测试服务切换。设置 `ALMA_TINYASR_TEST_DIR` 后用中文模型验证草稿写回。

[PROTOCOL]: Update this header on change, then check AGENTS.md

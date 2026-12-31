# tinyasr/
> L2 | Parent: [Alma](../../../AGENTS.md)

- `models.go` 将语言对应到固定版本的模型。安装时校验长度和 SHA-256。最后一个语言包删除时移除共享文件。
- `worker.cjs` 在随附的 Node 中运行。加载前复核文件摘要。按 5 秒分块解码 16 kHz 单声道 WAV。一次只缓存一个模型。
- `models_test.go` 通过内存 HTTP 响应验证下载和修复。用临时目录验证共用文件的删除规则。

[PROTOCOL]: Update this header on change, then check AGENTS.md

### MySQL 只读 MCP 独立版

下载与你的系统和 CPU 对应的压缩包。每个包内包含可执行文件、`connections.example.json`、使用说明和第三方许可。无需 Go、桌面管理应用或额外的 MCP 服务程序。

| 系统 | 选择文件名包含 |
| --- | --- |
| Mac，Apple Silicon | `macos-arm64` |
| Mac，Intel | `macos-amd64` |
| Linux，Intel / AMD | `linux-amd64` |
| Linux，ARM64 | `linux-arm64` |
| Windows，Intel / AMD | `windows-amd64` |
| Windows，ARM64 | `windows-arm64` |

1. 将整个压缩包解压到固定位置。在程序目录中复制 `connections.example.json` 并命名为 `connections.json`。
2. 修改项目、连接名、地址、数据库及只读账号，填写密码或指定密码环境变量。把要使用的连接改为 `"disabled": false`。在 macOS 或 Linux 上，明文密码文件须仅本人可读写。
3. 在支持 stdio 的客户端中，将 `command` 指向解压出的程序绝对路径。无需传入密码。可使用 `list_sites` 和 `check_connection` 验证配置。

示例默认停用。请勿上传真实配置。升级时保留自建的 `connections.json`。`SHA256SUMS.txt` 用于校验压缩包和独立模板。

macOS 程序未使用 Apple Developer ID 签名或公证，首次运行可能被系统拦截。请先核对来源及校验和，再按 [Apple 官方说明](https://support.apple.com/zh-cn/102445) 判断是否允许运行。

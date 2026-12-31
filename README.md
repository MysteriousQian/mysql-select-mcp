# MySQL 只读 MCP

通过 stdio 把多个 MySQL 8 数据库接入 AI 客户端。可按项目隔离连接，动态发现表结构，执行受限的只读 SELECT。独立版无需安装 Go，不启动 HTTP 服务。

## 快速开始

1. 从 [GitHub Releases](https://github.com/MysteriousQian/mysql-select-mcp/releases/latest) 下载对应系统的压缩包。Apple Silicon 选 `macos-arm64`，Intel Mac 选 `macos-amd64`。Linux 和 Windows 分别选择对应的 `amd64` 或 `arm64` 包。解压到固定目录。
2. **复制程序旁的 [connections.example.json](connections.example.json)，将副本命名为 `connections.json`。** Git 只跟踪示例。真实配置、密码和数据库证书请留在本地。升级时保留已有的 `connections.json`。
3. 编辑副本，填写数据库地址、库名、只读账号和密码，将要使用的连接改为 `"disabled": false`。示例中的两个连接默认均停用。修改保存后，下一次工具调用自动加载。
4. 在客户端添加 stdio 服务，将 `command` 设为可执行文件的绝对路径。先调用 `list_sites` 查看连接，再使用 `check_connection` 验证权限。

macOS 和 Linux 可以在解压目录或源码根目录中运行一遍以下命令复制模板。已有文件时不会覆盖。

```sh
cp -n connections.example.json connections.json
chmod 600 connections.json
```

Windows 用户可以在资源管理器里复制、重命名，确保扩展名为 `.json`。将文件放在仅本人有权访问的目录中。

可从同一发布页下载 `SHA256SUMS.txt` 来核对压缩包。macOS 独立程序未使用 Apple Developer ID 签名或公证，首次运行可能被系统拦截。确认下载来源后，请参考 [Apple 官方说明](https://support.apple.com/zh-cn/102445)。

## 连接配置

```json
{
  "connections": [
    {
      "project": "Demo",
      "site": "test",
      "aliases": ["测试环境"],
      "address": "127.0.0.1:3306",
      "database": "example_db",
      "user": "reader",
      "password": "",
      "utc_offset": "+08:00",
      "tls_cert_sha256": "",
      "disabled": true
    }
  ]
}
```

| 字段 | 说明 |
| --- | --- |
| `project` / `site` | 项目与连接名，组合成 `Demo/test`。未填写项目时归入「默认」 |
| `aliases` | 可选别名数组。项目内的连接名和别名必须唯一，忽略大小写 |
| `address` | 主机与端口或 Unix socket 绝对路径。使用 SSH 隧道时填本机转发地址 |
| `database` / `user` | 数据库名和专用只读账号。只接受直接授予的 USAGE 和 SELECT 权限 |
| `password` | 本机明文密码。macOS、Linux 上包含密码的文件必须仅本人可读写 |
| `password_env` | 可替代 `password`，填写以 `MYSQL_MCP_` 开头的环境变量名。需由启动 MCP 的客户端提供，不能同时设置明文密码 |
| `utc_offset` | 固定时区偏移，默认 `+08:00` |
| `tls_cert_sha256` | 可选的服务器证书 SHA-256 指纹，支持 OpenSSL 整行输出 |
| `disabled` | 设为 `true` 时不加载此连接，启用需设为 `false` |

**连接只从一个文件读取。** 指定 `-config` 时仅使用该文件，否则使用可执行文件旁的 `connections.json`。不扫描工作目录或用户目录。文件缺失、格式错误或没有启用的连接时，不会回退到其他配置。每次工具调用都会重新加载文件。

从旧版升级时，请将每个旧连接对象移入同一个 `connections` 数组，保留项目名、别名和 TLS 指纹，删除 `include_user_connections`。旧模板中的 `false` 仍可读取，`true` 会提示迁移。使用 `-list` 和 `-check` 验证后，再清理原文件。新增、修改和停用连接均直接编辑本地 `connections.json`。

## 接入客户端

将以下服务合并到支持 `mcpServers` 的客户端配置。请替换 `command` 的完整路径，Windows 需包含 `.exe`。可用 `-project` 限制本次进程能读取的项目。省略时允许访问配置中的全部启用项目。

```json
{
  "mcpServers": {
    "mysql-readonly": {
      "command": "/absolute/path/mysql-readonly-mcp",
      "args": ["-project", "Demo"]
    }
  }
}
```

在 Codex 中只需注册一次。若配置和程序不在同一目录，例如用源码项目里的配置管理已安装的程序，可以显式指定配置文件。

```sh
codex mcp add mysql-readonly -- /absolute/path/mysql-readonly-mcp -config /absolute/path/connections.json
```

可选的终端检查如下。直接启动程序时会等待 MCP 的 stdio 消息。

```sh
./mysql-readonly-mcp -version
./mysql-readonly-mcp -list
./mysql-readonly-mcp -check -site Demo/test
```

## 可用工具

| 工具 | 用途 |
| --- | --- |
| `list_sites` | 查看项目、连接、别名、时区、当前时间和唯一引用 `ref` |
| `check_connection` | 检查登录、只读权限和基础表可见性，不返回业务记录 |
| `list_tables` | 列出可读取的基础表，支持 `search` 搜索和 `offset` 翻页 |
| `describe_table` | 查看可用列名、类型、可空性、索引标记和字段注释 |
| `execute_query` | 执行受限制的单条 SELECT，最多返回 100 行 |

例如，询问“查 Demo/test 最近十条订单”。客户端先核对表名和字段，再使用以下参数调用 `execute_query`。只有一个可用连接时可省略 `site`。有同名连接时请使用完整的 `项目/连接` 或 `项目/别名`。

```json
{
  "site": "Demo/test",
  "sql": "SELECT id, status, created_at FROM orders ORDER BY created_at DESC, id DESC LIMIT 10"
}
```

- 支持显式选列、JOIN ON、普通子查询、筛选、分组、排序、常见统计和日期函数。结果值为字符串或 null，以保留原始精度。未写 LIMIT 时最多返回 100 行，偏移上限 10000。
- 解析器检查语法树，按当前库的[可读字段权限](https://dev.mysql.com/doc/refman/8.0/en/information-schema-columns-table.html)重建查询。拒绝写入、锁、文件操作、多语句、跨库、变量、`SELECT *`、CTE、UNION 和未支持的函数。允许 `COUNT(*)`。最多 8 个表来源，每个 SELECT 最多 48 列。单值最多 16 KiB，每页字段名和值合计最多 256 KiB。
- 每次连接使用只读事务。单次 SELECT 限时 5 秒，数据库操作总计限时 15 秒，每进程最多并发两个请求。账号包含角色、写权限或授权选项时会被拒绝。
- 工具按表名、列名、类型和注释过滤敏感字段、JSON 和二进制内容。过滤无法覆盖所有自定义字段和自由文本。请参考 [列级授权示例](https://github.com/MysteriousQian/mysql-select-mcp/blob/main/examples/grants.sql)，只授权可以交给 AI 客户端的数据。项目筛选不隔离拥有相同本机文件权限的其他程序。
- 非回环 TCP 默认校验证书链与主机名。若使用自动签发证书，可在可信的数据库主机或容器内执行 `openssl x509 -in /var/lib/mysql/server-cert.pem -noout -fingerprint -sha256`，按实际路径修改文件名。将指纹填入 `tls_cert_sha256`，勿从未认证的公网连接获取信任依据。

## 项目结构

```text
.
├── main.go                    # 命令行参数与 stdio 入口
├── connections.example.json   # 可复制的连接模板
├── connections.json           # 本机配置，Git 忽略
├── internal/
│   ├── config/                # 配置加载、项目选择、凭据与指纹格式校验
│   ├── server/                # MCP 协议、工具注册与参数
│   ├── database/              # MySQL 连接、TLS、权限、元数据和结果读取
│   └── readonly/              # SQL 解析、字段策略和查询重建
├── examples/grants.sql        # 按列授权示例
├── release/                   # 打包、依赖声明和解压验证
└── .github/workflows/         # 标签触发的自动发布
```

测试文件和实现放在同一 Go 包。工具参数和返回结构由 `server` 对接 MCP。执行查询时，`database` 先调用 `readonly` 解析语句，再读取表结构、重建查询并在只读事务中执行。

## 从源码运行

需要 Go 1.26 或以上版本。在仓库根目录先按快速开始创建 `connections.json`，再构建。使用 `go run` 时应显式传入 `-config`，因为临时编译出的可执行文件在其他目录。

```sh
go test -race ./...
go vet ./...
go build -trimpath -o mysql-readonly-mcp .
./mysql-readonly-mcp -list
```

## 发布

推送与程序版本一致的 `vX.Y.Z` 标签后，GitHub Actions 会运行测试，构建三个系统的六个架构包，在运行器上解压并验证本机版本的 MCP 协议，发布模板和 SHA-256 校验文件。发布包只包含独立可执行文件、`connections.example.json`、使用说明和第三方许可，不包含真实配置或本机目录。

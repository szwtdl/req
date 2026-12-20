# 更新日志

## v1.2.0 (2026-12-20)

- 新增线程安全的传输装饰器设置与快照，覆盖普通请求、显式会话、统一 Do 和重定向入口；子操作继承创建时配置，父客户端后续变更互不影响。
- 本次为兼容性新增 API，按语义化版本升级次版本；保留 v1.1.6 已发布的日志继承、响应大小限制与依赖版本；为税局 SDK 的独立请求提供本地终端诊断接入点，不额外重放请求或改变 Cookie。
- 补充本地模拟传输、子操作隔离、失败及取消、并发读写回归测试；`gofmt -l`、`GOWORK=off go vet ./...`、`GOWORK=off go test -race ./...` 与模块校验通过；新增三个装饰器方法和子操作构造函数语句覆盖率均为 100%。

- 发布检查：关闭 workspace 执行模块校验、静态检查、全量竞态测试和构建；本次仅更新版本日记，不新增业务逻辑，复用已有单元测试。

- 格式核对：本次不修改 Go 文件；全仓 `gofmt -l` 报告 7 个既有未规范文件（`do_test.go`、`header_test.go`、`request_test.go`、`session_test.go`、`transport_test.go`、`types.go`、`utils_test.go`），为避免混入无关格式化保留原状。

## v1.1.6 (2026-12-05)

- `RequestOptions` 新增 `MaxResponseBytes` 与 `MaxEncodedResponseBytes`，分别限制解压后和解压前正文；零值维持原有不限制行为，负值在发送前返回错误。
- 正文在读取过程中限流，最多额外探测一个字节；支持 gzip，声明的编码正文长度超限时提前拒绝。超限保留状态和响应头，正文置空，不运行响应检查器。
- 新增 `ErrResponseTooLarge` / `ResponseTooLargeError`，可用 errors.Is / errors.As 判断超限阶段和上限。
- 新增请求级 `DisableLogging`，即使客户端配置了 Logger，也可禁止本次请求的原始 Header、URL 和正文日志，不影响其他并发请求。
- 已取消的 context 在请求体缓冲之前退出；响应读取与解压过程检查 context。现有 Do 签名、默认日志与未配置上限时的行为保持兼容。
- 新增线程安全的 `HttpClient.GetLogger`，供独立子客户端复用日志记录器，不复制请求头或 Cookie；未配置日志时返回 nil。
- 更新传输和压缩相关依赖，保留 Go 1.26.0 最低版本。
- 模块校验、`go test -race ./...`、`go vet ./...` 和 `go build ./...` 通过。

## [Unreleased] 2026-08-29

### 新增 API

- **`DoGetRawWithHeader(path string) ([]byte, http.Header, error)`** — 发送 GET 请求并额外返回响应头（带详细日志）。
  用于下载类接口读取响应头信息，如 `Content-Disposition` 中的文件名。
  ```go
  body, headers, err := c.DoGetRawWithHeader("/api/download")
  // headers.Get("Content-Disposition") → attachment; filename="report.pdf"
  ```

- **`GetHeaderValue(name string) string`** — 大小写不敏感地读取当前请求头中指定键的值，不存在时返回空字符串。
  ```go
  auth := c.GetHeaderValue("Authorization")
  ```

### 变更

- **内部重构**：`doRequestWith` 抽取为 `doRequestWithHeader`（额外返回响应头），为返回响应头提供统一基础实现，对外行为不变（含重试、限速、gzip 解压、错误映射、非 2xx 返回 body 的既有语义）。
- **JA3 指纹升级**：Chrome 指纹从 `HelloChrome_120` 升级为 `HelloChrome_133`（默认 profile 同步升级），修复部分网关将旧版 Chrome 指纹识别为风控（伪装 404）的问题。
- **修复 `Do` 无日志**：请求级接口 `Do`（`NewOperation` + `httpx` 链路实际使用的入口）此前完全不写日志，导致即使 `SetLogger` 且 `IsLoggerEnabled()` 返回 `true`，控制台也看不到任何请求明细。现补齐与 `doRequestWithHeader` 同风格的日志：发送前记录 `method/url/headers/body`，结束后记录 `status/请求头体/响应头体/duration`，失败与 gzip、读取错误也会记录。正文超过 4KB 会被截断并标注总字节数；未设置 Logger 时行为与日志开销完全不变（仅在开启日志时缓冲请求体，且请求体仍完整发送）。

### 已知注意事项

- `DoGetRawWithHeader` 在非 2xx 状态码时仍返回 `(body, headers, nil)`（与库内既有约定一致），调用方需自行判断内容或响应头确认下载是否成功。
- 启用日志（`SetLogger`）时，请求/响应头与 body 会明文记录到日志，注意避免将敏感凭据写入日志环境。

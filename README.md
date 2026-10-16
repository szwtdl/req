# req

Go HTTP / WebSocket 请求库，支持高并发、多域名、Cookie/Session 管理、代理、TLS 指纹伪装（JA3）等特性。

---

## 安装

```bash
go get -u github.com/szwtdl/req
```

---

## 目录

- [快速开始](#快速开始)
- [创建客户端](#创建客户端)
- [请求方法](#请求方法)
- [响应检查与业务错误](#响应检查与业务错误)
  - GET / POST / PUT / DELETE / PATCH / HEAD / OPTIONS
- [Header 管理](#header-管理)
- [Cookie 管理](#cookie-管理)
- [Session 管理（多账号并发）](#session-管理多账号并发)
- [代理配置](#代理配置)
- [TLS 指纹伪装（JA3）](#tls-指纹伪装ja3)
- [高并发 & 连接池配置](#高并发--连接池配置)
- [并发限速（Semaphore）](#并发限速semaphore)
- [超时配置](#超时配置)
- [WebSocket](#websocket)
- [文件上传 & 下载](#文件上传--下载)
- [日志配置](#日志配置)

---

## 快速开始

```go
package main

import (
    "fmt"
    client "github.com/szwtdl/req"
)

func main() {
    c := client.NewHttpClient("https://httpbin.org")

    // GET 请求
    resp, err := c.DoGet("/get")
    if err != nil {
        panic(err)
    }
    fmt.Println(string(resp))

    // POST 请求
    resp, err = c.DoPost("/post", map[string]string{
        "name": "req",
        "age":  "18",
    })
    if err != nil {
        panic(err)
    }
    fmt.Println(string(resp))
}
```

---

## 创建客户端

### 默认客户端（连接池默认 10000）

```go
c := client.NewHttpClient("https://httpbin.org")
```

### 指定超时

```go
c := client.NewHttpClient("https://httpbin.org", 10*time.Second)
```

### 自定义连接池 & 并发参数

```go
c := client.NewHttpClientWithTransport("https://httpbin.org", &client.TransportConfig{
    MaxIdleConns:        5000,  // 全局最大空闲连接数，默认 10000
    MaxIdleConnsPerHost: 1000,  // 每个 Host 最大空闲连接数，默认 10000
    MaxConnsPerHost:     1000,  // 每个 Host 最大连接数，默认 10000
    IdleConnTimeout:     60 * time.Second,
    MaxConcurrency:      500,   // 最大并发请求数（Semaphore），0 表示不限
}, 30*time.Second)
```

---

## 请求方法

### GET

```go
resp, err := c.DoGet("/api/users")
```

### GET（完整 URL，忽略 domain）

```go
resp, err := c.DoGet("https://other.example.com/api/data")
```

### GET Raw（同 DoGet，附带详细请求日志）

```go
resp, err := c.DoGetRaw("/api/users?page=1")
```

### GET Raw With Header（返回响应头，适合下载类接口）

```go
body, headers, err := c.DoGetRawWithHeader("/api/download")
if err != nil {
    panic(err)
}

// 读取响应头中的文件信息（如 Content-Disposition: attachment; filename="report.pdf"）
disposition := headers.Get("Content-Disposition")
fmt.Println("响应头:", disposition, "下载内容长度:", len(body))
```

> 注意：非 2xx 状态码（如 404/403 错误页）也会返回 `err == nil`，调用方需自行通过 `headers` 或内容判断是否成功。

### POST（JSON / Form，根据 Content-Type 自动选择）

```go
// Content-Type: application/json（默认）
c.SetHeader(map[string]string{"Content-Type": "application/json"})
resp, err := c.DoPost("/api/login", map[string]string{
    "username": "admin",
    "password": "123456",
})

// Content-Type: application/x-www-form-urlencoded
c.SetHeader(map[string]string{"Content-Type": "application/x-www-form-urlencoded"})
resp, err = c.DoPost("/api/login", map[string]string{
    "username": "admin",
    "password": "123456",
})
```

### POST（任意结构体，仅支持 JSON）

```go
type LoginReq struct {
    Username string `json:"username"`
    Password string `json:"password"`
}
resp, err := c.DoPostAny("/api/login", LoginReq{Username: "admin", Password: "123456"})
```

### POST Raw（原始字符串 body）

```go
resp, err := c.DoPostRaw("/api/raw", `{"key":"value","num":42}`)
```

### PUT

```go
resp, err := c.DoPut("/api/user/1", map[string]string{
    "name": "new name",
})
```

### PUT Raw（二进制，适合 OSS 上传）

```go
data, _ := os.ReadFile("./photo.jpg")
resp, err := c.DoPutRaw("https://oss.example.com/bucket/photo.jpg", data)
```

### POST Multipart（表单字段，无文件）

```go
resp, err := c.DoPostMultipart("/api/form", map[string]string{
    "field1": "value1",
    "field2": "value2",
})
```

---

### DELETE

```go
// 无 body
resp, err := c.DoDelete("/api/user/1")

// 带 body（根据 Content-Type 自动序列化）
resp, err = c.DoDelete("/api/user/1", map[string]string{
    "reason": "inactive",
})

// 带原始字符串 body
resp, err = c.DoDeleteRaw("/api/user/1", `{"reason":"inactive"}`)
```

### PATCH（局部更新，根据 Content-Type 自动序列化）

```go
// JSON / Form
c.SetHeader(map[string]string{"Content-Type": "application/json"})
resp, err := c.DoPatch("/api/user/1", map[string]string{
    "nickname": "new name",
    "avatar":   "https://cdn.example.com/avatar.jpg",
})

// 任意结构体（仅 JSON）
type PatchReq struct {
    Nickname string `json:"nickname"`
}
resp, err = c.DoPatchAny("/api/user/1", PatchReq{Nickname: "new name"})

// 原始字符串 body
resp, err = c.DoPatchRaw("/api/user/1", `{"nickname":"new name"}`)
```

### HEAD（只获取响应头，不返回 body）

```go
headers, err := c.DoHead("/api/resource")
if err != nil {
    panic(err)
}
fmt.Println("Content-Length:", headers.Get("Content-Length"))
fmt.Println("Content-Type:  ", headers.Get("Content-Type"))
fmt.Println("Last-Modified: ", headers.Get("Last-Modified"))
```

### OPTIONS（获取服务端支持的方法 / CORS 预检）

```go
headers, err := c.DoOptions("/api/user")
if err != nil {
    panic(err)
}
fmt.Println("Allow:                          ", headers.Get("Allow"))
fmt.Println("Access-Control-Allow-Methods:   ", headers.Get("Access-Control-Allow-Methods"))
fmt.Println("Access-Control-Allow-Headers:   ", headers.Get("Access-Control-Allow-Headers"))
```

---

## 响应检查与业务错误

`Do` 默认保留原有行为：HTTP 4xx/5xx、HTTP 200 中的业务失败均返回原始响应，
由调用方判断。需要统一检查时，通过 `SetResponseChecker` 配置默认规则，
或通过 `RequestOptions.ResponseChecker` 为单次请求指定规则。

检查器在正文完整读取后执行一次，不自动重试、刷新凭证或清空 Cookie。
检查失败时同时返回完整 `*Response` 和包装后的 `error`，真实 HTTP 状态不变。
网络、解压和正文读取失败时不会调用检查器；正文读取失败可能返回部分响应。
自动跟随跳转时只检查最终响应；`NoRedirect: true` 时检查当前响应。

### 只检查 HTTP 状态

```go
c.SetResponseChecker(client.CheckHTTPStatus) // 仅接受 2xx
resp, err := c.Do(ctx, http.MethodGet, targetURL, nil, client.RequestOptions{})
if err != nil {
    var statusErr *client.HTTPStatusError
    if errors.As(err, &statusErr) {
        fmt.Println("HTTP 状态:", statusErr.StatusCode)
        // resp.Header / resp.Body 仍可用于进一步处理。
    }
    return err
}
_ = resp
```

### HTTP 200 中的认证失效

以下检查器供返回 JSON 的税局接口使用，识别数字或字符串形式的 `2019`。
库本身不内置税局规则，也不会将 HTTP 401 自动标记为业务会话失效。
其他业务码应按接口协议补充判断。

```go
func checkTaxResponse(resp *client.Response) error {
    if err := client.CheckHTTPStatus(resp); err != nil {
        return err
    }
    var payload struct {
        Code json.Number `json:"code"`
        Msg  string      `json:"msg"`
    }
    if err := json.Unmarshal(resp.Body, &payload); err != nil {
        return fmt.Errorf("decode business response: %w", err)
    }
    if payload.Code.String() == "2019" {
        return &client.BusinessError{
            Code:    payload.Code.String(),
            Message: payload.Msg,
            Cause:   client.ErrSessionExpired,
        }
    }
    return nil
}
```

```go
c.SetResponseChecker(checkTaxResponse)
resp, err := c.Do(ctx, http.MethodGet, targetURL, nil, client.RequestOptions{})
if err != nil {
    if errors.Is(err, client.ErrSessionExpired) {
        // 通知业务层重新登录；不要自动重放原请求。
    }
    var businessErr *client.BusinessError
    if errors.As(err, &businessErr) {
        fmt.Println("业务码:", businessErr.Code)
    }
    // 检查失败时 resp 仍非 nil；传输错误时需先判断是否为 nil。
    return err
}
_ = resp
```

以上片段放在返回 `error` 的函数中，按需导入 `context`、`encoding/json`、`errors`、
`fmt`、`net/http` 及 `client "github.com/szwtdl/req"`。
`BusinessError.Message` 是远端原始消息，记录前需自行脱敏。

### 单次请求覆盖或禁用

```go
// 单次检查器覆盖客户端配置；需要多项检查时在函数中依次调用。
resp, err := c.Do(ctx, http.MethodGet, targetURL, nil, client.RequestOptions{
    ResponseChecker: client.CheckHTTPStatus,
})

// 下载、HTML 页面或手动处理重定向时，可以跳过检查。
resp, err = c.Do(ctx, http.MethodGet, targetURL, nil, client.RequestOptions{
    NoRedirect:        true,
    SkipResponseCheck: true,
})
```

- `SkipResponseCheck` 优先级最高；单次检查器为 nil 时使用客户端默认配置。
- `SetResponseChecker(nil)` 清除默认配置；检查器配置受锁保护，每次请求开始时取快照。
- 检查器须支持并发调用，不得修改响应；闭包中的共享业务状态由调用方同步。
- `NewOperation` 继承创建时的默认检查器，之后父客户端和操作客户端的配置独立。
- 旧 `DoGet` / `DoPost`、文件及 WebSocket 方法不执行此检查器。

---

## Header 管理

```go
// 批量设置（覆盖同名）
c.SetHeader(map[string]string{
    "Content-Type":  "application/json",
    "Authorization": "Bearer eyJhbGci...",
    "X-Request-ID":  "abc123",
})

// 单个添加/更新
c.AddHeader("X-Custom-Header", "custom-value")

// 读取当前所有 header（返回副本，线程安全）
headers := c.GetHeader()
fmt.Println(headers)

// 大小写不敏感地读取单个 Header 值（不存在时返回空字符串）
auth := c.GetHeaderValue("Authorization")
fmt.Println(auth)
```

---

## Cookie 管理

### 单域名（使用 client 绑定的 domain）

```go
// 设置 Cookie
c.SetCookies(map[string]string{
    "session_id": "abc123xyz",
    "user_token": "eyJhbGci...",
})

// 重置并重新设置（第二个参数 true 表示先清空）
c.SetCookies(map[string]string{
    "session_id": "new_session",
}, true)

// 读取所有 Cookie
cookies := c.GetCookies()
for _, ck := range cookies {
    fmt.Printf("%s = %s\n", ck.Name, ck.Value)
}

// 读取单个 Cookie 值
token := c.GetCookieValue("user_token")
fmt.Println(token)
```

### 多域名（显式指定 URL）

```go
// 为不同域名分别设置 Cookie
c.SetCookiesFor("https://api.domain-a.com", map[string]string{
    "token": "token-for-a",
})
c.SetCookiesFor("https://api.domain-b.com", map[string]string{
    "token": "token-for-b",
}, true) // true 表示先清空该域名下的所有 Cookie

// 读取指定域名的所有 Cookie
cookiesA := c.GetCookiesFor("https://api.domain-a.com")
for _, ck := range cookiesA {
    fmt.Printf("%s = %s\n", ck.Name, ck.Value)
}

// 读取指定域名的单个 Cookie 值
tokenB := c.GetCookieValueFor("https://api.domain-b.com", "token")
fmt.Println(tokenB)
```

---

## Session 管理（多账号并发）

`Session` 拥有独立的 CookieJar，适合多账号/多用户同时并发请求，各 goroutine 之间 Cookie 完全隔离，底层共享同一个连接池。

```go
package main

import (
    "fmt"
    "sync"
    client "github.com/szwtdl/req"
)

func main() {
    // 共享一个 HttpClient（共享连接池）
    c := client.NewHttpClientWithTransport("https://httpbin.org", &client.TransportConfig{
        MaxConcurrency: 200,
    })
    defer c.Close()

    accounts := []struct{ Username, Password string }{
        {"user1", "pass1"},
        {"user2", "pass2"},
        {"user3", "pass3"},
    }

    var wg sync.WaitGroup
    for _, acc := range accounts {
        wg.Add(1)
        go func(username, password string) {
            defer wg.Done()

            // 每个 goroutine 创建独立 Session，Cookie 互不干扰
            sess := client.NewSession()

            // Session 级别设置 Cookie
            sess.SetCookies("https://httpbin.org", map[string]string{
                "uid": username,
            })

            // Session 级别设置 Header（优先级高于 client 级别）
            sess.SetHeader("Authorization", "Bearer token-"+username)
            sess.SetHeader("X-User-ID", username)

            // 用该 Session 发 GET 请求
            resp, err := c.DoGetWithSession(sess, "/get")
            if err != nil {
                fmt.Printf("[%s] GET error: %v\n", username, err)
                return
            }
            fmt.Printf("[%s] GET: %s\n", username, string(resp))

            // 用该 Session 发 POST 请求
            resp, err = c.DoPostWithSession(sess, "/post", map[string]string{
                "action": "buy",
                "item":   "book",
            })
            if err != nil {
                fmt.Printf("[%s] POST error: %v\n", username, err)
                return
            }
            fmt.Printf("[%s] POST: %s\n", username, string(resp))

            // 读取 Session 中的 Cookie
            uid := sess.GetCookieValue("https://httpbin.org", "uid")
            fmt.Printf("[%s] cookie uid = %s\n", username, uid)

        }(acc.Username, acc.Password)
    }
    wg.Wait()
}
```

---

## 代理配置

### HTTP 代理

```go
err := c.SetProxy(&client.ProxyConfig{
    Type:     "http",
    Address:  "proxy.example.com:8080",
    Username: "proxyuser", // 可选
    Password: "proxypass", // 可选
})
if err != nil {
    panic(err)
}
```

### SOCKS5 代理

```go
err := c.SetProxy(&client.ProxyConfig{
    Type:     "socks5",
    Address:  "socks.example.com:1080",
    Username: "proxyuser", // 可选
    Password: "proxypass", // 可选
})
if err != nil {
    panic(err)
}
```

### 禁用代理

```go
c.SetProxy(nil)
```

---

## TLS 指纹伪装（JA3）

模拟浏览器 TLS 握手指纹，绕过基于 JA3 的检测。

| profile   | 对应浏览器       |
|-----------|-----------------|
| `chrome`  | Chrome 133      |
| `firefox` | Firefox 102     |
| `safari`  | Safari 16.0     |
| `edge`    | Edge 106        |
| `ios`     | iOS 14          |

```go
// 启用 Chrome 指纹
err := c.EnableJA3("chrome")
if err != nil {
    panic(err)
}

resp, err := c.DoGet("/api/data")
fmt.Println(string(resp))

// 切换为 Firefox 指纹
_ = c.EnableJA3("firefox")

// 禁用 JA3，恢复默认 TLS
c.DisableJA3()
// 或传空字符串
_ = c.EnableJA3("")
```

---

## 高并发 & 连接池配置

默认参数已针对万级并发优化，通常直接使用 `NewHttpClient` 即可：

```go
// 默认：MaxIdleConns=10000，MaxIdleConnsPerHost=10000，MaxConnsPerHost=10000
c := client.NewHttpClient("https://api.example.com")
defer c.Close() // 程序退出时释放空闲连接
```

需要精细调整时：

```go
c := client.NewHttpClientWithTransport("https://api.example.com", &client.TransportConfig{
    MaxIdleConns:        10000,
    MaxIdleConnsPerHost: 2000,  // 单域名最大空闲连接
    MaxConnsPerHost:     2000,  // 单域名最大总连接（含活跃）
    IdleConnTimeout:     90 * time.Second,
}, 30*time.Second)
defer c.Close()
```

---

## 并发限速（Semaphore）

控制同一时刻最大并发请求数，防止瞬间打爆目标服务器或耗尽本机文件描述符：

```go
c := client.NewHttpClientWithTransport("https://api.example.com", &client.TransportConfig{
    MaxConcurrency: 500, // 同时最多 500 个并发，超出的 goroutine 自动排队
})

var wg sync.WaitGroup
for i := 0; i < 10000; i++ {
    wg.Add(1)
    go func(i int) {
        defer wg.Done()
        resp, err := c.DoGet(fmt.Sprintf("/api/item/%d", i))
        if err != nil {
            fmt.Println("error:", err)
            return
        }
        _ = resp
    }(i)
}
wg.Wait()
fmt.Println("10000 个请求全部完成")
```

> `MaxConcurrency: 0` 或不设置表示不限速。

---

## 超时配置

```go
// 创建时指定（推荐）
c := client.NewHttpClient("https://httpbin.org", 15*time.Second)

// 动态修改
c.SetTimeout(20 * time.Second)

// 读取当前超时
d := c.GetTimeout()
fmt.Println("current timeout:", d)
```

---

## WebSocket

`DialWebSocket` 接受完整 `ws://` 或 `wss://` URL，复用客户端的 Transport、代理和 TLS 配置。
使用 `WebSocketOptions.Session` 可复用 HTTP 登录后的 Cookie；未指定 Session 时不自动使用客户端默认 Cookie。

```go
c := client.NewHttpClient("https://api.example.com", 15*time.Second)
defer c.Close()

session := client.NewSession()
// HTTP 登录时也传入同一个 session，登录响应的 Cookie 可用于 WebSocket 握手。
session.SetHeader("Authorization", "Bearer your-token")

conn, response, err := c.DialWebSocket(context.Background(),
    "wss://api.example.com/events", client.WebSocketOptions{
        Session:          session,
        HandshakeTimeout: 10 * time.Second,
        MaxMessageSize:   1 << 20,
        Headers: http.Header{
            "Origin": {"https://app.example.com"},
        },
        // Subprotocols: []string{"your-protocol"},
    })
if err != nil {
    if response != nil {
        fmt.Println("握手状态:", response.StatusCode)
    }
    return err
}
defer conn.CloseNow() // 确保异常退出时也释放连接

ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
defer cancel()
if err := conn.Write(ctx, client.WebSocketMessageText, []byte(`{"action":"subscribe"}`)); err != nil {
    return err
}
messageType, data, err := conn.Read(ctx)
if err != nil {
    return err
}
fmt.Println(messageType, string(data))
return conn.Close(client.WebSocketStatusNormalClosure, "")
```

以上代码放在返回 `error` 的函数中，需导入 `context`、`fmt`、`net/http` 和 `time`。

- Header 优先级：公共默认值 < Session < 当前连接；空值列表删除同名项。
- 协议握手 Header 由库生成；子协议通过 `Subprotocols` 配置，不支持 Host 覆盖。
- `HandshakeTimeout` 包含并发排队，默认使用客户端超时；握手结束后不会限制连接寿命。
- `Read` / `Write` / `Ping` 各自使用 Context；读写超时或取消会关闭连接，应重新建立连接。
- 同一连接使用一个读取循环，可以并发写入。读取循环同时处理 Ping/Pong 和关闭帧。
- `Ping(ctx)` 需要同时运行读取循环；只发送消息时可调用 `CloseRead(ctx)`，之后不能再读取业务消息。
- 默认单条接收消息上限为 1 MiB，可通过 `MaxMessageSize` 配置正数；该上限不限制发送消息。
- 压缩默认关闭，可设置 `EnableCompression: true`，实际是否启用取决于服务端协商。
- 不自动重试、重连、重发消息或跟随重定向；握手响应 Body 无需调用方关闭。
- `HttpClient.Close()` 仅关闭 HTTP 空闲连接；WebSocket 必须由调用方调用 `Close` 或 `CloseNow`。
- 握手共享 `MaxConcurrency` 限制，在线长连接数量需由业务单独控制。
- TLS 指纹沿用现有 Transport；HTTP 代理 CONNECT 后的 TLS 握手不会使用当前自定义 `DialTLSContext`，因此该组合不保证 JA3 指纹生效。
- WebSocket 接口不记录认证 Header、URL 或消息正文。

---

## 文件上传 & 下载

### 上传文件（multipart/form-data）

```go
resp, err := c.UploadFile(
    "/api/upload",           // 接口路径
    "file",                  // 表单 field 名
    "/local/path/photo.jpg", // 本地文件路径
    map[string]string{       // 附加表单字段（可为 nil）
        "desc": "my photo",
        "type": "avatar",
    },
)
if err != nil {
    panic(err)
}
fmt.Println(string(resp))
```

### 下载文件

```go
err := c.DownloadFile("/files/report.pdf", "/local/save/report.pdf")
if err != nil {
    panic(err)
}
fmt.Println("下载完成")
```

---

## 日志配置

使用 `go.uber.org/zap` 结构化日志，自动记录每次请求/响应的方法、URL、Headers、Body、状态码及错误。

```go
package main

import (
    "fmt"
    "go.uber.org/zap"
    client "github.com/szwtdl/req"
)

func main() {
    zapLogger, _ := zap.NewProduction()
    defer zapLogger.Sync()

    c := client.NewHttpClient("https://httpbin.org")
    c.SetLogger(zapLogger.Sugar())

    // 之后所有请求自动打印结构化日志
    resp, err := c.DoGet("/get")
    if err != nil {
        panic(err)
    }
    fmt.Println(string(resp))
}
```

---

## 综合示例

```go
package main

import (
    "fmt"
    "sync"
    "time"
    "go.uber.org/zap"
    client "github.com/szwtdl/req"
)

func main() {
    zapLogger, _ := zap.NewProduction()
    defer zapLogger.Sync()

    // 创建高并发客户端
    c := client.NewHttpClientWithTransport("https://httpbin.org", &client.TransportConfig{
        MaxIdleConns:        10000,
        MaxIdleConnsPerHost: 2000,
        MaxConnsPerHost:     2000,
        IdleConnTimeout:     90 * time.Second,
        MaxConcurrency:      300,
    }, 30*time.Second)
    defer c.Close()

    c.SetLogger(zapLogger.Sugar())
    c.SetHeader(map[string]string{"Content-Type": "application/json"})

    // 启用 Chrome JA3 指纹
    _ = c.EnableJA3("chrome")

    // 配置 SOCKS5 代理
    _ = c.SetProxy(&client.ProxyConfig{
        Type:    "socks5",
        Address: "127.0.0.1:1080",
    })

    // 模拟 1000 个不同账号并发请求，每个账号独立 Session
    var wg sync.WaitGroup
    for i := 0; i < 1000; i++ {
        wg.Add(1)
        go func(uid int) {
            defer wg.Done()

            sess := client.NewSession()
            sess.SetCookies("https://httpbin.org", map[string]string{
                "uid": fmt.Sprintf("user-%d", uid),
            })
            sess.SetHeader("X-User-ID", fmt.Sprintf("%d", uid))

            resp, err := c.DoGetWithSession(sess, "/get")
            if err != nil {
                fmt.Printf("[uid=%d] error: %v\n", uid, err)
                return
            }
            _ = resp
        }(i)
    }
    wg.Wait()
    fmt.Println("全部完成")
}
```

## 多地区、多账号并发请求

使用 `Do` 传入完整 URL 和请求级 Header，不要在并发业务中调用
`SetDomain`、`SetHeader` 或 `AddHeader` 切换地区或账号。全局默认 Header
只适合通用字段，不应存储 Authorization、Cookie 或地区相关的 Origin/Referer。

```go
// httpClient 在启动阶段完成代理、JA3 和超时配置，运行期间复用。
// session 按登录会话创建并保存，后续登录步骤复用同一个 session。
session := client.NewSession()
ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
defer cancel()

response, err := httpClient.Do(ctx, http.MethodPost, targetURL,
    strings.NewReader(payload), client.RequestOptions{
        Session: session,
        Headers: http.Header{
            "Content-Type": {"application/json"},
            "Authorization": {authorization},
        },
    })
if err != nil {
    return err
}
if response.StatusCode < 200 || response.StatusCode >= 300 {
    return fmt.Errorf("HTTP status: %d", response.StatusCode)
}
// 使用 response.Body 和 response.Header 处理业务结果。
```

- `Do` 不自动重试；默认非 2xx 返回原始响应，由调用方判断，也可配置响应检查器。
- 未指定 Session 时不自动携带或保存 Cookie；各 Session 共享底层 Transport。
- Header 优先级：公共默认值 < Session < 当前请求；传入空 Header 值列表可删除默认项。
- Context 覆盖并发排队及网络请求；`NoRedirect` 可禁止自动跟随重定向。
- Cookie reset 后，新请求使用新 Jar，已开始的请求继续使用旧 Jar。
- 代理、JA3、默认超时只能在开始请求前配置；不同代理/指纹使用不同 Transport。
- 旧 `DoGet`/`DoPost` 等接口继续保持默认会话及原重试行为，逐步迁移到 `Do`。
- 本库不管理业务会话的过期、地区归属和账号权限，由调用方负责。

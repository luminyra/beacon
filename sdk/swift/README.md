# LuminyraBeacon

Swift 6.2 用户端 SDK，支持 iOS 16、Mac Catalyst 16 和 macOS 13 起的系统。提供跳转链接、匿名事件、分享、归因绑定和撤销能力，运行时仅依赖系统框架。

## Swift Package Manager

在应用的 `Package.swift` 中引用相邻仓库，再把产品加入应用目标的依赖列表。

```swift
// Package.dependencies
.package(path: "../beacon")

// Target.dependencies
.product(name: "LuminyraBeacon", package: "beacon")
```

远程集成使用仓库根地址 `https://github.com/luminyra/beacon.git`，选择已包含此客户端的提交或标签。

## 使用

```swift
import Foundation
import LuminyraBeacon

func example(baseURL: URL, token: @escaping Beacon.AccessToken) async throws {
    let client = try BeaconClient(baseURL: baseURL, accessToken: token)
    let result = try client.redirectURL(code: "invite")
    // 在应用中使用 result
    _ = result
}
```

`redirectURL` 仅生成 `/r/{code}` 链接。`track` 以匿名方式上报，`share`、`bind` 和 `forget` 需要用户令牌。请求会自动添加 `/beacon/v1`，请使用网关根地址。

`baseURL` 使用可信 HTTPS 地址，允许路径前缀，只有回环地址允许 HTTP。`accessToken` 在需要认证时读取当前用户的原始访问令牌，不含 `Bearer ` 前缀。不要在应用中嵌入服务密钥。默认传输使用 `URLSession` 并拒绝重定向。测试可注入 `transport`，自定义传输也需拒绝重定向。请求超过 30 秒没有收到数据会超时，长轮询另加等待时间。

`Beacon.ClientError` 表示客户端校验或响应格式错误。`Beacon.HTTPError` 提供 `status`、`code`、`message`、原始 `details` 和 `retryAfter`。网络错误、取消和解码错误原样抛出。请避免记录完整响应内容。

所有方法见 [API.swift](Sources/LuminyraBeacon/API.swift)。

方法和类型由 [契约](../../sdk/contract/openapi.json) 生成，Go 测试会比对契约与服务端接口。三端共用[同一个生成器](../typescript/tool/generate.mjs)。修改契约后，使用 Node.js 在仓库根目录执行以下操作，应用构建无须 Node.js。

```sh
cd sdk/typescript
npm ci
npm run generate
```

在 Luminyra 工作区中，从本仓库根目录通过 `tug dev run -only beacon -- swift test -j 2` 验证，远端需已配置 Swift 6.2。测试使用模拟传输，不访问真实用户数据。

### 同意与归因缓存

每个账号创建独立的 `BeaconAttribution(client: client, destination: landingPage)`。目标为应用信任且不含 query 的落地页地址。默认关闭采集。用户同意后先 `await attribution.setConsent(true)`，再 `try await attribution.capture(incomingURL)`。仅采纳目标页上唯一合法的 `bc`，随后可调用 `try await attribution.track("open", platform: "ios")`，登录后用 `bind()`，分享用 `share(code:)`。

`snapshot()` 提供可编码的内存缓存，默认 30 天有效，可缩短。仅在用户同意后从应用的安全存储 `restore(_:)`。撤回时调用 `setConsent(false)` 并删除应用保存的副本，SDK 清空内存并取消在途任务。已到达服务端的请求无法撤回。`forget()` 先撤回再调用远端删除，即使删除失败也保持本地关闭。直接调用底层 `BeaconClient` 时由接入方管理同意。

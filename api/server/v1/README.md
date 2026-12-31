# Server HTTP Protobuf 接口

此目录的 [server.proto](server.proto) 为节点 Server 接口提供可选的
Protobuf 二进制传输，覆盖以下端点：

- `POST /v1/server/online`
- `POST /v1/server/push`
- `POST /v1/server/status`
- `GET /v1/server/config`
- `GET /v1/server/user`
- `GET /v2/server/{server_id}`

上报类请求使用 `Content-Type: application/protobuf` 发送 Protobuf body；
增加 `Accept: application/protobuf` 可请求 Protobuf 响应。未指定时仍默认使用
JSON。GET 接口只需使用 `Accept` 协商响应格式。既有的 `server_id`、`protocol`
与 `secret_key` 查询参数保持不变。

`POST /v1/server/status` 的 JSON 与 Protobuf 正文均保留 `cpu`、`mem`、`disk` 和 `updated_at`
（Unix 毫秒）。未提供正数时间戳时使用面板接收时间。可选请求头 `X-Node-Version`（运行版本，最多 128 字节）
和 `X-Node-Uptime`（系统运行秒数，十进制无符号整数）随负载写入同一份服务器 Redis 快照，保留 300 秒。
旧节点没有这些头也可正常上报，无需修改 Protobuf 定义。反向代理应透传这两个头及已有的 `X-Node-Certificate-SHA256`。
如果 `server_id` 不存在或已被删除，接口仍使用 HTTP 200，但 JSON 和 Protobuf 响应的业务码均为 `30002`，不会刷新该服务器的状态缓存。

所有成功的 Protobuf 信封均使用 `code = 200` 和 `message = "success"`。失败响应
使用 `Result`；带业务数据的成功响应使用强类型 `data` 字段。
`GET /v2/server/{server_id}` 定义了与既有 PPanel 节点对接一致的 DNS、出站和
协议消息。只有 `plugin_options` 使用 `google.protobuf.Value`，以保留对象和
SIP003 字符串两种插件参数形式。

### Alyra 联动：仅 HTTP JSON / JSON SSE

联动不扩展此处的 Protobuf 定义，也不使用 gRPC。ppnode 在配置、用户、SSE 和状态请求中声明 `X-Node-Alyra-Ingress: 1`。启用校验的协议实例在 `/v2/server/{server_id}` 的 JSON 中下发 `alyra_ingress`（`services` 将服务 ID 映射到节点 ID、`allow_plain`、`revision`），在 `/v1/server/user` 的每项 `alyra_access` 中下发当前订阅可用的 `service_ids`、`allow_plain` 和同一版本。`/v1/server/downlink/events` 使用相同的 JSON 快照。没有授权时下发空用户数组，不下发占位凭据。

联动的用户列表响应头 `X-Node-Alyra-Revision` 标明策略版本，空列表也需要校验。只有在运行端已应用该版本后才在 `/v1/server/status` 的 JSON 中回报 `alyra_revision` 与 `alyra_services`，确认服务 ID 对应的节点。反向代理须透传能力头和版本头。无法承载权限的旧接口、旧接收端或请求二进制配置时，受保护的范围返回 HTTP 406；支持联动的节点会重新请求 JSON。未启用的协议实例及其他既有上报接口继续兼容原格式。

### 生成绑定

修改 schema 后，使用以下命令重新生成 Go 绑定：

```sh
PATH="$(go env GOPATH)/bin:$PATH" \
  protoc --go_out=paths=source_relative:. api/server/v1/server.proto
```

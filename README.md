# PPanel 服务端

面板的业务后端，用 Go 编写。它提供面板使用的全部 HTTP API，供前端、节点端和支付回调调用；数据存储使用 MySQL、MariaDB 或 PostgreSQL，后台任务依赖 Redis。

> 本项目基于 PPanel 修改制作。

## 支持的功能

### 认证与账号

- 登录方式：邮箱、手机号、设备登录；管理员单独登录。
- 第三方登录与绑定：Apple、Facebook、GitHub、Google、Telegram（支持绑定与解绑）。
- 验证码：本地验证码、滑块验证码、Cloudflare Turnstile；邮件验证码、短信验证码。
- 会话使用 JWT；支持重置密码、绑定或更换邮箱与手机号、修改密码、注销账号。
- 登录控制与认证方式管理：可按后台配置启停各登录方式，并测试邮件、短信发送。

### 用户与设备

- 用户管理：资料、订阅、分组、备注、状态与批量删除。
- 用户规则、通知设置、登录日志、在线设备列表与设备在线统计。
- 通过 WebSocket 向用户端实时推送设备在线状态。

### 套餐与订阅

- 套餐与套餐分组：支持无限流量、流量上限、限速、设备数限制、按周期重置、倍率扣费。
- 订阅购买、续费、重置流量、退订，以及重置订阅 Token。
- 订阅资源管理：规则集、代理组、路由，可绑定到订阅分组。
- 订阅输出：Base64、JSON、YAML、CONF；支持按客户端模板生成 Clash、Sing-box 等配置。
- Edge 订阅接口：为 `ppanel-edge-subscribe` Cloudflare Worker 提供 HMAC 鉴权的 Manifest API，详见 [Edge 订阅](docs/edge-subscribe.md)。

### 订单与支付

- 支付渠道：Stripe（Checkout Sessions）、AlipayF2F、AlipayPlus、EPay、Cryptomus、余额支付。
- 支付渠道可配置手续费：按百分比、固定金额，或两者叠加。
- 优惠券、兑换码、余额充值、赠送金额抵扣。
- 订单创建、查询、关闭、状态调整；V2 结账与收银端专用接口。
- 支付通知处理、未匹配支付记录、订单事件清理、Stripe 订单恢复。

### 营销与佣金

- 邀请注册、佣金返利、佣金提现与提现记录。
- 公告、广告位。
- 营销任务：批量邮件群发、配额活动，可预览人数并查看任务状态。

### 节点管理

- 服务器与节点管理：一台服务器可运行多个协议实例，支持分组、排序和批量删除。
- 支持的协议：VLESS、VMess、Trojan、Shadowsocks、TUIC、Hysteria、Hysteria2、AnyTLS、Mieru、Nowhere。
- 节点接口：下发配置与用户列表，接收心跳、在线用户和流量上报；可选 Protobuf 传输，详见 [节点 Protobuf 接口](api/server/v1/README.md)。
- 节点配置覆盖：在不修改节点本身的前提下调整下发给节点的配置。
- Alyra L4 集成：绑定节点并同步入口地址和目标端口，支持共享监听按节点联动 PROXY v2 和 `svc_id` 校验。先应用数据库迁移 `02181`，升级 ppnode 及 Alyra 主备路径；默认关闭。同一服务器内切换监听时，自动模式下仅更新该转发的目标端口，保留入口端口和服务 ID。切换时该绑定暂停授权，待 ppnode 确认策略版本、Alyra 入口确认发送设置后恢复。若仍显示待同步，核对两端状态并重试同步。详见 [节点管理说明](../frontend/docs/zh/admin/maintenance/nodes.md)。

### 工单与文档

- 工单：用户提交与回复，管理员跟进与回复。
- 教程文档与文档分组管理。

### 系统配置与日志

- 站点、注册、邀请、邮件、Telegram、验证、服务条款、订阅、节点等运行时配置。
- 邮件平台（SMTP）与短信平台（Abosend、阿里云、SMSBao、Twilio）。
- 日志：登录、注册、订单、未匹配支付、邮件、短信、订阅、重置订阅、订阅流量、服务器流量、流量明细、余额、佣金、赠送金额；支持日志清理。
- 数据看板：用户统计、收入统计、服务器总量、待回复工单。

### 插件与后台任务

- WASM 插件：插件可注册 HTTP 路由并写入日志；管理端支持安装、启用、禁用、重载和查看列表，示例见 [plugins/hello-world](plugins/hello-world/plugin.yaml)。
- 基于 asynq 的异步任务：发送邮件和短信、订单激活与延迟关闭、订阅检查、配额发放、汇率更新、流量统计与重置、分组重算。

### 运维

- 首次启动提供安装向导，也支持通过环境变量 `PPANEL_DB`、`PPANEL_REDIS` 无人值守安装。
- 命令行子命令：`run`、`healthcheck`、`update`、`version`，以及 `migrate mysql2postgres`（MySQL/MariaDB 迁移到 PostgreSQL）。
- 支持 Sentry、链路追踪、日志脱敏，日志写法遵循[日志规范](docs/logging-standard.md)。
- 提供 Dockerfile、docker-compose 与多平台构建（见 [Makefile](Makefile)）。

## 本地开发

### 环境要求

- Go 1.27 或更高版本
- MySQL 8.0+、MariaDB 或 PostgreSQL 16+
- Redis 6.0+

### 从源码运行

```bash
git clone https://github.com/lolitia-connect/backend.git
cd backend
go mod download
make linux-amd64
./bin/ppanel-server-linux-amd64 run --config config.yaml
```

配置文件为空时，首次启动会在本机 `http://127.0.0.1:8080/init` 提供安装向导，该页面只能从本机访问。Docker 部署、systemd 服务、升级和健康检查见[安装指南](doc/install-zh.md)。

## 常用命令

在仓库根目录执行：

| 命令 | 说明 |
| --- | --- |
| `make linux-amd64` | 构建 Linux amd64，其他平台见 [Makefile](Makefile) |
| `go test ./...` | 运行测试 |
| `./bin/ppanel-server-linux-amd64 run --config config.yaml` | 启动服务 |
| `./bin/ppanel-server-linux-amd64 healthcheck --config config.yaml` | 检查服务是否存活 |
| `./bin/ppanel-server-linux-amd64 update` | 检查并更新到最新版本 |
| `./bin/ppanel-server-linux-amd64 version` | 查看版本 |
| `./bin/ppanel-server-linux-amd64 migrate mysql2postgres` | 把数据从 MySQL/MariaDB 迁移到 PostgreSQL |

## 配置

复制 [config.yaml.example](config.yaml.example) 作为起点，各配置项说明见[配置指南](doc/config-zh.md)。

## API 文档

- Swagger 文档：<https://ppanel.dev/zh-CN/swagger/ppanel>
- 根目录 [ppanel.json](ppanel.json) 为完整的 Swagger 2.0 描述。

## 目录结构

```
backend/
├── cmd/           # 命令行入口：run、healthcheck、update、migrate、version
├── internal/
│   ├── handler/   # HTTP 处理程序
│   ├── logic/     # 业务逻辑
│   ├── model/     # 数据模型
│   ├── plugin/    # WASM 插件系统
│   └── config/    # 配置文件解析
├── ent/           # entgo 生成的 ORM 客户端与 schema
├── initialize/    # 系统初始化与数据库迁移
├── queue/         # 异步任务
├── scheduler/     # 定时任务
├── pkg/           # 公共工具代码
├── plugins/       # WASM 插件目录
├── doc/           # 安装、配置、开发文档
└── docs/          # 专项文档
```

## 更多文档

- [安装与运维](doc/install-zh.md)
- [配置指南](doc/config-zh.md)
- [开发指南](doc/development-zh.md)
- [日志规范](docs/logging-standard.md)
- [MySQL → PostgreSQL 迁移工具](tools/mysql2postgres/README.md)
- 维护者参考：[同步台账](.ai/sync-diffs/README.md)、[开发 agent 指引](.ai/prompts/README.md)

## 安全

请通过 [GitHub Security Advisories](https://github.com/lolitia-connect/backend/security/advisories/new) 私下报告漏洞，不要在公开 issue 中提交。受支持的版本与处理流程见 [SECURITY.md](SECURITY.md)。

## 贡献

欢迎功能开发、问题修复和文档改进，流程见[贡献指南](CONTRIBUTING_ZH.md)。

## 许可证

本项目采用 [GPL-3.0 许可证](LICENSE)。

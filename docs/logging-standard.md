# 日志规范（Logging Standard）

本规范适用于 `backend` 仓库内全部 Go 代码。目标：日志可被人快速判断“是否需要人工介入”，可被 Sentry 正确聚合与告警，且不再出现高基数、不可检索的记录。

---

## 1. 日志等级

等级按「**是否需要人工介入**」和「**是否系统自身异常**」划分，而不是按“有没有 `err != nil`”。

| 等级 | Sentry 行为 | 使用场景 |
| --- | --- | --- |
| `DEBUG` | 不进 Sentry（生产默认关闭） | 高频读请求；预期内的幂等跳过 / 无操作分支；单次重试、单次长轮询网络超时；定时任务与业务流程的中间步骤 |
| `INFO` | 进 Sentry Logs，**不**创建 Issue | 服务启停与初始化配置；核心业务流程 / 定时任务的**单条终态汇总**；可预期的业务校验失败（4xx 类） |
| `WARN` | 进 Sentry Logs，用于观察趋势 | 外部依赖连续失败达到阈值；慢查询 / 慢外部调用；非核心任务重试耗尽；配置缺失触发降级 |
| `ERROR` | 进 Sentry **Issues 并告警** | 基础设施异常（DB / Redis 连接失败）；外部核心依赖故障导致业务失败；**核心异步任务**在合理重试后最终失败；未预期的 5xx / 数据不一致 |
| `FATAL` / `PANIC` | 高优告警 | 启动阶段关键依赖不可用；中间件捕获的未预期 panic |

### 判定速查

- 用户输错参数、余额不足、订单状态不匹配 → `INFO`
- 第三方支付网关超时 / 5xx、数据库不可用 → `ERROR`
- 幂等跳过、重复投递、缓存未命中落库 → `DEBUG`
- 单次网络抖动、单次重试 → `DEBUG`；连续失败 ≥3 次 → `WARN`
- `POST /v1/server/status` 收到不存在或已删除服务器的周期上报（业务码 `30002`）→ `DEBUG`，按跳过处理，不影响其他接口的业务拒绝分级。
- 节点授权数据刷新返回带 `ErrServerBusy` 的可重试 `503` → `DEBUG`；未明确标记为预期重试的 `503` → `ERROR`。

### 错误日志只记一次

同一个错误在调用链中**只在最外层边界记录一次**：

- HTTP 请求 → `internal/middleware/loggerMiddleware.go` 的 `requestLogLevel`
- 异步任务 → `queue/queue.go` 的 `handleTaskError`（`asynq.Config.ErrorHandler`）

底层只负责包装返回：`fmt.Errorf("do something: %w", err)`。禁止在内层 `Error` 后继续 `return err`，否则一次失败会产生多条记录。

### 统一分级 helper

```go
// pkg/logging
logging.IsBusinessError(err)             // 是否为已知的 4xx 类业务错误（xerr.IsRejection）
logging.FailureLevel(err)                // err -> zapcore.Level
logging.Failure(logger, msg, err, ...)   // 按分级写一条记录
```

`xerr.IsRejection` 是业务错误码的白名单，新增业务错误码时必须同步登记，否则会被误判为系统错误。

---

## 2. Message 格式

1. **全小写英文短语**：禁止首字母大写、禁止全大写、禁止中英混写。
2. **禁止句末标点**：不加 `.`、`!`、`:`、`...`。
3. **禁止手写模块方括号前缀**：不写 `[PurchaseCheckout]`、`[ResetTraffic]`、`[INIT]`。模块归属用 `logger.Named("module")` 表达。
4. **Message 必须是静态低基数模板**：
   - 禁止 `fmt.Sprintf`、`+`、`%v`、`%d`、`%s` 把运行期变量拼进 message。
   - 禁止把 `context.Context` 打印进 message。
   - 禁止把列表 / map / 结构体整体塞进 message。

```go
// 反例
zap.S().Infof("[ResetTraffic] Process task completed, consuming: %s", cost)
l.Logger.Error("[CloseOrder] Order status is not 1", zap.Any("orderNo", no))

// 正例
logger.Infow("reset traffic task completed", logging.DurationMS(cost))
logger.Debugw("close order skipped", zap.String("order_no", no), zap.Int("status", int(status)))
```

### 模块标识

```go
logger := logging.Sugar(logging.ModuleTraffic)      // *zap.SugaredLogger，Named("traffic")
logger := logging.NamedLogger(logging.ModuleOrder)  // *zap.Logger，用于直接传 zap.Field
```

模块名统一小写 `snake_case`，常量定义在 [pkg/logging/fields.go](../pkg/logging/fields.go)。

---

## 3. 结构化字段

- 所有附带数据必须通过 `zap.Field` 传入；禁止 `Infof` / `Sprintf` 拼接。
- `*zap.SugaredLogger` 必须使用 `Infow` / `Debugw` / `Warnw` / `Errorw`，**不能**把 `zap.Field` 传给 `Info` / `Error`，否则会打印成 `{userId 11 2  <nil>}`。
- `*zap.Logger`（`zap.L()`、`logging.NamedLogger`）使用 `Info` / `Error`，字段作为可变参数传入。
- 字段名统一 `snake_case`。

### 标准字段

| 字段 | 类型 | 说明 |
| --- | --- | --- |
| `module` | string | 仅在使用 `logger.Named` 之外需要显式标注时使用 |
| `request_id` | string | 单次请求关联 id |
| `user_id` | int64 | 内部用户 id（代替 email / 手机号 / IP） |
| `order_no` | string | 订单号 |
| `task_id` / `task_type` | string | Asynq 任务标识 |
| `retry_count` / `max_retry` | int | 重试进度 |
| `duration_ms` | int64 | 耗时（毫秒），使用 `logging.DurationMS` |
| `status` | int | 业务状态码 |
| `err` | string | 错误文本，使用 `logging.Err(err)` |
| `key_count` | int | 集合规模，代替打印整个集合 |

禁止混用 `userId` / `user_id`、`orderNo` / `order_no`、`TaskID` / `task_id`。

### 禁止打印的内容

- **大对象与全量集合**：Redis key 列表、用户 id 列表、整个配置结构体、整个 payload。只记录 `zap.Int("key_count", len(keys))`；必要时用 `DEBUG` 记录前若干样本。
- **敏感字段**：原始 `email`、`token`、`authorization`、`session_id`、`ip`、`openid`。`pkg/logredact` 会把带这些名字的字段整条丢弃，并可能让 Sentry 把整条记录的 `fields` 和 `caller` 替换成 `[Filtered]`。请改用内部 `user_id`、`order_no` 或脱敏摘要定位问题。

### 框架适配器

- Hertz 适配器（`pkg/logging/hertz.go`）只输出静态 message `hertz log`，框架渲染后的文本放在有长度上限的 `detail` 字段；已知的解析类 4xx 错误降为 `DEBUG`。
- 启动早期（logger 初始化前）与独立 CLI 工具允许使用标准库 `log`/`fmt` 输出到 stderr，这些不属于结构化日志。

---

## 4. Sentry 联动

| 产品 | 数据来源 | 说明 |
| --- | --- | --- |
| Issues | `ERROR` / `PANIC` 级别日志 | 只有系统异常与核心任务终态失败才会创建 Issue。标题为 message，副标题为 `err`，按 `message + logger` 分组 |
| Logs | `INFO` / `WARN` / `ERROR` | 生产默认开启；`DEBUG` 不进 Sentry |
| Metrics / Tracing | HTTP 中间件 | 见 `initialize/sentry.go` 的开关 |

- 不要为了“让 Sentry 上能看到”而提高等级；先检查等级是否符合本规范。
- `ErrorHandler`、HTTP 中间件是唯一的记录点，其它的重复日志要删除。

---

## 5. 异步任务（Asynq）

1. **任务入队**必须显式设置 `asynq.MaxRetry`，不要依赖库默认值（25）。
2. **可重试的瞬时错误**：直接 `return err`，由队列按退避重试。
3. **终态 / 不可恢复错误**：
   - 幂等跳过 → `return nil`，记 `DEBUG`。
   - 业务终态失败 → `return fmt.Errorf("...: %w", asynq.SkipRetry)`，记 `INFO`（业务）或 `WARN`（非核心）。
   - 分布式锁未获取：高频任务（下一轮调度即重试）→ `return nil`，记 `DEBUG`；每日/低频繁任务（跳过会丢数据）→ 返回错误，交给小预算重试。
4. **等待型任务**（如等待支付网关确认）**不得**用“返回 error + 重试耗尽”来轮询。使用 `asynq.ProcessIn(delay)` 延迟重入队，并在 payload 里记录重入次数作为上限。
5. 若任务自管重试预算（如 `resetTrafficLogic` 的 `retryCountKey`），则**必须**在分级记录后 `return nil`，避免队列再重试一轮。
6. 定时任务（`scheduler`）本身就是它的重试路径：单次失败记录后 `return nil` 更合适，除非失败会导致数据不一致。
7. `asynq.Config.ErrorHandler` 负责一次性记录 `task_type`、`task_id`、`retry_count`、`max_retry`、`err`；中间重试 `DEBUG`，耗尽后按核心/非核心记 `ERROR` / `WARN`。
8. **租约过期**（`asynq: task lease expired`）表示 Worker 停止续租（进程卡顿、Redis 不可用），属于 **Worker 故障而非任务失败**，一律记 `WARN` + `task lease expired`，不按"重试耗尽"分级。排查方向是 Worker 与 Redis，而不是任务逻辑。
9. **关单与结算并发**：`CloseOrder` 拿不到 `order-checkout:<orderNo>` 锁时返回 `ErrClosePending`，由 `DeferCloseOrderLogic` 走延迟复查，不产生错误记录。
10. **关单到期仍无法确认**（`close order still waiting for gateway after deadline`）：网关在整个复查窗口内都未给出确认，订单保持开启并等待下一轮恢复扫描，记 `WARN`。Stripe 订单在超过 Checkout Session 最长有效期（`stripe.MaxCheckoutLifetime`）后不会再有付款成功，届时关单会直接通过，无需人工介入。
8. 退避上限由 `queue/queue.go` 的 `retryDelay` 统一压到 30 分钟，避免默认指数退避在 20+ 次重试预算下拖到数天。

### Sentry Issue 标题

`ERROR` 级日志进入 Sentry 时，Issue 标题取自静态 message，副标题取自 `err` 字段，并按 `message + logger` 分组、带上 `task_type` 标签。因此 message 必须是静态低基数模板（见第 2 节）；`task_id`、`order_no` 等高基数字段只出现在日志属性里，不会进入标题。

### 重试预算矩阵

| 任务 | MaxRetry | 重试路径 |
| --- | --- | --- |
| `forthwith:order:activate` | 5（enqueue 时显式设置） | 瞬时错误交给队列；终态错误 `SkipRetry` |
| `defer:order:close` | 5（首投） / 3（recheck） | 待支付状态用 `ProcessIn(30m)` 重入队，最多 24 次，不占用失败计数 |
| `scheduler:check:subscription` | 0 | 每 60s 下一轮就是重试 |
| `traffic:flush` | 0 | 每 30s 下一轮就是重试 |
| `order:events:publish` | 0 | 每 5s 下一轮就是重试 |
| `order:stripe:recover` | 0 | 每 1m 下一轮就是重试 |
| `scheduler:reset:traffic` | 3（仅覆盖 Redis 锁/连接失败） | 业务失败由 handler 自管预算，记录后 `return nil` |
| `scheduler:traffic:stat` / `scheduler:exchange:rate` | 3 | 每日任务，按退避重试 |
| `scheduler:recalculate:group` / `order:events:cleanup` | 2 | 非关键维护任务 |
| `forthwith:quota:task` / 营销邮件 / 邮件 / 短信 | 3 | 瞬时错误重试，终态错误 `SkipRetry` |
| 插件任务（`QueueAdapter.Enqueue`） | 3 | 插件错误不再放大成 25 次重试 |

**新增任务时必须显式选择 `MaxRetry`**，并按上表判断“下一轮调度是否就是重试”；是则用 `0`，否则给出与任务重要性匹配的小预算。

### 核心任务清单

核心任务（终态失败记 `ERROR`）：`forthwith:order:activate`、`defer:order:close`、`forthwith:quota:task`。新增核心任务需同步更新 [queue/queue.go](../queue/queue.go) 的 `coreTaskTypes`。

---

## 6. 优雅关闭

- 关闭顺序：HTTP → Scheduler → Asynq Worker → 资源（Redis / DB / Queue Client）。
- `logging.BeginShutdown()` 之后，基础设施类错误降级为 `DEBUG`，避免正常停机产生 Issue。
- 关闭顺序由 `cmd/run.go` + `pkg/service.Group` 保证；新增服务时注意 `Add` 的反序停止语义。

---

## 7. 自检清单

提交前搜索确认：

```bash
# 手写模块前缀
rg '"\[[A-Z][A-Za-z0-9 _./-]+\]' --glob '*.go'

# zap.Field 传给非结构化方法
rg '\.(Info|Debug|Warn|Error|Fatal)\([^)]*zap\.' --glob '*.go'

# 格式化拼接进 message
rg '\.(Info|Debug|Warn|Error)f\(' --glob '*.go'

# 非 snake_case 字段名
rg 'zap\.\w+\("([a-z]+[A-Z]\w*)"' --glob '*.go'
```

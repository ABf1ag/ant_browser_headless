# 实例服务模式（ant-chrome serve）

一个 `ant-chrome` 进程管理多个浏览器实例。实例由实例目录中的 YAML 文件定义，每个实例有唯一的 `id` 和所属用户 `owner`，控制接口按 `id` 寻址。

这个模式不使用数据库、不使用启动码，也不创建图形界面。

## 启动

```bash
ant-chrome serve                                   # 实例目录 instances，接口端口 19876
ant-chrome serve --instances-dir /srv/ant/instances --http 19877 --api-key secret
```

| 参数 | 说明 |
| --- | --- |
| `--instances-dir <目录>` | 实例定义目录，默认 `instances`（相对应用根目录） |
| `--http <端口>` | 控制接口端口，默认 `19876` |
| `--api-key <密钥>` | 启用鉴权，请求需携带 `X-Ant-Api-Key` 头 |
| `--config <文件>`、`--set <路径=值>` | 与其他模式相同，用于覆盖全局配置 |

启动时的行为：

1. 读取 `config.yaml`，应用命令行覆盖。
2. 加载实例目录下全部 `*.yaml` / `*.yml` 文件，并做冲突检查。
3. 接管上次进程异常退出后仍在运行的浏览器（按用户数据目录匹配）。
4. 开始监听控制接口，并启动闲置回收。
5. 在后台依次启动 `autostart: true` 的实例。其余实例不会启动，等待接口调用或用户上线预热。

接口在自动启动之前就可以连接，因此服务刚启动时实例列表可能只有一部分实例处于 `running` 状态。

同一时间只能运行一个 `ant-chrome` 进程。`serve` 进程运行期间不要再启动图形界面或 `--headless`。

`serve` 的控制接口默认端口 `19876` 与本地接口（`launch_server.port`）的默认端口相同。同时运行时，用 `--http` 给其中一个指定其他端口。

## 实例定义

`instances/shop-a.yaml`：

```yaml
id: shop-a                    # 唯一标识，必填；字母、数字、下划线、连字符，长度 1-64
owner: user-1001              # 所属用户，必填
profileName: 店铺A
coreId: ""                    # 留空使用默认内核
userDataDir: ""               # 留空使用 data/<profileId>
proxyConfig: socks5://127.0.0.1:7890
cdp: true                     # false 时不分配调试端口
cdpPort: 0                    # 0 表示随机端口；指定固定端口时被占用会启动失败
headless: false               # true 时追加 --headless=new
autostart: false              # 服务启动时是否自动启动
warmupOnOnline: true          # 用户上线时是否预热
idleTimeout: 30m              # 无活动多久后暂停；0 表示不自动暂停
stopTimeout: 2h               # 暂停多久后停止；0 表示不自动停止
fingerprintArgs: []
launchArgs: []
startUrls: []
tags: [电商]
```

### 字段说明

| 字段 | 默认值 | 说明 |
| --- | --- | --- |
| `id` | 必填 | 控制接口用它寻址；同一 `id` 始终对应同一个用户数据目录 |
| `owner` | 必填 | 用于配额、预热和按用户查询；不能包含 `/`、`?`、`#` 和空白字符 |
| `userDataDir` | `data/<profileId>` | 相对路径相对于 `browser.user_data_root` |
| `proxyConfig` | 无 | 代理地址，例如 `socks5://127.0.0.1:1080`、`http://host:port`；`direct://` 表示直连 |
| `cdp` | `true` | `false` 时自动化工具无法连接这个实例 |
| `cdpPort` | `0` | 固定端口便于自动化工具直接连接 |
| `idleTimeout` | `30m` | 写法示例：`30m`、`2h`、`90s` |
| `stopTimeout` | `2h` | 同上 |

`fingerprintArgs` 留空时使用全局配置里的 `browser.default_fingerprint_args`，但其中的 `--fingerprint=` 种子会被替换成由实例 `id` 生成的值，这样每个实例的指纹互不相同，并且在重启后保持不变。

文件中出现未知的字段时，该文件会被拒绝并在日志中告警。

### 加载时的冲突检查

以下情况会拒绝一个实例并在日志中告警，其余实例照常加载：

- `id` 与另一个实例相同
- `userDataDir` 与另一个实例相同
- `--fingerprint=` 种子与另一个实例相同

## 控制接口

接口只监听 `127.0.0.1`。响应统一为 JSON：成功时带 `"ok": true`，失败时带 `"ok": false` 和 `"error"`。

```bash
BASE=http://127.0.0.1:19876
KEY='X-Ant-Api-Key: secret'      # 未设置 --api-key 时不需要

curl -s $BASE/api/health
curl -s $BASE/api/instances | head

# 创建实例：只写 YAML 文件，不启动
curl -s -X POST $BASE/api/instances -d '{"id":"shop-a","owner":"user-1001","proxyConfig":"direct://"}'

curl -s -X POST $BASE/api/instances/shop-a/start
curl -s -X POST $BASE/api/instances/shop-a/start -d '{"startUrls":["https://example.com"]}'
curl -s -X POST $BASE/api/instances/shop-a/pause
curl -s -X POST $BASE/api/instances/shop-a/resume
curl -s -X POST $BASE/api/instances/shop-a/stop
curl -s -X POST $BASE/api/instances/shop-a/restart
curl -s $BASE/api/instances/shop-a/logs

# 修改定义后让它生效：?restart=true 时立即重启
curl -s -X POST "$BASE/api/instances/shop-a/reload?restart=true"

# 更换指纹种子并重启
curl -s -X POST $BASE/api/instances/shop-a/reseed

# 删除实例；?purge=true 连用户数据目录一起删除（不可恢复）
curl -s -X DELETE $BASE/api/instances/shop-a
curl -s -X DELETE "$BASE/api/instances/shop-a?purge=true"

# 用户事件
curl -s -X POST $BASE/api/users/user-1001/online
curl -s -X POST $BASE/api/users/user-1001/offline
curl -s $BASE/api/users/user-1001/instances
```

### 接口一览

| 方法 | 路径 | 说明 |
| --- | --- | --- |
| `GET` | `/api/health` | 健康检查 |
| `GET` | `/api/instances` | 全部实例，含状态、pid、debugPort、lastActivityAt |
| `POST` | `/api/instances` | 创建实例（写 YAML，不启动） |
| `GET` | `/api/instances/{id}` | 实例详情 |
| `PUT` | `/api/instances/{id}` | 更新定义（重写 YAML，保留 `.bak` 备份） |
| `DELETE` | `/api/instances/{id}` | 先停止再删除定义文件 |
| `POST` | `/api/instances/{id}/start` | 启动；请求体可带 `launchArgs`、`startUrls`、`skipDefaultStartURLs`，只对本次启动生效 |
| `POST` | `/api/instances/{id}/stop` | 停止。先解除暂停，再请求浏览器正常退出，超时后强制结束 |
| `POST` | `/api/instances/{id}/restart` | 重启 |
| `POST` | `/api/instances/{id}/pause` | 暂停：冻结整棵进程树，保留内存中的状态 |
| `POST` | `/api/instances/{id}/resume` | 恢复 |
| `POST` | `/api/instances/{id}/reload` | 重新读取定义文件；`?restart=true` 时正在运行的实例立即重启 |
| `POST` | `/api/instances/{id}/reseed` | 更换指纹种子并重启 |
| `GET` | `/api/instances/{id}/logs` | 启动参数和最近的错误输出。`stderr` 是浏览器最近一次退出（启动失败或崩溃）前的最后几十行；实例运行中时为空 |
| `POST` | `/api/users/{owner}/online` | 用户上线，预热其 `warmupOnOnline` 实例 |
| `POST` | `/api/users/{owner}/offline` | 用户下线，其实例的闲置时限缩短为 5 分钟 |
| `GET` | `/api/users/{owner}/instances` | 该用户的实例 |

实例的状态：`stopped`、`running`、`paused`。

### 错误码

| 状态码 | 含义 |
| --- | --- |
| `400` | 请求体不是合法的 JSON、包含未知字段，或实例定义不合法 |
| `401` | 没有携带密钥，或密钥不正确 |
| `404` | 实例不存在 |
| `405` | 该路径不支持这个 HTTP 方法 |
| `409` | 实例已存在，或定义与其他实例冲突（用户数据目录、指纹种子重复） |
| `429` | 已达到运行数量上限 |
| `500` | 其他错误，`error` 字段中有说明 |

### 状态变化

```
stopped ──start──▶ running ──pause──▶ paused
   ▲                  │      ◀──resume──  │
   └───────stop────────┴──────────────────┘
```

- `start` 对已经在运行的实例不做任何事，可以重复调用。
- `stop` 对已经停止的实例不做任何事。停止不会删除定义文件和用户数据目录，下次 `start` 时登录状态仍然保留。
- 暂停中的实例在停止前会先被恢复。

## 闲置回收

服务每 30 秒扫描一次：

| 实例状态 | 条件 | 动作 |
| --- | --- | --- |
| `running` | 距最近一次活动超过 `idleTimeout` | 暂停（不占用 CPU，内存保留） |
| `paused` | 暂停时间超过 `stopTimeout` | 停止（释放内存） |

以下情况会记为一次活动：

- 调用该实例的控制接口（`/api/instances/{id}...`）
- 该用户的上线事件

暂停的实例恢复后，部分代理连接和长连接可能已被对端断开，页面可能需要刷新。

## 用户上线预热

`POST /api/users/{owner}/online` 会依次启动该用户尚未运行、且 `warmupOnOnline` 为 `true` 的实例，两个实例之间间隔约 1.5 秒。预热在后台进行，接口立即返回。

`offline` 不会立即停止实例：用户下线可能只是断网，所以只是把该用户实例的闲置时限缩短为 5 分钟，由闲置回收处理。

## 运行数量上限

在全局配置 `config.yaml` 的 `serve` 段设置：

```yaml
serve:
  max_running: 20          # 全部用户合计可同时运行的实例数
  max_running_per_user: 3  # 每个用户可同时运行的实例数
```

两项默认都是 `0`，表示不限制。达到上限后启动请求被拒绝，接口返回 `429`。

## 退出

收到 `SIGTERM` 或 `SIGINT` 时，服务按以下顺序退出：

1. 停止闲置回收，不再暂停或停止实例。
2. 恢复所有暂停中的实例。
3. 让每个浏览器正常退出；5 秒内没有退出的强制结束。
4. 停止代理内核，关闭控制接口。

再次启动时会接管上次没有正常退出的浏览器。

## 与方案 v5 的差异

| 方案内容 | 当前实现 |
| --- | --- |
| 独立的 `HeadlessApp` | 在现有的 `App` 上增加 `serve` 启动流程。启动实例依赖 `App` 内部的代理桥接和进程监控，复用它们可以不改动启动路径 |
| `profileId` 加载时随机生成 | 由 `id` 确定性地生成。随机的 `profileId` 会让每次重启后的用户数据目录都不一样，登录状态丢失 |
| `NoopProfileDAO` | 内存实现的 `MemoryProfileDAO`。浏览器管理器在没有存储时会写入 `config.yaml`，与“YAML 文件是唯一来源”冲突 |
| 活动信号：CDP 连接数、代理流量 | 目前只采集接口调用和用户心跳这两项。CDP 连接数和代理流量的采集尚未实现 |
| `maxRunningPerUser` | 已实现，配置项为 `serve.max_running_per_user` |
| `maxRunning` | 配置项为 `serve.max_running`。没有复用 `browser.max_concurrent_instances`：那项在启动路径里的含义是让启动请求排队等待，而这里需要的是直接拒绝 |
| 暂停实例的 CDP 透明唤醒、崩溃恢复快照、fsnotify 热加载 | 未实现 |
| 进程暂停、恢复 | 只支持 Linux / macOS。Windows 上 `pause`、`resume` 返回错误 |

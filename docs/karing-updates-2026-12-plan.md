# Karing 近期功能在 v2rayA 的落地方案

2026-12-11。对照 v2rayA `7c1a847a` 与 Karing 从 `47f97692` 到 `aa311b65`（`v1.2.27.3010`）的改动。三项首版功能已完成，下方保留原计划和工期估算。[上次 Karing 借鉴记录](karing-updates-2026-10.md)

## 实施与验证记录

| 功能 | 本地提交 | 已验证 |
| --- | --- | --- |
| 从连接创建分流规则 | `de6a1fc3`、`1d39f6c8` | 真实核心在 Lite、Redirect 和 TProxy 模式下按来源和入站分别转发。仅 UDP 规则的放行与阻断均用数据报实测。两个页面并发保存会提示冲突，重新载入可保留连接草稿。注入应用失败后，旧规则版本与实际出口都恢复。 |
| 历史流量 | `310145d4` | 关闭浏览器再传输数据，重新打开可见小时用量。跨两次主核心启动，写入的双向字节与核心计数一致，独立测速进程的字节未被计入。已验证 SQLite 写入失败重试、新旧备份恢复及旧数据库迁移。 |
| 订阅服务商公告 | `d9175df8` | 已验证响应头、正文、Base64、AGE、刷新撤回、换 URL 及无效公告保留旧值。在浏览器中确认多行公告和 HTML 标签按纯文本呈现。 |

在 1366×900 和 390×844 两种视口下走完了连接建规则、规则检测、历史流量开关、七天图表和订阅公告操作。手机导航修复后，可以通过「工具」进入连接监控。用例和复核入口见[真实核心分流测试](../service/server/service/routing_rules_linux_test.go)、[真实核心流量测试](../service/kernel/v2ray/api_traffic_integration_test.go)和[订阅公告测试](../service/server/service/subscription_announcement_test.go)。

服务端在 `service/` 通过 `go test -count=1 -tags with_gvisor ./...`，数据库、核心、服务和控制器相关包另通过 `-race`。前端在 `gui/` 通过 `yarn build` 与 `node --test tests/connectionEndpoint.test.mjs`。按秒加速回放 24 小时，SQLite 产生 24 条小时记录，共写入小时行 288 次。实体路由器连续运行 24 小时的磁盘占用与写入量仍待实测。[存储回放用例](../service/db/traffic_test.go)

## 交付顺序

| 顺序 | 用户得到什么 | 主要改动 | 单人开发与验证估算 |
| --- | --- | --- | --- |
| 1. 从连接创建分流规则 | 在连接列表看到走错出口的请求，可以当场建规则，用同一组条件检测，再用新连接验证 | Web 路由编辑器、设置校验、模板、规则检测 | 3～5 人日 |
| 2. 历史流量 | 在路由器或 NAS 上开启记录，第二天打开 Web 仍能看到每小时的上下行用量 | 服务端采样、SQLite 小时汇总、流量面板 | 3～5 人日 |
| 3. 订阅服务商公告 | 更新订阅后，在该订阅行直接看到维护或迁移通知 | 订阅响应解析、已有订阅元数据、Web 列表 | 1～2 人日 |
| 联调 | 旧配置升级、真实核心转发、备份恢复、桌面和窄屏页面均有验证记录 | 在临时配置目录使用已有测试设施 | 1～2 人日 |

第一项先交付。第二、三项相互独立，公告可以单独发布。预计合计 8～14 人日，假设现有定制核心、Web 构建和 Linux 集成测试环境可用。三项首版均计划使用当前核心已有的能力。

## 一、从连接记录创建分流规则

**用户操作。** 在「连接」中为一条记录选择「创建分流规则」。例如目标为 `tcp:video.example:443` 的连接，默认带入精确域名 `full:video.example`。用户可以勾选「仅此来源设备」「仅此入站」「仅此端口」「仅此网络」，再指定出站组。要让一台电视的全部流量走该组，可清除目标，仅保留电视的来源 IP。界面实时列出最终匹配条件和出站，保存前可调整优先级。现有「创建 DNS 规则」继续供域名记录选择。[现有连接操作](../gui/src/components/modalConnections.vue) · [Karing 的连接预填](https://github.com/KaringX/karing/blob/aa311b65/lib/screens/net_connections_screen.dart#L1362) · [Karing 的入站条件](https://github.com/KaringX/karing/blob/aa311b65/lib/screens/diversion_group_custom_edit_screen.dart#L374)

1. **复用连接事件。** 后端目前已提供 `source`、`dest`、`network`、`inbound` 和 `outbound`。用共用解析逻辑从两端地址取主机和端口，覆盖域名、IPv4、带方括号的 IPv6 及缺失字段。单个目标 IP 预填为 `/32` 或 `/128`。来源以核心实际观察到的地址为准，经过本机或上游代理时可能只能看到代理地址。无法解析的条件留空。出站用当前可选的用户组及 `direct`、`block`。日志中的内部节点标签无法唯一映射时，让用户选组。[连接事件模型](../service/kernel/v2ray/connlog.go) · [出站组接口](../service/server/controller/outbound.go)
2. **扩充可视规则。** 在 `RoutingRuleItem` 增加可选数组 `source` 和 `inboundTag`，已有 `domain`、`ip`、`port`、`network` 和 `outbound` 沿用原格式。首版来源支持 IPv4/IPv6 地址与 CIDR，入站可选实际用户入站以及已配置的自定义入站。不同条件须同时满足，同字段中的多个候选值可任选其一。保留已有规则中的域名表达式及 Geo 资源引用。服务端拒绝全空的新规则，并指出无效字段、行号和取值。规则仅有来源、入站或网络条件时也应进入核心模板。[设置模型](../service/db/configure/setting.go) · [校验入口](../service/db/configure/setting_validation.go) · [RoutingA 到核心字段的映射](../service/kernel/v2ray/template_routing.go)
3. **修复历史数据的特殊情况。** 现有编辑器能保存只填了 `network` 的规则，模板却会跳过它。升级后在编辑器标出这些旧项为「此前未生效」，用户明确启用后再下发。可用可选 `enabled` 区分旧值缺失和显式启用，其他有效旧规则缺省仍启用。尤其要覆盖旧配置里「所有 TCP → block」的情况，避免升级立即改变整机流量。[编辑器保存逻辑](../gui/src/components/modalRoutingRules.vue) · [模板过滤条件](../service/kernel/v2ray/template_routing.go)
4. **处理顺序和入站范围。** 新规则默认在用户规则末尾，保存前展示位置，可上移至需要覆盖的宽泛规则之前。保留内部 API、探测、节点直连和现有自动分组的路由优先级。当前「透明代理跟随规则端口」和 VMess 入站会扫描含 `rule-http` 的规则并扩展入站范围。调整生成顺序或限定扩展对象，使用户显式指定的 `rule-http` 只匹配它本身。空动态组沿用已有的阻断行为。[模板组装顺序](../service/kernel/v2ray/template_core.go) · [入站扩展和分组处理](../service/kernel/v2ray/template_routing.go)
5. **统一编辑和保存。** 从连接打开现有规则编辑器，传入一条未保存草稿，取消即丢弃。建议在现有鉴权组增加 `GET/PUT /api/routingRules`，只读写这张有序规则表。读取时返回规则内容版本，保存时校验打开时的版本。若另一页已调整顺序，保留草稿并提示重新载入。在现有设置锁内读取最新设置、替换规则并复用应用和失败回滚逻辑。原 `/api/setting` 收到省略规则的旧请求时保留库中值。已有扩展条件时，旧编辑器提交丢失字段的列表应返回冲突，避免把限定来源的规则改成全局规则。[现有设置写入](../service/server/controller/setting.go) · [应用和恢复](../service/server/service/setting.go)
6. **给出可复核的检测结果。** 为 `GET /api/detectRule` 增加可选单地址参数 `sourceIP`，复用现有 `inbound`、`domain`、`port`、`network`。设置页允许手填，连接页可带入实际值。结果展示命中序号、出站、原因。若更靠前的规则依赖未提供的来源或本地无法判定的资源，标注结果有待实测。核心停止时可保存规则，检测入口显示「启动后验证」。实际转发用保存后新建的连接验证。[检测控制器](../service/server/controller/ruleDetect.go) · [匹配逻辑](../service/server/service/ruleDetect.go)

**验收。** 用本地两个可区分的出口验证同一域名的两台来源设备分别走指定组和默认出口。同一设备走不同入站也能得到不同结果。覆盖纯 IPv6 目标、仅 UDP、宽窄规则调序、内部探测、透明跟随和 VMess 开启的组合。双页并发编辑必须报告冲突。注入配置应用失败后，重读设置和实际转发均回到先前规则。按字段取反、应用包名和 Wi-Fi 条件另行评估，首版的来源和入站筛选已经覆盖上述网关用例。

## 二、历史流量统计

**用户操作。** 在首页现有「流量」面板增加「近 24 小时」「近 7 天」视图，保留实时速率图。建议历史记录默认关闭，用户可在面板开启。开启后服务端独立记录，关闭浏览器仍可采样。关闭记录后停止新增，已记录的小时随保留期限到期。图表和汇总均标明是本机代理核心观察到的上下行字节。[实时面板](../gui/src/components/modalTraffic.vue) · [现有 60 点窗口](../gui/src/App.vue) · [Karing 历史记录页面](https://github.com/KaringX/karing/blob/aa311b65/lib/screens/statistics_records_screen.dart#L65)

| 设计点 | 首版约定 |
| --- | --- |
| 统计口径 | 复用正式主核心 `StatsService` 的入站累计字节和既有内部 API 排除规则。取相邻有效累计值之差。每秒速率经过取整，只用于实时显示。独立测速进程不参与。 |
| 时间窗口 | 使用 UTC 整点作为桶键，24 或 168 个小时桶均包含当前未结束的小时。Web 按浏览器本地时间标注。正常采样的跨整点增量按两侧时长分摊，余数归后一小时，保证两桶字节之和准确。 |
| 中断与空值 | 启用、主核心换代、计数回退或连续采样中断后，用首次有效读数重新建立基线。缺测区间在图中留空。有有效采样且零字节的时段显示 0。对部分采样的小时返回覆盖时长，避免把半小时流量误读为整小时。 |
| 持久化 | 主 SQLite 新增 `traffic_hourly(hour_start, upload_bytes, download_bytes, observed_ms)`，按小时主键更新。首版保留最近 168 桶，仅存汇总。域名、来源地址、进程和逐连接记录均不写入该表。 |
| 写入与查询 | 建议每 5 分钟、关闭记录和正常退出时批量提交。查询合并已提交行与内存中的最新小时值。5 分钟是正常写入条件下异常断电可能丢失的最近区间。 |

**后端实施。** 复用 `TrafficProducer` 已取得的计数。当前它在构建模板的 `SetAPI` 中创建，历史采样应绑定已启动的正式核心实例，在配置切换时交接，避免两个采集器重复记账。首次更新某个小时先读取已提交值，服务重启后从该值累加。由单写入者按小时覆盖写入最新合计，提交成功后才释放待写项。数据库忙时保留待写值重试，限制在七天窗口，统计写入和错误均不阻塞实时推送或代理转发。服务退出时先停止采样并等待最后一批提交，再关数据库。[现有计数与采样](../service/kernel/v2ray/api.go) · [采集器创建位置](../service/kernel/v2ray/template_api.go) · [退出顺序](../service/pre_run.go)

**接口和存储。** 建议新增鉴权接口 `GET /api/trafficHistory?range=24h|7d`，返回 `enabled`、`asOf`、`bucketSeconds`、按时间升序的 `buckets` 及区间上下行总量。桶含开始时间、上下行字节和覆盖毫秒数。用 `PUT /api/trafficHistory/settings` 保存 `enabled` 到独立的系统配置键，开关即时生效。定期和启动时清理过期桶。沿用已有建表和整库快照流程，旧备份恢复后自动创建空表，新备份包含截至快照时已提交的小时记录。历史采样写入不触发配置自动备份。[数据库初始化](../service/db/schema.go) · [快照](../service/server/service/backup.go) · [恢复入口](../service/server/service/webdav.go)

**验收。** 用可控计数器和时钟覆盖跨整点、零流量、采样失败、同一小时内重启且新计数大于旧值、SQLite 写入重试及重复提交，核对逐桶之和。再用真实主核心，关闭 Web 后传输固定数据，比较持久化增量和同一计数源的变化。重开页面、切换出站组、运行独立测速后复核。恢复新旧快照各一次。路由器或等效限额环境记录 24 小时内写入次数、表行数和数据库增长。按出站的统计放在下一轮，届时需核对负载均衡和前置代理是否重复计数。域名流量排行另需逐连接字节来源。[现有流量用例](../service/kernel/v2ray/api_traffic_test.go) · [当前连接日志字段](../service/kernel/v2ray/connlog.go)

## 三、按订阅显示服务商公告

**用户操作。** 某订阅有公告时，在备注和流量信息附近显示「服务商公告」。用户点开后阅读纯文本和该订阅名称，列表保持紧凑。项目全局公告继续使用现有入口和已读状态。[v2rayA 订阅列表](../gui/src/node.vue) · [Karing 公告入口](https://github.com/KaringX/karing/blob/aa311b65/lib/screens/my_profiles_screen.dart#L681)

**可实现的格式。** Karing 本地提交可确认公告随订阅刷新及展示。传输格式另外核对了 Happ 的公开文档，列有 HTTP 响应头 `Announce` 和节点列表正文注释 `#announce:` 两种载体，支持明文或带 `base64:` 前缀的文本。3x-ui 的订阅控制器也会发送 Base64 响应头。可据此构造公开、无账号的兼容测试夹具。[Happ 订阅公告说明](https://github.com/HappDev/happ_su/blob/main/dev-docs/app-management.md) · [3x-ui 订阅控制器](https://github.com/MHSanaei/3x-ui/blob/c9d25f2ae1c8fa51545e59ccf22fb9155c30fd7a/internal/sub/controller.go)

1. 在 `ResolveSubscriptionWithClient` 读取成功响应头，沿用已有的下载与解密流程。在 `parseProfile` 的节点列表分支识别公告注释，兼容整份列表外包 Base64 的情况。结构化配置继续由各自的解析器处理。首版约定响应头优先，其次取正文首条公告。只有显式 `base64:` 才解码一次，验证 UTF-8，清理控制字符并按 Unicode 字符限制展示到 200 字。公告解析失败只影响该项元数据，节点导入结果及跳过数仍按节点计算。[订阅响应](../service/server/service/subscription.go) · [格式分派](../service/server/service/profile_import.go)
2. 在现有 `SubscriptionExtra` 增加只读 JSON 字段 `announce`。初次导入和手动、定时刷新走同一套元数据处理。有效公告随本次节点事务一同提交。本次订阅成功且未提供公告或显式留空时清除旧值。同一订阅的公告有编码错误时保留上次有效值。下载、解密、节点解析或应用整笔失败时维持之前的记录。只有公告变化时不额外触发核心重载。[首次导入](../service/server/service/import.go) · [刷新、发布和回滚](../service/server/service/subscription.go) · [订阅数据模型](../service/db/configure/raw.go)
3. 普通备注或设置编辑以服务端保存的公告为准。更换订阅 URL 时清空原来源的公告，待新来源刷新后展示。由现有 `touch` 结果传给 Web，采用 Vue 文本插值，保留换行。删除订阅时公告随记录删除，升级后的旧记录默认无公告。[列表数据映射](../service/kernel/touch/touch.go)

**验收。** 用本地 HTTP 订阅服务分别返回明文头、中文 Base64 头、仅正文公告、头与正文冲突、空值、无效编码和超长多字节文本。验证初次导入、刷新撤回、刷新失败、改备注、换 URL，以及同名的两个订阅彼此独立。另测 AGE 订阅的解密路径，以及 HTML 标签原样显示为文字。验收时同时核对节点数、流量、到期时间和原有导入报告。

## 提交与发布验证

- **按功能拆提交。** 分流可先提交模型、兼容和模板测试，再提交编辑器与检测闭环。流量可先提交采集与数据库测试，再提交流量页。公告一次贯通下载、保存和展示。更新中英文界面文本，功能合入后再更新使用文档。
- **验证入口。** 在 `service/` 执行 `go test -tags with_gvisor ./...`，对数据库、采集器和设置并发路径加跑竞态检测。复用真实核心测试的本地 SOCKS 对端确认实际路由。Web 在 `gui/` 执行 `yarn build`，用浏览器走完三条操作路径，覆盖桌面和窄屏。[真实核心测试示例](../service/kernel/v2ray/template_groups_integration_test.go) · [订阅更新测试示例](../service/server/service/subscription_age_test.go)
- **升级与回退。** 用旧数据库升级，验证既有有效规则、旧订阅和历史空状态。服务端与配套 Web 一起发布。使用了来源、入站或停用开关后，回退旧服务端前应恢复升级前的规则快照，或删除依赖这些字段的规则。旧版本可能忽略限定条件或重新启用已停用的规则。历史记录开关可单独关闭。
- **后续立项。** Tailscale 需要设备授权与状态管理，按订阅切换 REALITY X25519MLKEM768 需要新旧对端样本验证。两项均有各自的验证条件，可独立排期。

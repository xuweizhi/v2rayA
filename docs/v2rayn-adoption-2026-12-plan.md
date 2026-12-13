# v2rayA 借鉴 v2rayN 的实施方案

2026-12-13 · 01～11 已在本地实施，未部署 · 开发基线 v2rayA `b3a96cce` / 参考 v2rayN `36e61618`

实际入口、支持范围、性能数据、已验证平台及升级回退步骤见[开发交付与验收记录](v2rayn-adoption-2026-12-delivery.md)。以下保留制定方案时的判断和工作量估算。第 6 节为独立候选项。

**建议先用 3～5 人日完成两个可独立发布的修复及其回归用例。** 自定义规则源返回空文件时保留旧版，订阅刷新后让延迟跟随真实节点。建议优先交付的新功能是「按地区建组」和「更新所选订阅并复测变化节点」。前者可独立提前，后者依赖可靠的节点匹配。

本文延续[上次分享链接、WireGuard 和独立测速方案](v2rayn-import-and-latency-plan.md)。一期到三期共 11 个开发任务。下文标为“现有”的行为以本地基线为准，新增字段、接口、默认值和工期均为建议，尚未上线。

## 1. 交付顺序与工作量

| 阶段 | 任务 | 用户可验收的结果 | 依赖 | 人日 |
| --- | --- | --- | --- | ---: |
| 一 | 01 规则下载校验 | 空文件、错误页面、损坏文件不会覆盖旧规则 | 可单发 | 1～2 |
| 一 | 02 延迟继承修复 | 同名不串值，改名不丢有效值，换配置清空旧值 | 可单发 | 2～3 |
| 一 | 03 规则预检与回滚 | 预检失败时原代理继续工作，启动失败可恢复 | 01 | 3～5 |
| 一 | 04 出站策略 | 可按新连接轮询或随机分配，保留最低延迟默认值 | 独立 | 1～2 |
| 二 | 05 按地区生成动态组 | 多选订阅、预览、一次创建，刷新后继续匹配 | 独立 | 3～5 |
| 二 | 06 批量更新订阅 | 按来源显示结果，支持取消、重连和部分成功 | 复用 02 的差异计算 | 3～5 |
| 二 | 07 增量 HTTP 复测 | 只测成功来源里新增或连接条件变化的节点 | 02、06 | 2～3 |
| 三 | 08 节点配置检查 | 导入和存量列表都能解释、筛选可疑配置 | 独立 | 2～3 |
| 三 | 09 UDP 通路实测 | 可分辨 HTTP 可用但 UDP 不通的节点 | 复用现有测速进程 | 3～5 |
| 三 | 10 出口 IP 查询 | 单节点和实际运行组可以分别查询出口 | 独立 | 1～2 |
| 三 | 11 JSON 节点迁移 | 先预览，再导入能完整转换的 Xray、sing-box 节点 | 复用 08 的提示 | 4～6 |

估算假设由一名熟悉项目的开发者实施，已有可运行的配套核心和 Linux 联调环境。每项含对应的单元、接口和页面测试。每期另计 1～2 人日做跨功能回归、升级与发布验证。**一期 8～14 人日，二期 9～15 人日，三期 11～18 人日，合计 28～47 人日。** 前两项的 3～5 人日已计入一期。若只安排前两期，含两轮联调共 17～29 人日。实机等待、新增协议映射和文末候选项未计入。

建议按任务分别提交，测试与改动放在一起。两条主要依赖关系为 `01 下载校验 → 03 预检与回滚`、`02 节点匹配 → 06 批量更新 → 07 增量复测`。04、05 可独立提前。保留原有定时刷新、动态出站、导入和测速接口。

## 2. 一期 · 先保住现有规则和测速结果

### 01　拒绝无效的规则下载

**基线。** 自定义下载返回 HTTP 200、正文 0 字节时，`UpdateLocalGFWListByCustomLink` 返回成功，原 `LoyalsoldierSite.dat` 被替换为 0 字节。默认下载已有 SHA-256 检查。首版保护对象是这个文件，`geoip.dat` 和其他资源分开评估。

1. 将默认和自定义来源接入同一条“下载到候选文件、校验、提交”路径。保留默认来源的 SHA-256 检查。候选文件用目标目录下唯一的临时名，限制下载大小和时间，流式写盘并检查实际字节数、关闭错误。失败或取消清理本次临时文件。下载日志去掉用户信息和查询参数。
2. 按 GeoSite 数据格式解析候选内容，要求至少一组有效域名数据。用截断文件、HTML、空 protobuf、错误类型数据和合法小文件分别测试。仅凭状态码、扩展名或文件大小无法判定成功。低内存设备避免同时保留两份完整解码对象。
3. 手动更新、启动时更新和定时更新共用同一个资源更新入口，删除与写入互斥。网络下载期间不占用节点成员锁。验证失败不改目标内容、修改时间和版本显示，不请求重载。首次下载失败时，正式路径不留下文件。

**验收。** 在临时目录记录旧文件摘要及运行中核心 PID。模拟异常正文、校验和不符、写盘失败、两个更新请求竞争。旧文件可读，版本保持原值，原长连接连续。合法文件只提交一次。首个修复可先合并，03 再覆盖“候选有效但运行失败”。

[规则下载](../service/kernel/v2ray/asset/dat/gfwlist.go) · [资源定位与下载](../service/kernel/v2ray/asset/asset.go) · [手动入口](../service/server/controller/gfwlist.go) · [定时入口](../service/pre_update.go) · [更新弹窗](../gui/src/components/modalUpdateGfwList.vue) · [v2rayN 的文件事务](https://github.com/2dust/v2rayN/blob/36e616180065c2c454d8bc694f2f6f5f8dbbb438/v2rayN/v2rayN.WebAPI/Services/GeoFilesUpdateTransaction.cs)

### 02　统一测速写回、刷新继承和差异计算

**基线。** `saveProbeResults` 写回前会重定位节点并校验后端。`updateSubscription` 却从 `oldNameLatency` 按名称取旧值。数据库还会沿用排序位置对应的服务器行。订阅内的行号、服务器行 ID 和备注都不足以单独标识一个连接。

1. 提取共同的连接配置规范化函数。去掉纯显示字段 `name`、`ps`、`pm_name`，保留协议、地址、端口、凭据、传输、TLS 及会影响连接的其他字段。数据库旧行与新解析对象走同一序列化规则，处理键顺序、空值和默认值。比较所用凭据和指纹只在服务端内存中存在，不进日志、进度接口或 Web。
2. 在同一 `SubscriptionRaw.DatabaseID` 下，对新旧两侧分别建立“配置指纹 → 候选列表”。先按唯一配置配对，再比较有效节点 DNS 和实际后端。先把下载得到的 `ProviderNodeDNS` 放入候选 `Extra` 再算 `EffectiveNodeDNS()`，避免拿旧 DNS 和自身比较。多对一或一对多的匹配标记为歧义，跳过继承及自动复测。对大订阅用索引计数，避免新旧列表逐对比较。
3. 保留 `ServerRaw.Latency` 和 Web 的 `pingLatency`。在现有 `config_json` 里增设可选 `latencyMeta`，记录测量类型、实际后端、时间、使用默认或自定义目标，不保存目标 URL。新结果和元数据在同一事务写回。旧库无元数据的数值在配置唯一、有效 DNS 不变时仅标为历史值，不能当成本次验证成功。确认条件变化或无法可靠匹配时清空。编辑节点、修改有效 DNS、切换后端也要使旧结果失效。TCP 拨号结果、HTTP 延迟、核心实时选路观察值保持各自含义。
4. 单独返回变更摘要供 06、07 使用。对未配对项，双方都唯一的同名记录可在摘要中标记“配置变化”，不能据此继承延迟。无法推断一一关系的替换按移除和新增分别展示。连接保持、`Retained`、收藏、禁用、移除继续走原逻辑，不改变按名称保存的用户偏好。

| 用例 | 当前隔离测试结果 | 交付后的断言 |
| --- | --- | --- |
| 两地址同名 HK，旧值 21、92 ms | 刷新后都是 92 ms | 各保留自己的 21、92 ms，反转顺序后仍正确 |
| 同一连接从 HK 改名 HK-01 | 旧值消失 | 有效值保留，不计入新增 |
| HK 换地址，或原地址换密钥 | 换地址后仍显示 21 ms | 清空旧值，列入复测，明文密钥不出现在摘要 |
| 重复配置、跨订阅同配置、有效 DNS 或后端改变 | 需补回归 | 不跨源继承，歧义不写回，条件变化清空 |
| 只更新公告、流量，或换序且连接不变 | 换序对照正常 | 不产生复测请求，保留手动标记 |

[订阅刷新与回滚](../service/server/service/subscription.go) · [测速目标与写回](../service/server/service/latency_targets.go) · [节点数据](../service/db/configure/raw.go) · [位置复用](../service/db/listOp.go) · [原有并发用例](../service/server/service/latency_targets_test.go)

### 03　用候选规则预检，启动失败时恢复

**提交次序。** 下载并校验 → 生成候选配置 → 核心预检 → 记录原状态并替换 → 按需重载 → 确认就绪 → 清理备份。任一步失败都向 Web 返回失败阶段和恢复结果。

- **明确受影响范围。** 检查实际生效的引用。GFWList 模式涉及 `gfw`、`greatfire`，白名单模式可能用 `geolocation-!cn`，还应覆盖用户规则和配置片段中的外部引用。停用的规则不应要求文件包含无关分类。首次安装要让模板构建器看到候选文件，避免沿用“文件不存在”的旧分支。
- **在旧进程运行时验证。** 向模板构建和核心命令构造器传入显式资源视图。独立临时目录中以正式文件名放置候选数据，其他需要的资源只读引用。私有配置权限限制为进程用户可读写。使用相同的核心、工作目录语义和 `--confdir` 片段运行 `run -test`，仅子进程使用候选 `XRAY_LOCATION_ASSET`。预检不改全局环境、XDG 运行目录链接、正式配置、主监听、统计采集或系统钩子，临时模板和进程必须回收。
- **串行提交。** 由服务层协调资源更新与配置发布，避免底层资源包反向依赖服务层。下载、预检后先核对配置版本、运行代次和文件状态，已变化就重新构建或报冲突。正式替换与重载复用现有发布锁和核心生命周期顺序。备份上一次可用文件、修改时间、必要配置和原运行状态。候选替换采用同一文件系统的原子操作，分别覆盖普通文件、运行目录链接和 Windows 替换语义。
- **完成与恢复。** 未运行时只校验可验证的部分并更新资源，不主动拉起代理。运行中且使用该资源时才重载。检查本次启动的进程仍存活、API 可达，启用内置 DNS 时再做本地就绪检查。失败时恢复旧资源与配置，按原状态恢复服务。首次安装失败则移除本次新增文件。回滚也失败时留下可用备份并显示两次错误，避免反复重启。用小型提交状态文件标记替换到确认之间的窗口，异常退出后在下次启动前恢复未完成的替换。

**验收。** 缺少引用条目、错误片段、预检超时均应在停止旧核心前失败，原 PID 和连接不变。预检通过后模拟端口占用、DNS 启动失败及替换后进程中断，解除故障后检查文件摘要和新连接实际出口均恢复。真实重载可以中断已有连接，不能承诺无损切换。当前核心的 `-test` 在正式监听和 DNS 模块启动前返回，本地错误类型的 `dns_module` 仍返回 0，因此需要两层验证。

[模板选用规则](../service/kernel/v2ray/template_routing.go) · [命令、资源与就绪检查](../service/kernel/v2ray/process.go) · [旧核心停止位置](../service/kernel/v2ray/processManager.go) · [核心预检边界](../core/main/run.go) · [v2rayN 启动前检查](https://github.com/2dust/v2rayN/blob/36e616180065c2c454d8bc694f2f6f5f8dbbb438/v2rayN/v2rayN.WebAPI/Services/CoreLaunchPreflight.cs)

### 04　开放轮询与随机

- `OutboundSetting.type` 允许 `leastping`、`roundRobin`、`random`，读入时兼容旧大小写，写入时统一拼写。缺省继续取最低延迟，未知的新值返回字段错误。复用 `GET/PUT /api/outbound` 和现有保存失败恢复流程。只在最低延迟模式校验并显示探测参数，切换模式保留原 URL 与间隔。
- 出站设置给出“每个新连接重新选择，可能选中不可用节点”的提示。轮询和随机组不显示固定的“当前最快节点”，切换后清理旧观察标记。组内仅有一个节点时继续使用该节点。自动组没有可用成员时继续阻断，避免落到其他出口。
- 用正式 `NewTemplate` 和两个本地 SOCKS 出口验证。在负载均衡入口关闭连接复用，轮询 24 次应交替且各 12 次。随机验证每次只走候选组内一个成员，记录分布，不以固定比例判定成功。一个出口拒绝握手时，当前轮询 6 次中 3 次失败，界面不得暗示会自动容错。补测切换、重启、前置代理、不同组共享节点和旧客户端保存。

`leastLoad` 无观测器时最小配置预检失败，补 `multiObservatory` 后只验证了预检。v2rayN 的 Xray `Fallback` 也映射为带参数的 `leastLoad`。最低负载和严格主备切换分别列为后续功能。

[出站模型](../service/db/configure/outbound.go) · [保存校验](../service/db/configure/configure.go) · [核心模板](../service/kernel/v2ray/template_api.go) · [出站弹窗](../gui/src/components/modalOutboundSetting.vue) · [节点标记](../gui/src/node.vue) · [v2rayN 策略映射](https://github.com/2dust/v2rayN/blob/36e616180065c2c454d8bc694f2f6f5f8dbbb438/v2rayN/ServiceLib/Services/CoreConfig/V2ray/V2rayBalancerService.cs)

## 3. 二期 · 减少维护多个订阅的重复操作

### 05　按地区批量生成动态出站组

**交互。** 在订阅勾选栏加入「按地区建组」。选择来源后列出地区、数量、示例节点和冲突，展开查看未命中、多重命中和被排除的条目。仅为有成员且没有冲突的地区默认勾选。确认时显示将新增的名称，已有同名组保留原样。地区来自节点标签，实际出口另用 10 查询。

1. 服务端维护版本化预设，首版覆盖 v2rayN 的 17 个地区。支持中英文名、旗帜、常用缩写及 `HK01` 一类编号。把“到期、剩余、重置”等提示行排除与地区命中拆成两次匹配。Go 正则不接受原 .NET 的 `(?!...)`。为 `OutboundMemberRule` 增加可选 `excludePattern`，保存实际包含、排除表达式和来源 ID，后续预设升级不静默改变已建组。
2. 抽取可以预览未创建组的只读函数。现有 `PreviewOutboundMembers` 要求组名已存在，批量预览直接复用下层匹配器。预览、提交、订阅刷新和手动编辑均先应用已有禁用、移除及 `Retained` 排除，再做两步匹配。保留已有成员规则的缺省行为。示例名单有上限，统计覆盖全部节点。
3. 预览返回版本，确认时锁内重算并校验选中来源、预设版本、当前有效成员和组名冲突。版本变化让用户重新预览。单个 SQLite 事务插入 `outbound_names`、各组设置和初始 `connectedServers`，成功批次在运行时最多重载一次。失败时撤回本次新增的组名、设置及成员，恢复原运行状态，不调用多次单组新增接口。成功后不切换当前出站。
4. 首次空组不创建。后续刷新零命中时，沿用现有 `effectiveMembers` 规则，保留仍启用的旧成员并在预览中说明。确无成员时阻断。界面编辑时显示排除条件，旧客户端漏传已有排除条件时保留或提示版本冲突，显式清空才能删除。

**验收。** `香港01`、`HK 02`、`🇭🇰-03`、`Hong Kong 4` 命中四条，`HK 到期信息` 排除。`印度尼西亚` 不误入印度组，`HK → JP` 可列为双重匹配。覆盖重复提交、预览后删除来源、同名大小写冲突、刷新换节点、已禁用节点、已有手工组和注入重载失败。失败后不应残留孤立的组名或成员键。

[规则计算与预览](../service/server/service/outbound_members.go) · [建组与校验](../service/db/configure/configure.go) · [数据库事务](../service/db/listOp.go) · [动态成员回归](../service/server/service/outbound_members_test.go) · [v2rayN 地区分组](https://github.com/2dust/v2rayN/blob/36e616180065c2c454d8bc694f2f6f5f8dbbb438/v2rayN/ServiceLib/Handler/Data/ConfigDbHandler.cs#L1274-L1358)

### 06　批量更新并按来源显示进度

**交互。** 订阅页新增「更新所选」，默认只更新。显示每个来源的进度、增减、保留数量和精简错误。刷新页面可回到当前任务，完成后可单独重试失败来源。现有单行更新、启动更新、定时更新继续可用。

1. 在 `touch.Subscription` 增加只读 `sourceID`，取自 `DatabaseID`，保留原来的 `id`、`Which.ID/Sub` 位置语义。去重后按请求顺序执行，每轮以数据库 ID 重查来源。来源在排队时被删除、替换地址或修改下载策略，报告已变更，不更新新占据该行的订阅。
2. 拆出带 `context.Context` 的单源刷新函数，显式区分手动和定时触发。下载继续使用现有 UA、X-HWID、代理策略、解密、过滤、公告、流量和 DNS 逻辑，取消信号传到 HTTP 请求和回退重试。手动批量忽略定时间隔，不触发定时专用的 `AutoSelect` 或主动启动已停止的核心。
3. 每实例先允许一个手动批量任务，内部串行。单行、定时和批量入口共享按来源互斥，同源冲突提示忙或跳过本轮。保留定时器现有的不同来源并发上限。网络等待时释放 `membershipMu`，发布前复核 ID、下载输入和节点快照。如果期间只发生测速写回，按 02 的身份条件合并最新值。下载输入或连接配置被改动时拒绝覆盖并提示重试。避免用控制器全局 `updating` 覆盖整个任务时长。
4. 按来源调用现有 `publishSubscriptionMembers`，把节点、元数据、受影响组和需要的重载视为一个提交单位。失败只回滚该来源，继续下一项。成功后才累计差异。仅元数据变化无需重载。多来源可能多次影响运行配置，首版如实显示重载次数，不承诺整批只重载一次。
5. 任务由服务生命周期管理。关页不取消，显式取消停止后续下载和测速，已经进入提交或恢复的来源先完成该步骤。服务退出、数据库恢复前停止接单，取消并等待任务，再关闭数据库。只在内存保留活动任务、近期摘要及重试所需的候选标识，已结束的任务建议最多保留 10 份，30 分钟后过期。服务重启后读最新订阅列表，不自动重放旧任务。

[手动入口与忙状态](../service/server/controller/subscription.go) · [下载客户端](../service/common/httpClient/httpGetUsingSpecificClient.go) · [订阅状态](../service/kernel/touch/touch.go) · [定时逻辑](../service/pre_update.go) · [退出顺序](../service/pre_run.go) · [v2rayN 多订阅更新](https://github.com/2dust/v2rayN/blob/36e616180065c2c454d8bc694f2f6f5f8dbbb438/v2rayN/ServiceLib/Handler/SubscriptionWorkflowHandler.cs)

### 07　只复测需要的节点

- 仅当用户选择「更新后复测变化节点」时启动。等全部来源完成后，将 02 产生的新增和配置变化项合并成一轮。仅改名、换序、未变化、失败来源、禁用、临时保留和歧义项不入队。不因旧延迟为空就全量测速。实际 DNS 或后端变化单列说明，可能使整组都需要复测。
- 保存预期身份，启动测速时重新定位并在同一快照内核对，不能把下载阶段的行号原样交给测速入口。提取 `TestHttpLatencyContext` 内的共用执行函数，沿用现有单实例互斥、按 DNS 策略分批、每批上限 32、单节点 8 秒、默认 HTTP 测试地址和独立核心。如果用户正在手动测速，保留更新成果，显示“测速忙，未复测”。有效期内允许只重试复测，无需重新下载。
- 进度区分“探测已完成”和“结果已保存”。整轮结束时复核身份、有效 DNS、后端并提交。途中取消不写入这轮的部分结果，已提交的订阅更新不撤回。节点探测失败记录原因，不自动删除。Web 重新读取当前列表，按延迟排序仅影响视图。

**联合验收。** 选择 A、B、C 三个来源。A 增加一个节点、一个同名换密钥、一个仅改名，B 返回 503，C 只有公告变化。预期 A 复测两个、B 保留原节点、C 刷新公告且零复测，任务显示部分成功。另在下载中删除前一行、测速时换后端、提交时取消、浏览器断开重连、测速被占用和重载失败时各跑一轮。仅测速期间主核心 PID、正式配置摘要和既有长连接应保持不变。

[HTTP 测速](../service/server/service/latency.go) · [独立核心](../service/kernel/v2ray/probe.go) · [真实核心用例](../service/server/service/latency_recovery_linux_test.go) · [Web 操作](../gui/src/node.vue)

### 二期接口约定

现有 Web 请求默认超时 60 秒，批量更新采用“提交任务、短轮询、显式取消”。新增入口放在现有鉴权路由内，遵循 `code / message / data` 包装。下表只列业务数据。任务 ID 使用不可预测的标识，查询和取消校验访问权限。预览及进度只返回名称、计数、必要的 ID 和脱敏原因。

| 建议接口 | 请求要点 | 返回及异常约定 |
| --- | --- | --- |
| `POST /api/outboundRegionPreview` | `subscriptionIDs`、可选名称前缀 | `revision`、各地区代码和候选组名、命中数、示例、冲突、未匹配及多重匹配统计。预览不写库 |
| `POST /api/outboundRegionGroups` | 相同来源与前缀、勾选的 `regions`、`revision` | `created`、`skipped`。服务端用预设重算，预览已过期则整批不写并返回 `preview_changed` |
| `POST /api/subscriptionUpdates` | `subscriptionIDs`、`probeMode=none/changed`、一次操作复用的 `requestKey` | 立即返回 `jobID`。同键同内容返回原任务，同键不同内容拒绝，已有其他批次返回 `busy` |
| `GET /api/subscriptionUpdates` | 重开页面查询当前任务 | 只返回有权限查看的活动任务与近期摘要 |
| `GET /api/subscriptionUpdates/:id` | 页面可见时建议每 2 秒查询，结束即停止 | `state`、`sources[]`、`probe`、`reloadCount`。历史已过期时提示重新读取订阅 |
| `POST /api/subscriptionUpdates/:id/retryProbe` | 对仍有效且已结束的任务重试未完成复测 | 重新核对候选身份。已改配的节点跳过，过期则提示重新选择。同一时刻只能启动一轮 |
| `DELETE /api/subscriptionUpdates/:id` | 取消任务，重复调用安全 | 先置 `cancelling`，等待当前提交或恢复结束，返回最终摘要 |

任务阶段为 `queued → updating → probing`，纯更新跳过 `probing`。终态用 `succeeded`、`partial`、`failed`、`cancelled`。每个来源包括 `sourceID`、阶段、`added`、`changed`、`removed`、`retained`、`skipped` 及错误原因。`removed` 表示本次不再由来源提供，`retained` 单列其中因连接保留的数量，避免重复计数。测速进度分别给出计划、完成、成功、失败、写回和跳过数量，未写回不算已保存。`partial` 必须能定位到失败来源或未完成步骤。若用户取消时已有部分来源成功，则终态为 `cancelled`，同时列出已提交来源。

[鉴权路由](../service/server/router/index.go) · [现有响应约定](../service/common/response.go) · [Web 超时与请求 ID](../gui/src/plugins/axios.js)

## 4. 三期 · 节点检查、网络诊断和迁移

### 08　节点配置提示

将导入报告的 `ImportWarning` 扩展为可选的条目序号、原因码、字段和严重程度。导入、编辑预览和存量检查复用同一个纯函数，按节点实际后端生成的出站参数判断，不启动核心或发网络请求。第一版覆盖可明确判断的未启用传输加密、跳过证书校验。区分内网、VLESS 额外加密、使用 TLS/REALITY 以及无法检查的插件。无法判断显示“未检查”，不自动禁用或删除。

节点页增加「检查配置」和按原因筛选，允许跳转编辑、手动禁用。建议 `POST /api/nodeChecks` 按当前选择或订阅分页返回结论，结果不含链接和凭据。复用现有节点编辑、禁用操作，展示结果与操作之间若列表已变，要刷新后重新确认。

**验收。** 使用示例域名和虚构凭据。`security=none&encryption=none` 的公网形式 VLESS 样例给出具体提示，原生 Trojan 即使链接省略安全参数，只要实际生成 TLS 就不能误报。另测内网、加密 VLESS、证书校验开关、无法解析插件、纯提示且成功导入。提示文本按纯文本显示。

[导入报告](../service/server/service/profile_import.go) · [VLESS 配置](../service/kernel/serverObj/v2ray.go) · [Trojan 配置](../service/kernel/serverObj/trojan.go) · [v2rayN 检查器](https://github.com/2dust/v2rayN/blob/36e616180065c2c454d8bc694f2f6f5f8dbbb438/v2rayN/ServiceLib/Handler/Builder/InsecureNodeChecker.cs)

### 09　独立 UDP 测试

当前普通 DNS 查询经代理会使用 TCP，独立 HTTP 测速的 SOCKS 入口也关闭了 UDP。新增 `POST /api/udpLatency`，第一版针对选中节点发一次带事务 ID 的 UDP DNS 查询。测试按钮显示测试目标、响应时间及通过、超时、不支持、响应无效或取消。结果单独显示，不覆盖 HTTP 延迟，原诊断页注明已有查询所用的实际传输协议。

- 在 `RunProbeBatch` 增加显式 UDP 测试模式。仅此模式为回环入站开启 UDP，配对预留同端口 TCP 和 UDP，任一抢占都整对重选。使用 SOCKS5 UDP 关联发送，维持控制连接，核对返回目标、DNS 事务 ID、问题、响应码与有效答案。禁止将 TCP 回退或直连结果计入 UDP 成功。
- 复用现有节点快照、订阅 DNS、独立核心和取消清理。与 HTTP 测速共享临时核心并发预算，界面按批提交大列表，单次请求受超时限制。默认不作为订阅刷新的一部分。

**验收。** 本地对端对照 TCP 成功且 UDP 丢包、有效 UDP、错误 ID、无关答案、协议不支持、端口争用、取消后重测。验证数据报确实经过指定节点，主代理停止时仍可测，完成后临时端口可重绑，主代理运行时原连接持续传输。

[测速入站](../service/kernel/v2ray/template_outbound.go) · [进程与端口](../service/kernel/v2ray/probe.go) · [DNS 报文校验](../service/server/service/dnsProbe.go) · [v2rayN UDP 测试](https://github.com/2dust/v2rayN/blob/36e616180065c2c454d8bc694f2f6f5f8dbbb438/v2rayN/ServiceLib.UdpTest/UdpTestService.cs)

### 10　按需查询实际出口

建议 `POST /api/exitIP` 一次接收一个单节点或一个运行中的出站组，二者互斥。单节点复用独立核心。组查询复用 `dnsProbeRoute` 使用的本地 `ProbePorts` 和 `ProbePaths`，包含前置代理。组未连接、正在换代或核心已停时明确失败，不能回退到直连。查询结果包含出口 IP、可选地区、路径和时间，轮询与随机组标注“仅代表本次连接”。

仅在用户点击后访问明确展示的查询服务。默认关闭自动查询。使用服务端配置的 HTTPS 查询端点、限定超时与返回大小，校验 IPv4/IPv6，地区不可用时只显示 IP。不将用户凭据发送给查询服务，不把结果默认写入日志、备份或诊断报告。

**验收。** 用本地可区分的响应端和代理计数器验证单节点、组、前置代理三条路径。覆盖停止、换代、超时、无效响应和 IPv6。未点击查询时没有请求。测试无需依赖公网服务。

[现有分组入口](../service/kernel/v2ray/template_groups.go) · [代理拨号](../service/server/service/dnsProbe.go) · [诊断面板](../gui/src/components/modalDiagnose.vue) · [v2rayN 查询路径](https://github.com/2dust/v2rayN/blob/36e616180065c2c454d8bc694f2f6f5f8dbbb438/v2rayN/ServiceLib/Services/SpeedtestService.cs#L491-L519)

### 11　从 Xray 和 sing-box JSON 提取可编辑节点

**先限定入口。** 用户在文件或粘贴导入中主动选择「提取 JSON 出站」。现有 `parseProfile` 同时用于订阅和本地内容。新增独立转换入口，默认解析、远程订阅、单节点编辑和 SIP008 均保持原行为。第一版只支持能无损表达的 SOCKS5 和 Shadowsocks 子集，后续按协议补 VLESS 和 Trojan。

1. `POST /api/importPreview` 接收本地文本和显式模式，限定输入大小、条目数及嵌套深度。按 `protocol/settings` 或 `type/server/server_port` 识别条目。返回原序号、标签、协议、可导入状态、提示和跳过原因。预览时不写库、不启动进程、不记录正文。
2. 转换为原生 `serverObj`，复用出站校验与 08。直连、阻断、选择器、DNS、链式依赖、无法保真的多服务器或认证、传输、插件字段逐条跳过。严禁静默丢弃关键字段后导入。外部监听、脚本、DNS、路由和完整核心配置均不生效。
3. `POST /api/import` 在显式内容模式增加 `format` 和 `selectedIndexes`。确认时重交原文、所选序号与预览版本，服务端重算后批量写入，成功后按原有策略备份一次。空选择、预览过期、选中项无效或数据库写入失败时不产生半批记录。支持预览后只选可转换项导入。

**验收。** 两种来源各覆盖无认证、用户名密码、特殊字符、IPv6、受支持和不受支持的加密方式、混合有效与无效出站。检查“预览 → 导入 → 数据库重读 → 编辑保存 → 导出重读 → 核心配置”关键字段一致。补测全无效不写库、原有订阅拒绝整份 JSON、SIP008 和 Clash YAML 仍正常。

[导入分支](../service/server/service/import.go) · [格式识别](../service/server/service/profile_import.go) · [已有负例](../service/server/service/profile_import_test.go) · [导入界面](../gui/src/components/modalImport.vue) · [Xray 参考](https://github.com/2dust/v2rayN/blob/36e616180065c2c454d8bc694f2f6f5f8dbbb438/v2rayN/ServiceLib/Handler/Fmt/V2rayFmt.cs) · [sing-box 参考](https://github.com/2dust/v2rayN/blob/36e616180065c2c454d8bc694f2f6f5f8dbbb438/v2rayN/ServiceLib/Handler/Fmt/SingboxFmt.cs)

## 5. 发布、验证和回退

### 基线与复核命令

**制定方案时的基线。** 在 Linux 上对 v2rayA `b3a96cce` 运行下方命令，3 个前端测试、Web 生产构建、Go 全包测试、指定包的竞态检测和 `TestPreProxyWithRealCore` 均通过。构建提示浏览器兼容数据较旧，部分压缩前的 JS 分块超过 500 kB。新增功能与网络命名空间的实际测试结果见[验收记录](v2rayn-adoption-2026-12-delivery.md)，路由器实机仍待验证。

另外重跑了上一轮隔离复现包，13 个仓库已有测试、6 个临时顶层用例和 8 组核心预检结果符合基线。其中部分临时用例专门断言当前异常行为。实施时应将样例转成项目回归测试，先让“保留旧文件”“分别保留延迟”等正确断言在旧版失败，再验证新版通过。

[Web 路由模块](../service/server/router/index.go) 用 `go:embed web` 嵌入前端页面。干净源码缺少该目录时，直接运行 Go 全包测试会失败。以下命令按[项目构建脚本](../build.sh)的目录约定，在临时副本先生成 Web 资源，随后执行全包、竞态与本地核心测试。需要网络命名空间的用例另列。

```bash
# 在仓库根目录使用 Bash，需已安装前端和 Go 依赖以及同版本配套核心
(
  set -euo pipefail
  core="$PWD/v2raya_core"
  test -x "$core"
  work="$(mktemp -d)"
  trap 'rm -rf -- "$work"' EXIT
  work="$(cd "$work" && pwd -P)"
  tar --exclude=service/server/router/web -cf - service | tar -C "$work" -xf -
  (
    cd gui
    node --test tests/*.test.mjs
    OUTPUT_DIR="$work/service/server/router/web" yarn build
  )
  cd "$work/service"
  test -s server/router/web/index.html
  unset V2RAYA_NETNS_TEST_CORE V2RAYA_NETNS_TEST_MODE V2RAYA_TEST_CORE
  export V2RAYA_CONFIG="$work/config"
  mkdir -p "$V2RAYA_CONFIG"
  go test -count=1 -tags with_gvisor ./...
  go test -count=1 -race -tags with_gvisor ./db/... ./server/service ./server/controller ./kernel/v2ray/...
  V2RAYA_TEST_CORE="$core" go test -count=1 -v -tags with_gvisor ./kernel/v2ray -run '^TestPreProxyWithRealCore$'
)
```

- **真实转发。** 扩展[分组核心测试](../service/kernel/v2ray/template_groups_integration_test.go)、[独立测速测试](../service/server/service/latency_recovery_linux_test.go)和[路由核心测试](../service/server/service/routing_rules_linux_test.go)。在隔离 Linux 网络及挂载命名空间内设置 `V2RAYA_NETNS_TEST_CORE`、`XRAY_LOCATION_ASSET`，将 `V2RAYA_NETNS_TEST_MODE` 分别设为空值、`redirect` 和 `tproxy`，运行 `TestIndependentLatencyCore` 与 `TestRoutingRulesWithMainCore`。实际具备 TUN 条件时补 TinyTun。记录主 PID、正式配置摘要、出口计数、临时端口与回收结果。
- **Web。** 在 1366×900 和 390×844 走通选择、预览、取消、并发冲突、断线重连、部分失败和重复提交。补齐[现有语言文件](../gui/src/locales)的新增文案或有效回退。确认提示、可复制摘要和日志不含节点密钥、完整链接及订阅令牌。
- **负载。** 以 100、1,000、10,000 个合成节点对照旧版，记录地区预览耗时、刷新峰值内存、持锁时长、SQL 次数、重载次数和实际复测节点数。只改公告时复测和重载都应为零。大列表预览不返回整份节点配置。路由器内存不足时先降低并发或批大小，再决定默认值。
- **升级与回退。** 以旧库、旧备份、新备份各跑一次。升级前保存数据库快照、实际规则文件和配置片段，数据库备份不能替代规则文件副本。新增元数据用可选 JSON 字段，空值保持旧行为。恢复数据库前停止相关后台任务。回退旧版前检查新策略和排除条件，必要时将策略调回最低延迟、把依赖新排除条件的组冻结为手工成员。优先回退程序及有影响的配置，避免整库恢复抹去后续无关修改。回退后用新连接复核出口和 DNS。

### 各期发布条件

| 阶段 | 发布前核对的结果 | 暂停发布的情形 |
| --- | --- | --- |
| 一 | 同名和改名回归、无效资源拒绝、启动失败恢复、两出口实测 | 有效规则丢失、错误出口、跨节点写延迟、停止状态被改变 |
| 二 | 预览与发布一致、批量部分成功、取消与重连、并发修改不串来源 | 同名组被覆盖、出现半批建组、错误订阅被更新、测速改变主连接 |
| 三 | 配置提示正反例、真实 UDP、出口路径核对、两类 JSON 往返 | 直连被计为代理成功、关键字段静默丢失、凭据泄露或错误写库 |

## 6. 后续候选与独立取舍

| 候选项 | 建议的最小交付 | 进入开发前的验收设计 |
| --- | --- | --- |
| 多套路由方案 | 命名保存当前有序规则，切换前展示差异、失效引用和实际兜底去向。复用[版本校验](../service/server/service/routing_rules.go)与[应用回滚](../service/server/service/setting.go)，保留 RoutingA、DNS 和各模式内置顺序 | 双页面并发覆盖要提示，规则被遮蔽只告警，切换失败时恢复旧版本和实际出口 |
| 文件日志限额 | 在[现有日志设置](../service/conf/environmentConfig.go)中为文件模式增加单文件大小、归档数或总量配置，继续兼容按天保留和标准输出 | 连续轮转、重启、低磁盘空间下验证限额，不删除其他应用文件 |
| 自定义订阅请求头 | 有明确供应商需求后再增加，复用订阅级 UA 和下载策略，敏感值只写不回显 | 测试跨站重定向、重试和日志脱敏 |
| 最低负载与主备 | 分开设计健康探测和严格优先级，验证故障阈值、全部不可用、恢复及切回 | 用两个出口实测故障转移和恢复，不能只看配置预检结果 |

桌面快捷键、整套多核心管理、按一次失败自动删节点和随机化所有订阅 UA 暂不排期。本轮以现有 Web、Go 服务和配套核心为基础。

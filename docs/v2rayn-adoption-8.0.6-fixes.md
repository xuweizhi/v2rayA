# v2rayA 订阅、DNS 和路由编辑修复记录

本地候选 `unstable-20261218.r1967.37517fc0.adoption806.fix1` 基于 v2rayA `37517fc0`，覆盖 v2rayN 8.0.6 借鉴任务 12～16 的全部九项审查意见。前一版的设计与验收记录见 [实施方案](v2rayn-adoption-8.0.6-plan.md) 和 [首次交付](v2rayn-adoption-8.0.6-delivery.md)。以下行为以本次修订为准。

## 使用时有什么变化

| 编号 | 修复结果 | 主要回归用例 |
| --- | --- | --- |
| R1 | 归还 Linux 解析文件后若设置保存失败，只在确认仍是刚归还的文件或链接时恢复接管。遇到外部替换就保留对方的文件。恢复重试对空文件、短写前缀也要核验文件身份。 | `TestResolverRollbackRechecksReleasedEntry`、`TestResolverRetryDistinguishesNewFilesFromPartialWrites` |
| R2 | 静态分组先保留完整且唯一的连接身份。多个账号共享地址和端口时，互换名称、顺序不会切换账号。账号消失时遵守保留或断开选项，回归时可重新关联。按名称匹配的动态分组继续执行各自规则。 | `TestSubscriptionRemapProtectsOtherAccounts`、`TestSubscriptionRetainedAccountReturnsRenamed`、`TestSubscriptionPublicationWithMainCore` |
| R3 | 发布窗口内手动备份会提示稍后重试，排队的自动备份等数据库确认后再写。若切换失败，旧数据恢复后即可备份，不必等待旧核心重启。列表与下载会等待快照写完。 | `TestSubscriptionRecoveryWithMainCore`、`TestUnconfirmedSubscriptionSurvivesReopen`、`TestDrainingBackupWaitsForPublicationBeforeClosing` |
| R4 | 正在接管的进程仍有可信原件时，即使旁边的快照丢失，也能恢复普通文件、相对链接或原先不存在的状态。维护期间重建文件会先更新快照身份。 | `TestResolverLostSnapshotUsesOwnedOriginal`、`TestResolverMaintenanceRecreatesRecoverableFile` |
| R5 | 订阅解析、自动选择和预检中的外部插件可取消。不会因等待插件而占住成员锁。结果回写前重新核对订阅、分组及核心状态。 | `TestSubscriptionPluginBeforePublication`、`TestStoredPluginSelectionHonorsManualStop`、`TestSubscriptionPluginWithRealCore` |
| R6 | 保存路由期间冻结表单、排序、增删与关闭操作。服务器拒绝后草稿仍可编辑，冲突时重读仍需确认。窄屏也能滚动到末条规则的操作按钮。 | `gui/tests/browser/management.test.mjs` 中的延迟保存、冲突重读、窄屏和波斯语场景 |
| R7 | 删除最后一个默认出站成员视为主动清空。本轮后续订阅仍可下载，但不会自动补位启动。下一轮恢复原有策略。删除失败、仅重排索引或仍有其他默认成员时不触发。 | `TestScheduledRoundOnlyInvalidatedByCommittedClear`、`TestScheduledRoundWithMainCore` |
| O1 | 符合原有复用条件的静态单成员 VLESS 仅改分享链接名称时可以保留进程。UUID、传输、TLS、SNI、后端和 DNS 仍参与判定。预检后的精确复核继续包含原始输入。 | `TestCoreSelectionReuseRequiresUnambiguousStaticGroups`、审查包 `TestReviewVLESSLabel` |
| O2 | 一次选择只获取一份设置与核心版本，各节点仍按各自的后端校验。重新构建候选计划时重新获取设置。 | `BenchmarkSubscriptionSelection`、审查包 `TestReviewSelectionCost` |

## 运行与恢复

- 继续使用原数据库结构。需要启动或替换核心时，同一事务写入候选数据和 `system_config` 表中的待确认标记。标记按订阅数据库 ID 区分。启动确认后清除，补偿事务恢复之前的标记。单独保存备注不会解除保护。旧程序不识别这个标记，回退前应先处理未确认的更新。
- 若回滚写库失败或服务在确认前退出，手动与自动备份都会拒绝未确认的数据。先排查核心或磁盘错误，再成功刷新对应订阅。已经不需要的来源可正常删除。备份仍处于保护状态时保留已有的可信备份。
- 外部插件的解析与配置助手每次调用以 20 秒、1 MiB 标准输出为限。取消或超限时放弃本次更新，避免保存残缺列表。Unix 下取消助手时同时终止其进程组。长期运行的插件仍归核心生命周期管理。候选数据提交后仍需完成激活或回滚。
- Linux 解析文件保护在可用时核对文件创建时间，并校验设备与 inode。旧格式快照没有文件身份，仅在接管标记完整时恢复现存普通文件。外部程序没有义务遵守进程锁，校验与路径替换之间仍存在极短的并发窗口。若原始快照和进程内原件都已丢失，无法凭空重建原 DNS。
- 使用独立配置目录试用。升级前保留原程序、数据库和资源。发布新程序及启用非 Lite 模式前先确认实际 DNS 管理器、插件和透明代理环境。

## 实测结果

| 检查 | 结果 |
| --- | --- |
| 原审查复现 | 10 条 Go 行为断言、1 个浏览器场景、选择结果一致性检查全部通过。真实 HTTP 代理观察到改名前后均为账号 A，VLESS 改名的核心替换次数为 0 |
| 备份时序 | 排队自动备份的失败发布场景连续 10 次都从 SQLite 读到恢复后的端口 18181。旧核心暂缓重启、提交后再请求取消的强化测试连续 3 次通过 |
| 前端 | 生产构建、ESLint、改动文件的 Prettier 检查、23 项单元测试和 22 项浏览器测试通过。旧数据库升级、回退再升级以及两种新旧前后端组合通过 |
| Go | `with_gvisor` 和 `with_gvisor,tinytun` 均通过 vet 与全包测试，各 22 个包含测试的包。后者 22 个包的竞态检测通过。配套核心 8 个测试包通过 |
| Linux AMD64 | 22 种模式共 49 个顶层集成用例通过，无跳过。测试使用独立网络、挂载和进程空间、临时数据库、回环代理与专用资源 |
| Linux ARM64 | 交叉编译主程序和配套核心。QEMU 用户模式下 27 个定向用例及路由延迟保存场景通过。需要单独网络的 DNS 用例另在 Redirect、TProxy 各通过一次。未在 ARM64 实机运行 |
| 其他平台 | Windows AMD64、macOS ARM64 服务端编译通过。未在目标系统运行，插件进程组清理仅在 Unix 启用 |

### 选择阶段和实际提交的差别

原审查脚本使用空旧组和可用 HTTP 节点，预热配套核心版本。每个规模每版取实际选择路径 5 次运行的中位数，每次都核对完整成员及顺序。内存数据是累计分配量。

| 节点数 | 修复前 | 修复后 | 修复前分配 | 修复后分配 |
| ---: | ---: | ---: | ---: | ---: |
| 100 | 7.677 ms | 0.183 ms | 0.877 MiB | 0.033 MiB |
| 1,000 | 82.626 ms | 0.228 ms | 8.764 MiB | 0.240 MiB |
| 10,000 | 839.338 ms | 1.267 ms | 87.747 MiB | 2.443 MiB |

另做了 90 次静态单成员提交测量，包含数据库操作及必要时的预检、核心重启，未计下载和解析。1 万节点只改公告的中位耗时从 122.26 ms 降到 110.90 ms，反序从 168.46 ms 降到 143.29 ms。更换在用端口仍执行一次预检和一次替换，中位耗时从 447.88 ms 变为 454.47 ms。每个场景每版仅 5 次，耗时受硬件、缓存和调度影响，选择阶段的加速比例不能外推到整次更新。

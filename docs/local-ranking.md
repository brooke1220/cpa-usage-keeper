# 本地排行维护记录

记录日期：2026-10-21。

## 用户确认的保留范围

本地分支需要保留旧版的**本地 API Key 排行**。用户明确表示“社区我不要，我只要本地的排行”，并要求“最好跟上一版一样”。

这是需要长期保留的本地定制，不应在合并官方版本或解决冲突时被当作废弃代码删除。恢复采用上游删除前的本地实现，保留原界面组件和评分算法，不采用仅按 Token 排序的简化榜单替代。

### 界面与操作

- 顶部导航保留“排行”，访问路径为 `/ranking`；部署在子路径时沿用 `appPath` 的路径前缀处理。
- 桌面端保留旧版冠军居中、二三名分列两侧的布局，以及下方完整榜单；保留手机与深色主题适配。
- 指标为：综合排名、总 Token、请求数、缓存读取率、平均首字延迟、平均总延迟、峰值 TPM、峰值 RPM。
- 周期为：今天、昨天、本月、上月。周期划分沿用旧版本地排行的 `Asia/Shanghai` 自然日，与“用量”页可配置的工作时段统计日相互独立。
- 保留综合分算法说明、周期和指标的浏览器偏好、顶部刷新、点击头像编辑本地 Key 别名及头像。
- 榜单按旧版最多展示前 100 名，使用脱敏展示名，不向浏览器返回完整 API Key。
- 当前恢复范围是管理员本地排行；API Key 只读用户未新增排行入口。

### 本地数据与更新

- 保留独立本地聚合服务。启动时立即聚合一次，之后每 5 分钟聚合；前端每 60 秒读取榜单，隐藏标签页暂停轮询。
- 保留日、月快照和完整日结算方式。当前实现首次启用从今天开始，不回填启用前的排行周期。
- 头像保存在 `cpa_api_keys.local_ranking_avatar_id`，排行快照保存在 `local_ranking_period_stats`。
- 在排行弹窗修改或清空别名时，写入 `key_alias_source = manual`，与设置页的别名来源规则一致。
- 不恢复社区状态、参与/退出、排名中心连接、身份密钥、上传接口或上报任务。

## 线上空榜问题与修复（2026-10-21）

用户部署后反馈：概览当天有 8,533 次请求、1.31B Token，但“综合／今日”显示空榜。未直接读取用户的线上数据库；本地已通过真实事件入库复现相同现象：同一批请求在总 Token 榜存在，在综合榜全部被过滤。

用户继续反馈等待超过五分钟仍未聚合后，核对生产启动链路发现更直接的启动漏接：`buildReadyApp` 虽然创建了排行服务和后台任务，但 `startup_pipeline.go` 的 `installReadyApp` 没有将 `ready.LocalRanking` 移交给实际运行的 App，导致后台启动分支始终跳过它。接口仍持有服务对象，可以正常返回 HTTP 200 空榜；这不能证明后台任务已运行，也不能据此归因为缺少 TTFT。这是已在真实 `Initialize` 路径中复现的启动缺陷。

另有独立的数据兼容缺陷：旧版综合榜要求每个 Key 同时有输入 Token、TTFT、总耗时、峰值等完整指标。CPA 未提供 TTFT 或旧事件字段缺失时，有用量的 Key 会被整体排除。原 SQL 还将总耗时样本统计绑定在 TTFT 有值的条件上。首次后台聚合延迟 5 分钟则会额外造成部署初期空榜。

后续合并必须保留以下修复：

- 在 `installReadyApp` 明确移交 `LocalRanking`，使生产 `RunContext` 真正启动后台聚合；不可仅检查构造函数返回值或直接运行服务测试。
- 有请求、结果计数和 Token 的 Key 可以参与综合榜，不因缺少可选指标而整体消失。
- 保留原评分权重及完整样本的评分结果；缺失缓存或耗时指标只使用中性贡献，不进入对应指标的归一化样本集合，不能按零延迟加分。
- 表格缺失指标省略对应数值并显示 `—`，不能伪造 `0ms`。输入 Token 有值且缓存读取为零时，零缓存率仍是有效值。
- 成功请求的总耗时按自身有效性独立统计，不依赖是否上报 TTFT；失败耗时不计入平均总耗时。
- 后台服务启动时立即聚合一次，再进入五分钟周期；不清库、不重置迁移、不要求重新采集已有当天事件。
- 对单项指标无有效样本的情况说明原因，并提示可查看总 Token 或请求数；不能总是提示“下一轮聚合后会自动显示”。

回归依据：`internal/app/test/local_ranking_startup_test.go`、`internal/ranking/test/local_missing_samples_test.go`、`internal/ranking/local_overall_test.go`、`internal/ranking/test/local_runner_test.go` 和 `web/src/features/ranking/test/LocalRankingPage.test.tsx`。真实启动测试模拟已有事件、恢复迁移尚未执行的 v2 数据库，经过 `RunContext` 自动迁移、服务交接与后台启动后，要求 HTTP 综合榜在数秒内返回已有数据。线上缺失的具体字段仍以实际接口／数据库为准；不要把截图直接当作已核验的线上 SQL 诊断。

`20261021_restore_local_ranking` 由正常启动流程自动执行，修复后台交接和缺失指标处理不需要新增数据库迁移。不能通过删迁移记录、手工插入排行快照、清库或单纯重启旧镜像来修复这个启动漏接。

## 2026-10-26 上游合并兼容

- 保留本地已发布的迁移顺序，在 `20261021_restore_local_ranking` 之后追加上游 OIDC 会话身份和 `effective_service_tier` 字段迁移；不得遗漏任意一侧的注册，也不重排费用升级所固定的迁移分界。
- 上游将凭据导航从 `auth-files` 改为 `credentials`，相关路由、API 与测试采用新名称，同时继续保留 `/ranking`、`/api-key-usage` 和管理员权限边界。
- 上游页签保存键升级为 `cli-proxy-usage-tab-v2`。读取时必须兼容旧 `cli-proxy-usage-tab-v1`，避免升级后丢失已保存的 `ranking` 或 `api-key-usage` 页签；已有 v2 偏好和有效直达路径仍优先。排行自身的周期／指标偏好保存键保持原样。

本次合并使用 Go 1.26.10 完成全部后端测试（发布脚本测试使用 Python 3.12），并使用 Node.js 24.22.1 通过前端 202 个测试文件、1605 项测试、lint、类型检查及生产构建。页签升级回归测试覆盖实际页面挂载、v2 优先、旧值回退、直达路径和重新挂载；本次未重新执行浏览器视觉验收。

## 为什么容易在合并时丢失

官方 v2 主动移除了本地排行和社区排行，涉及页面、接口、后台任务、数据库及浏览器偏好，不能仅靠补回导航恢复。

可在本地 Git 历史中核对以下记录：

| 时间／提交 | 变更 |
| --- | --- |
| 2026-10-07，`29d98cf8`，PR #608 | 上游合并移除本地及社区排行的变更。 |
| `3e79ce52` | 删除前端排行页面、资源、翻译与导航；其父提交保留旧版前端实现。 |
| `1fa6a8f6` | 删除排行后端及相关持久化；其父提交保留旧版本地后端实现。 |
| 2026-10-19，`fc8cbde9`，PR #650 | v2 合入官方 `main`，包含排行移除。 |
| 2026-10-21，`8f290c14` | 本地 `codex/custom-features` 合并官方 `main`，继承移除逻辑。 |
| 2026-10-21，本地恢复工作 | 按用户要求恢复旧版本地排行，并新增独立恢复迁移。 |

不要将“官方已经删除”理解为本地也应继续删除。后续上游更改可能没有 Git 冲突，却仍让服务装配、导航或数据结构断开。

## 关键接入点

| 范围 | 文件／目录 | 合并时必须核对 |
| --- | --- | --- |
| 导航及路径 | `web/src/lib/usageNavigation.ts` | `ranking` 页签及 `/ranking` 映射存在。 |
| 页面挂载与刷新 | `web/src/pages/UsagePage.tsx` | 翻译标签、`LocalRankingPage` 挂载、顶部刷新分支、资料更新后刷新 Key 名称。排行使用自己的周期控件，不套用普通用量筛选。 |
| 浏览器启动 | `web/src/main.tsx` | 不清理排行偏好，不重置排行页签。 |
| 排行页面 | `web/src/features/ranking/LocalRankingPage.tsx` | 旧版指标、周期、评分说明、状态显示和资料编辑仍可用。 |
| 旧版布局与组件 | `web/src/features/ranking/RankingPage.module.scss`、`components/`、`format.ts` | 保留原前三名与榜单样式、指标单位和头像选择。 |
| 请求与前端状态 | `web/src/features/ranking/api.ts`、`hooks/useLocalRankingData.ts`、`preferences.ts` | 仅访问本地接口；切换、刷新、缓存、资料编辑、认证失效和偏好保存正常。 |
| 语言 | `web/src/i18n/index.ts` | 导航和排行使用的英文、简体中文、繁体中文文案存在。 |
| 后端启动装配 | `internal/app/app.go` | 构造 `LocalRankingService` 和 `LocalRankingRunner`，将服务传入 Router，并启动／停止后台任务。 |
| v2 启动交接 | `internal/app/startup_pipeline.go` | `installReadyApp` 将 `ready.LocalRanking` 移交给运行中的 App；缺少这一项会让接口正常而后台永不聚合。 |
| 受保护路由 | `internal/api/router.go`、`internal/ranking/httpapi/` | 在管理员保护下注册本地榜单读取及资料修改接口，支持部署子路径。 |
| 本地算法与快照 | `internal/ranking/local_*.go`、`types.go` | 保留原评分、排序、样本筛选、峰值口径和完整日结算逻辑。 |
| 数据模型 | `internal/entities/local_ranking_period_stat.go`、`cpa_api_key.go`、`all.go` | 快照实体、可选头像字段和核心实体注册不能丢失。 |
| 展示资料持久化 | `internal/repository/cpa_api_key.go` | 别名、头像在同一事务写入并回读，手动别名来源正确。 |
| 恢复迁移 | `internal/repository/migration/20261021_restore_local_ranking.go`、`migration.go` | 恢复迁移注册在上游移除迁移和现有自定义迁移之后；重启不清空新快照。 |

### 本地 API

```text
GET   /api/v1/ranking/local/leaderboards?period=today&metric=overall
PATCH /api/v1/ranking/local/profiles/:id
```

服务端复用现有管理员认证、请求意图检查和部署前缀。不要为了恢复页面而放开未认证访问，也不要把本地接口改成请求社区排名中心。

## 数据迁移注意事项

1. 保留已发布的 `20261009_remove_ranking`，不修改其内容或删除已执行记录。
2. 保留新增的 `20261021_restore_local_ranking`。它在历史移除迁移之后创建快照表，并在缺失时补回头像字段。
3. 后续表结构调整追加新迁移，确保已升级到 v2 的数据库也能继续升级。
4. 合并不能再次删除恢复迁移注册，或在其后加入清理本地排行的逻辑。
5. 已被 v2 删除的历史排行快照、头像覆盖值及状态不能凭代码恢复；若用户要求找回，需单独核对升级前备份。不要承诺上线即恢复旧榜单，也不要以回退整个数据库替代功能合并。

## 合并完成后的验证

使用项目要求的 Go 和 Node.js 版本运行：

```sh
go test ./internal/ranking/... ./internal/api/test ./internal/app/test ./internal/entities/test ./internal/repository/migration/test ./internal/repository/test
npm --prefix web run test -- src/features/ranking src/lib/test/usageNavigation.test.ts src/pages/test/UsagePage.logic.test.ts src/test/AppUsageNavigation.test.ts
npm --prefix web run lint
npm --prefix web run typecheck
npm --prefix web run build
git diff --check
```

如果合并还涉及数据库、事件入库、服务启动或共享组件，应再运行 README 中的完整前后端测试。

重点回归测试包括：

- `internal/ranking/test/`：原聚合、完整日结算、综合评分、排序、头像／别名编辑和后台任务周期。
- `internal/app/test/local_ranking_startup_test.go`：生产启动交接、自动恢复迁移、已有当天事件自动聚合，并通过真实 HTTP 接口读到榜单。
- `internal/api/test/local_ranking_routes_test.go`：部署前缀、认证边界和社区接口仍未注册。
- `internal/repository/migration/test/restore_local_ranking_test.go`：在已经移除排行的 v2 数据库上恢复结构，不改已有 Key 别名，重启不丢快照。
- `web/src/features/ranking/` 中的测试：旧版前三名及完整表格、周期控件、资料编辑回调、偏好、刷新和请求缓存。
- 导航及角色路径测试：管理员能进入 `/ranking`；普通 API Key 只读用户不会被导向管理员排行页。

浏览器验收应覆盖：从导航进入、直接打开 `/ranking`、周期和八项指标切换、刷新后保留偏好、顶部刷新、头像和别名编辑、请求失败反馈、375px 手机布局及深色主题。确认没有访问社区参与／上报接口。

2026-10-21 恢复时已完成前端 1503 项测试、各组后端测试、lint、类型检查、生产构建，以及使用隔离示例数据的桌面／手机浏览器验收。本记录描述代码恢复情况，不代表已经部署；提交和部署状态以 Git 与实际运行版本为准。

## 2026-10-26 集中推送模式兼容

- 未配置 CPA 时的 `buildPushReadyApp` 继续构造本地排行服务和 runner，`installReadyApp` 继续移交 `LocalRanking`。
- 相同完整 API Key 跨来源合并，增量登记保留手工别名及头像，不执行单来源全量删除同步。
- 来源字段和去重凭据通过新增 `20261026_push_ingest` 迁移追加，旧排行迁移和顺序保持不变。
- 只接收推送时隐藏远端凭证操作，保留 `/ranking`、既有榜单指标及聚合；`internal/app/test/push_startup_test.go` 验证启动交接。

## 2026-10-27 推送来源改为设置页管理

- 推送开关和来源 token 存数据库（`push_sources` 表、`app_settings` 的 `ingest.push_enabled`），已移除 `INGEST_MODE`、`INGEST_SOURCES_FILE`。未配置 `CPA_BASE_URL` 时只接收推送；配置了则拉取与推送并存，两种装配都创建推送接收器。
- 新增 `20261027_push_sources` 迁移追加在 `20261026_push_ingest` 之后：建 `push_sources`，并给 `cpa_api_keys` 加 `pull_seen`、`push_seen`。已发布迁移不改。
- 拉取同步只撤自己的 `pull_seen`，推送登记的 Key 不会被删除，别名和排行头像随行保留；Key 自助登录只认 `pull_seen`。迁移按已入库的推送用量回填 `push_seen`；旧库从未拉取时同时撤销这些 Key 的 `pull_seen`。
- 仍设置 `INGEST_SOURCES_FILE` 或 `INGEST_MODE=push` 时拒绝启动，提示改用设置页，避免旧中心被静默改成拉取；旧示例里的 `INGEST_MODE=pull` 只告警。
- 本地排行无需改动：排行按 `api_group_key` 关联 `cpa_api_keys`，推送 Key 仍以 `is_deleted = false` 出现在榜单中。

## 2026-10-27 推送凭据展示兼容

- 推送凭据名称使用独立的 `push_usage_identities` 展示目录和新增 `20261027_push_usage_identities` 迁移，不加入本机 `usage_identities`，不接入本机凭据启停、删除或全量同步。
- 名称按 CPA 来源与凭据编号隔离，关联历史请求事件；不改变 `api_group_key`、Token、费用、去重或排行聚合口径。
- 请求事件的来源筛选和导出支持推送 CPA；本地排行页、手工别名来源和头像字段保持原有接入。

## 2026-10-28 推送凭据名称时间排序修复

- 推送展示目录的 `observed_at` 使用固定九位小数的 UTC 格式，保证 UTC 小数精度差异和夏令时回拨不会让旧补传覆盖新名称。
- 新增 `20261028_push_usage_identity_observed_at` 迁移追加在展示目录迁移之后，只规范已有目录的时间格式，保留时间含义、名称和来源；不修改历史迁移、用量事件、排行快照、手工别名或头像。
- 新增 `20261028_usage_event_source_id_index` 迁移追加在其后：给 `usage_events` 补 `(source_id, timestamp, id)` 部分索引，只覆盖推送行，支撑按 CPA 筛选；不改数据，排行聚合不受影响。

## 2026-11-02 上游第三方 API Key 来源兼容

- `App` 和 `installReadyApp` 同时保留 `LocalRanking` 与上游新增的 `PluginAPIKeys`；拉取和纯推送装配均连接提交后的第三方身份登记任务，不能为了接入新任务漏掉排行后台交接。
- `cpa_api_keys` 同时保留来源类型、完整认证来源、`pull_seen`／`push_seen`、手动别名来源和排行头像。拉取同步只管理原生 Key；与推送或第三方身份发生唯一键冲突时，不覆盖已有别名、头像或第三方来源。Key 自助登录同时要求原生来源和 `pull_seen`，第三方统计身份不可登录。
- 新的 `20261028_plugin_api_key_sources` 追加在本地已发布的 `20261028_usage_event_source_id_index` 之后，恢复排行及推送的历史迁移保持不变。hot/archive 复制列同时保留上游 `is_native_key`／`access_provider` 和本地 `source_id`／`delivery_event_id`。
- 推送入口接受上游新增的来源字段；第三方 principal 不登记为原生 Key，用量提交后使用统一标识登记。排行读取来源类型，使用稳定的第三方身份编号或手动别名，保留原指标、评分和资料编辑。
- 设置页采用上游的逐项显示／复制与别名弹窗，同时保留 CPA 名称导入；导航和页签偏好、工作时段筛选及排版保持本地实现。
- 回归覆盖真实纯推送 `RunContext` 启动后的第三方身份登记与安全展示、第三方身份和拉取／推送同步隔离、Key 登录限制、排行标签及手动头像／别名，以及新设置卡片中的名称导入入口。

本次使用 Go 1.26.10 通过 `go test ./cmd/... ./internal/...` 全部后端测试，并使用 Node.js 24.22.2 通过前端 211 个测试文件、1712 项测试、lint、类型检查和生产构建；构建仅有既有的大体积 bundle 提示。工作时段筛选及其排版文件与合并前保持一致。

## 2026-11-04 API Key 任务时长兼容

- 配置页的“用量显示”卡片提供“显示任务时长（按会话合并）”开关，默认关闭以保留原有显示；开启后在同一张卡片中设置 5／10／30／60 分钟的中断间隔，默认 10 分钟。用量页读取这两项设置，返回用量页时生效，不在用量页重复展示开关或间隔选项。开关和中断间隔分别保存在当前浏览器，关闭后再开启仍保留原先间隔。关闭时隐藏任务时长、间隔选项及对应说明，恢复原有汇总布局。
- 接口以 `task_time_enabled=true` 显式启用；省略或传 `false` 时只执行原有用量聚合，跳过任务缓存版本读取、会话关系解析和任务请求扫描。切换不改变 Token、消息次数、成功请求累计耗时、日均或本地排行，无需回滚部署。
- 开启任务时长后，明细与合计单元格上行显示“消息次数 · Token”，下行显示“累计耗时 · 任务时长”，避免三项数值挤在一行而截断；任务时长只显示数值，悬浮提示保留指标名称和完整时长。仅开启时适当加宽表格列，关闭后保留旧版布局。
- 用量页的任务时长在请求时独立计算，不接入本地排行评分或后台启动交接。父子会话关系从 hot / archive 的完整保留历史解析，再按报表日期和 API Key 汇总，避免筛选条件改变同一天的统计结果。
- 新增 `20261104_api_key_task_parent_indexes` 迁移，在现有迁移末尾追加 hot / archive 的父子关系部分索引；只索引携带父会话的事件，不改历史事件、排行表、手工别名或头像。归档表现在仅额外保留这一项部分索引。
- 任务请求按时间流式合并，同时计算四档中断间隔；只缓存有上限的日汇总。新事件、归档变化、Key 登记或工作时段变化触发重算，首次读取和数据变化后的读取仍需要扫描所选范围内的请求。
- 回归依据为 `internal/service/test/api_key_task_consistency_test.go`、`internal/apikeytime/test/tasks_test.go` 和 `internal/repository/migration/test/api_key_task_parent_indexes_test.go`；百万事件的首次／缓存查询可用 `BenchmarkAPIKeyTaskReportMillion` 重测。

## 2026-11-04 设置页隐藏 API Key

- 用户要求：在设置页多选 API Key，被选中的 Key 不在“排行”和“用量”（`/api-key-usage`）页显示。概览、分析、实时和请求事件页不受影响。
- 设置保存在 `app_settings` 的 `usage.hidden_api_key_ids`（ID 的 JSON 数组），不新增迁移。接口为管理员保护下的 `GET`／`PUT /api/v1/usage/api-keys/hidden`，保存时只保留 `cpa_api_keys` 中存在的 ID。读取接口另外返回已从 CPA 删除的 Key（仅脱敏展示信息），设置卡片把它们单独分组，使仍有历史用量的已删除 Key 也能隐藏。
- 排行只在 `LocalRankingService.Leaderboard` 读取时排除隐藏 Key：后台聚合和快照不变，取消隐藏后立即恢复；先排除再计算，综合分归一化样本不包含隐藏 Key，其余 Key 依次补位。合并时不要把过滤移到聚合阶段，否则取消隐藏后需要等新快照，历史完整日也无法恢复。
- 用量页在 `GetAPIKeyTimeUsage` 中跳过隐藏 Key：不出现在列表、明细和合计中，也不转入“未归属”用量；筛选框残留选中隐藏 Key 时返回空结果，不返回 404。
- 回归依据为 `internal/ranking/test/local_hidden_keys_test.go`、`internal/service/test/api_key_time_usage_hidden_test.go`、`internal/api/test/hidden_api_keys_test.go` 和 `web/src/components/usage/test/HiddenApiKeysSettingsCard.test.tsx`。


## 2026-12-01 上游社区排行与请求事件更新兼容

- 管理员 `/ranking` 继续使用旧版本地实现。合并排除社区排行的页面、Key 只读入口、服务端路由、身份配置和同步任务。两种启动模式继续通过 `installReadyApp` 移交 `LocalRanking`，并保留排行及用量的隐藏 Key 设置。
- 用量 `api_key_time` 和上游 `quota_history` 共用水位表。`20261125_quota_history_persisted_stats` 重建表时保留本地用量游标和更新时间，两个水位均可继续推进。
- 请求事件实时流适用于拉取和纯推送模式。快照和增量沿用 CPA 来源筛选与展示名称，实时游标绑定所选来源。模型页承接上游定价设置，纯推送模式仍可管理定价。

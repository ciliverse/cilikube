# CiliKube 功能差距与开发路线

2026-12-23 · 依据 v1.7.0 工作区（HEAD `e41b522`，含未提交改动）· [可筛选的任务表](platform-backlog.zh-CN.csv)

**建议先把一次生产故障从发现、定位、变更到验证做完整。** 例如用户打开告警，看到哪个集群的哪个版本开始报错，比较新旧镜像和配置，预览并批准回退，再从副本、错误率和事件确认恢复。现在这些信息散在 Fleet、监控、应用、资源详情和时间线里，缺少可追踪的发布记录和变更流程。先连好这条路径，后续 Helm、GitOps 和 AI 都能复用。

本次按管理多个自建或导入集群、同时有开发和运维用户的团队排序。单机开发者优先看 B01–B08；私有化交付团队先看 A01–A09、B12 和 C01–C04。优先级表达建议实施顺序，不代表线上事故等级。验收数字是建议测试条件，未做容量承诺。

## 1. 已有能力与边界

| 场景 | 工作区已有 | 还不能据此认定具备的能力 |
| --- | --- | --- |
| 集群生命周期 | kubeconfig / 本地上下文导入、Fleet 健康卡、环境、主机预检、离线包、kubeadm 安装、工作节点增减、逐节点升级及续跑、证书计划和 etcd 快照 | 任意导入集群都能升级、跨集群分批发布、离线升级。绑定离线包时在线升级受限，Cilium 的离线打包也有限制 |
| 资源运维 | 控制台及市场共 65 个不同的静态导航路径，覆盖工作负载、网关、存储、RBAC、配额、CRD 等。已有 YAML 创建编辑、扩缩容、重启、节点排空预演、污点和标签 | 路径数不等于完整流程数。资源列表缺少统一的错误态、分页和批量操作，发布缺少修订比较与恢复验证 |
| 应用和市场 | 按标签等关系聚合 Deployment、Service、Ingress，能跳拓扑和 AI；Helm 仓库、Chart 版本、安装、卸载、回退 | 应用还没有统一纳管 StatefulSet、异步任务、Helm 和 Git 来源。已安装列表没有接通已有的升级接口 |
| 排障 | Pod 日志、Exec、Attach、端口转发、节点与集群终端、事件、拓扑、时间线、metrics-server、Prometheus、平台告警与邮件 | 长期日志检索、跨集群指标归属、真实服务调用方向、告警认领及恢复跟踪 |
| 身份与治理 | 本地用户、GitHub OAuth、LDAP、TOTP、Passkey、角色与集群/命名空间授权、审计、备份恢复审批 | 团队项目、跨命名空间配额、统一变更审批、策略合规报告 |
| 数据保护 | 单命名空间 YAML 快照默认覆盖 Deployment、StatefulSet、DaemonSet、Service、ConfigMap、Ingress。另有装机计划的 etcd 备份 | YAML 与 etcd 都不包含业务持久卷内容。当前 YAML 快照还不含 PVC、RBAC、Job、CR 等对象。恢复须明确范围和冲突 |
| AI 与扩展 | 只读 MCP 与七个内置调查工具、技能、资源跳转、插件清单和资源详情扩展 | 跨来源证据链、可复核变更建议、插件版本兼容与分发。建议保留默认只读 |

代码入口见 [导航](../../web/src/nav/definitions.ts)、[路由注册](../../internal/initialization/init.go)、[装机 API](../../internal/routes/provision_routes.go)、[升级与备份](../../internal/service/provision_ops.go)、[计划任务](../../internal/service/provision_schedule.go)、[应用聚合](../../internal/service/application_group.go)、[AI 工具](../../internal/ai/tools.go) 和 [插件加载](../../internal/service/plugins.go)。

## 2. 优先处理的九项问题

以下是代码检查和本地验证得到的事实及其影响。涉及并发、租户、镜像的风险仍需要隔离环境验证，没有对真实集群做故障注入或写操作。

| 编号 | 观察到的行为及依据 | 影响和处理 |
| --- | --- | --- |
| A01 | [集群状态](../../web/src/store/ClusterProvider.tsx) 保存在页面状态及共享 localStorage，[请求拦截器](../../web/src/lib/api.ts) 在发请求时重新读取，覆盖显式 clusterId。[Fleet](../../web/src/pages/FleetPage.tsx) 同时参考服务器与页面的活动集群 | 两个标签页切换后，画面与请求目标可能不一致。把集群、命名空间、对象 UID、版本固定到操作上下文。切换后取消旧请求，阻止提交旧草稿 |
| A02 | [授权决策](../../internal/service/access_service.go) 对授权读取错误和零授权均返回范围不受限。[空命名空间](../../internal/service/access_scope.go) 与[集合查询](../../internal/handlers/resource_handler.go) 组合时，需核对实际返回范围。[快照](../../internal/handlers/backup_handler.go) 和 [Helm](../../internal/handlers/helm_handlers.go) 也有独立路径 | 角色检查和资源范围是两层约束。读取错误应拒绝或返回服务异常，兼容模式显式配置。按用户授权过滤集合与聚合，先补多租户回归用例 |
| A03 | [拓扑](../../internal/service/topology_service.go) 的 BuildTraffic 在 RPS ≤ 0 时生成模拟值，按服务名聚合还会混合同名服务。[页面](../../web/src/pages/TopologyPage.tsx) 主要显示全图模式，并把部分值分摊到 Pod 边 | 零、缺样、估算、实测可能混在一起。仅演示环境允许模拟。生产图按边标来源、采样时间与粒度，服务汇总不能当作逐 Pod 实测 |
| A04 | [Prometheus 服务](../../internal/service/prometheus_service.go) 使用全局 URL，[监控图表](../../web/src/pages/MonitoringPage.tsx) 的 CPU 与内存查询没有集群维度。[监控接口](../../internal/handlers/monitoring_handler.go) 的历史序列、近期威胁和安全趋势仍有生成值 | 共享数据源可能返回多集群总量。增加集群与数据源映射和查询范围约束。历史接口改接真实存储或返回不可用。当前告警列表已走实际收件箱，不能一概当成模拟数据 |
| A05 | [就绪探针](../../internal/handlers/health.go) 把数据库和 Kubernetes 检查固定为 ok。[Chart](../../deployments/helm/cilikube/templates/deployment-backend.yaml) 的存活和就绪都访问 /health | HTTP 200 只确认进程能响应。按模式检查必需依赖，单个下游集群掉线只标该集群降级，避免整个管理平台被摘除 |
| A06 | [后端运行镜像](../../Dockerfile) 没有安装 [Helm CLI](../../internal/service/helm_service.go) 和 [kubectl](../../internal/handlers/kubectl_shell_handlers.go)，也未复制 plugins 目录。[前端 Nginx](../../web/nginx.conf) 没有 /api 代理，Chart 默认关闭 [Ingress](../../deployments/helm/cilikube/templates/ingress.yaml) | 本机工具齐全不代表容器可用。提供带工具镜像或明确的可选依赖与入口状态。仅转发前端服务时需配置同源路由，验证 JSON 与 WebSocket。外置网关已分流的部署单独验证 |
| A07 | [通用列表](../../web/src/components/ResourceListPage.tsx) 默认 data 为空数组，没有渲染查询错误。[应用页](../../web/src/pages/ApplicationsPage.tsx) 也有相似处理 | 访问被拒、API 缺失、超时和真的没有资源可能显示相同文案。保留上次成功时间，显示原因、重试和能力提示 |
| A08 | [快照处理](../../internal/handlers/backup_handler.go) 用全局 Beta 开关决定是否包含 Secret。[资源快照](../../internal/service/backup_service.go) 按顺序强制 Apply，通过后才保存审批结果 | 需要独立敏感数据策略、差异预览、逐项结果和并发保护。遇到冲突应默认暂停，失败后能看出已执行哪些项，不能承诺整批原子回滚 |
| A09 | [YAML 弹窗](../../web/src/components/ResourceYamlModal.tsx) 保存时从当前详情取 resourceVersion，[通用更新](../../internal/handlers/resource_handler.go) 把更新错误统一包装成 500。[详情页](../../web/src/pages/ResourceDetailPage.tsx) 和 [Pod 工作台](../../web/src/components/PodWorkbench.tsx) 各有编辑逻辑 | 编辑期间后台刷新可能掩盖并发改动。保留打开编辑时的基线，服务端保留冲突语义，展示基线、当前对象和草稿差异，三处共用一个变更组件 |

## 3. 外部对标与产品选择

对照的是官方文档中的特定工作流。版本、商业授权和扩展依赖各不相同，未逐款安装或做同环境性能测试。

| 参考平台与资料 | 值得借鉴的具体行为 | 落到 CiliKube |
| --- | --- | --- |
| [Rancher 项目配额](https://ranchermanager.docs.rancher.com/how-to-guides/advanced-user-guides/manage-projects/manage-project-resource-quotas/) · [Fleet](https://fleet.rancher.io/) | 项目统管一组命名空间及资源额度，Git 管理多集群交付 | 环境继续负责切换，项目负责成员、额度和授权。已有 Fleet 页面增加配置同步状态 |
| [KubeSphere 4.1 扩展](https://www.kubesphere.io/zh/docs/v4.1/11-use-extensions/) | 日志、告警、通知和 DevOps 可按组件接入 | 安装后检测组件与权限，在应用页展示可用面板；缺少组件时给出接入说明 |
| [Kuboard V4](https://kuboard.cn/zh/) · [变更审批](https://kuboard.cn/zh/mcp/approval-flow) | 跨集群查询，Agent 先提案、审批，再执行和审计 | 复用现有审批入口，先让 AI 生成带证据的只读草稿，用户在控制台预演和提交 |
| [Headlamp](https://headlamp.dev/docs/latest/) · [Lens Pods](https://docs.lenshq.io/k8slens/using-lens/workloads/pods/) | 扩展入口、Pod 详情操作、日志和可分享链接 | 详情、终端、收藏和分享链接绑定集群；插件增加能力声明与版本检查 |
| [Portainer 应用表单](https://docs.portainer.io/user/kubernetes/applications/add) | 通过表单定义镜像、端口、配置、存储与部署参数 | 常用资源表单生成 YAML，高级字段往返编辑不丢失 |
| [OpenShift 4.18 应用拓扑](https://docs.redhat.com/en/documentation/openshift_container_platform/4.18/html/building_applications/odc-viewing-application-composition-using-topology-view) | 从组件节点看构建、服务、路由和 Pod 状态 | 同一应用图关联版本、流量入口、故障与操作，点击节点打开详情侧栏 |
| [Red Hat ACM 2.14](https://docs.redhat.com/en/documentation/red_hat_advanced_cluster_management_for_kubernetes/2.14/html/governance/index) | 按策略集中治理集群 | 先聚合现有策略引擎的违规结果，再做例外期限和整改复查 |
| [Azure Kubernetes Fleet Manager](https://learn.microsoft.com/en-us/azure/kubernetes-fleet/concepts-update-orchestration) | 分阶段、分组升级，设置暂停、批准和失败阈值 | 在现有单集群计划之上增加批次和健康检查，仅对能执行相应操作的集群开放 |
| [IBM Kubecost](https://www.ibm.com/products/kubecost) · [OpenCost API](https://opencost.io/docs/integrations/api/) | 按归属分摊成本，定位过度申请的工作负载 | 先用请求量和实际使用量给资源建议，有价格源后再显示金额 |
| [Argo CD](https://argo-cd.readthedocs.io/en/stable/) | 区分期望状态、实时状态、同步状态与健康状态 | 先读应用状态和差异，明确 Git、Helm、手动管理的所有权，避免修改后被控制器覆盖 |

## 4. 开发清单

共 46 项。[CSV 任务表](platform-backlog.zh-CN.csv) 给出每项现状、验收条件、建议前置项、工作量和排期状态。小表示单点修改，中表示需要联调或组件接入，大表示涉及跨模块状态、数据迁移或多集群测试。前置项仅表示推荐复用关系，可独立开发原型。

### P0 · 修正可能误导、误操作或影响交付的问题

| 编号 | 任务 | 交付时如何验证 | 工作量 |
| --- | --- | --- | --- |
| A01 | 固定页面与写入目标 | 双标签页各选同名资源，在另一页切集群后原页仍指向原集群；缺失目标拒绝提交 | 中 |
| A02 | 统一集群和命名空间范围 | 两集群两命名空间的受限账号只见获授权数据；列表、详情、搜索、导出、快照、Helm、AI 工具和聚合均测；授权源故障时不扩大范围 | 大 |
| A03 | 真实流量与缺测分离 | 两命名空间同名 Service 独立展示；实测 0 保留，缺测显示未知，混合来源逐边标注，生产无随机补值 | 中 |
| A04 | 按集群选择数据源并清理演示数据 | 两集群接入后切换得到各自曲线；无数据源显示未配置；平台指标标全局；历史及安全接口不返回样例 | 中 |
| A05 | 实现真实就绪检查 | 必需数据库不可达时 ready 返回 503，live 仍成功；无需数据库的模式不误报；单个远端故障可继续管理其他集群 | 小 |
| A06 | 打通镜像、网关与工具依赖 | 以正式镜像测试登录、JSON、终端 WebSocket、Helm 列表、示例插件；缺依赖时显示原因；校验 Ingress 和本地转发两种安装指引 | 中 |
| A07 | 区分错误、空列表与过期数据 | 模拟 403、404、超时、成功空列表和刷新失败，分别显示原因与可执行操作；中英文均可读 | 小 |
| A08 | 安全恢复与执行记录 | 独立控制敏感项且默认排除；预览脱敏；两次批准只执行一次；冲突或中断可见逐对象结果，重试跳过已成功项 | 大 |
| A09 | 统一编辑基线与冲突提示 | 编辑期间其他用户改了资源，返回 409 并展示三方差异；对象被重建需重新确认；无静默覆盖 | 中 |

### P1 · 提升日常使用频率，完成发布与排障流程

| 编号 | 任务 | 交付时如何验证 | 工作量 |
| --- | --- | --- | --- |
| B01 | 分页、筛选和实时刷新 | 用 1 万 Pod 测试，首屏只请求 100 条；筛选覆盖全部页；删除和新增不重复，分页令牌过期可恢复；记录首屏耗时与内存 | 中 |
| B02 | 跨集群检索和可分享链接 | 按集群、命名空间、类型、名称和标签搜索；同名项有来源；深链接可在新窗口还原上下文，部分集群超时单独提示 | 中 |
| B03 | 服务端预演与 YAML 差异 | 创建和更新先执行相同语义的服务端 dry-run，展示默认值及准入结果；敏感字段遮盖，失败不写入；支持取消 | 中 |
| B04 | Deployment 发布历史与回退 | 比较两次 Pod 模板和镜像，显示发布进度与阻塞事件，回退指定修订后验证就绪；历史已清理时禁用回退 | 中 |
| B05 | Helm 详情、升级与选版回退 | 展示当前 values、历史、目标版本与差异；升级后观察状态，选历史 revision 回退；耗时任务可重连，敏感值脱敏 | 中 |
| B06 | 表单与 YAML 双向编辑 | 从镜像生成 Deployment、Service 和可选入口；配置探针、资源、变量和卷；高级 YAML 未识别字段不丢失，逐对象预演 | 中 |
| B07 | 多容器和上次崩溃日志 | 切换 previous、按时间或关键字过滤，合并多 Pod 日志且每行有来源；限制缓冲区，断开后可恢复 | 中 |
| B08 | CronJob 和 Job 常用动作 | 立即触发、暂停或恢复，查看关联 Job 和日志；重复点击不会创建两次，展示并发策略和时区 | 小 |
| B09 | Fleet 与时间线采集优化 | 先筛授权范围；并发有上限；慢集群不阻塞已返回的卡片；超 2000 Pod 和 500 事件能翻页或标明截断，显示采集时间 | 大 |
| B10 | 持久化告警和通知 | 接 Alertmanager；按集群和指纹聚合；告警、确认、静默、恢复可追溯；重启保留状态；通知失败可重试，首接 Webhook | 中 |
| B11 | 应用详情串联发布、拓扑和排障 | 从应用看到工作负载、关联 Service 与入口、版本、告警、事件及日志；同名不同命名空间不误合并；标注关联依据 | 中 |
| B12 | 升级前巡检和报告 | 列出废弃 API、版本差、插件兼容性、PDB、容量、证书和最近备份；说明阻塞项，导入集群可只读巡检 | 中 |
| B13 | 通用变更审批与审计 | 首批支持生产环境镜像变更与回退；绑定对象版本、内容和审批期限；审批后内容改变需重审；执行、验证与审计按同一编号查询 | 大 |
| B14 | 故障证据与建议草稿 | 每条结论附集群、对象、时间窗和证据链接；缺数据时明示；建议转入变更预览，聊天和 MCP 维持只读 | 中 |
| B15 | 合并前自动检查及端到端回归 | 清理 vet 与 Hooks 警告；PR 跑 Go、类型、构建、lint、Chart 校验；隔离集群覆盖登录、切换、查看、预演、冲突与回退 | 中 |
| B16 | 组件与集群能力检测 | 分别识别 API 不存在、权限不足、组件未配置、暂时不可达；每个集群有缓存与手动刷新，缺失时说明安装或授权步骤 | 中 |

### P2 · 按团队、交付、可观测和灾备需求选配

| 编号 | 任务 | 交付时如何验证 | 工作量 |
| --- | --- | --- | --- |
| C01 | 项目、团队与配额 | 项目绑定团队和一组命名空间；展示项目预算及分配合计；创建命名空间时校验总额度并初始化配额与 LimitRange | 大 |
| C02 | 企业单点登录和组映射 | 支持通用 OIDC 发现、组到角色和项目映射、成员移除后的权限回收；保留应急本地管理员 | 中 |
| C03 | GitOps 应用与漂移 | 先接 Argo CD，显示 Git 修订、同步、健康和差异；受管资源引导回 Git；未安装时正常降级；再评估 Flux | 中 |
| C04 | 业务卷备份与恢复演练 | 接 Velero 及可用卷备份方式；隔离命名空间恢复样例应用并核对文件内容、可用性、耗时和恢复点；无卷能力时明确提示 | 大 |
| C05 | 安全与合规中心 | 汇总 Trivy 报告和 Kyverno PolicyReport；按工作负载归属、严重度、例外到期日筛选，复查整改后的报告状态 | 中 |
| C06 | 持久化日志与追踪联查 | 接 Loki，Pod 删除后仍能按时间和标签查；从告警带入时间窗与范围，存在 trace ID 时跳转追踪平台 | 中 |
| C07 | 服务连通性诊断 | 沿入口、路由、Service、EndpointSlice、Pod 检查端口与就绪；有 Hubble 时展示真实流向与丢弃原因，无采集时只给静态诊断 | 中 |
| C08 | 资源建议与成本分摊 | 展示 7 天 requests 对比实际 P95 和数据覆盖率；接 OpenCost 后按项目分摊并分列共享、闲置成本；缺单价只给用量 | 中 |
| C09 | 多集群分批升级 | 测试组先行，等待健康门槛后再放行生产批次；失败暂停、保留进度、可重试；排除不受本平台管理的集群 | 大 |
| C10 | 存储诊断和卷快照 | 展示 PVC 到 PV、节点和 Pod 的绑定链；诊断 Pending、扩容状态和快照能力；仅对支持的存储提供操作 | 中 |
| C11 | 插件管理和兼容声明 | 内置插件列出入口、版本、所需权限及适用资源；禁用后移除入口，单插件失败不影响详情页；验证桌面与容器包 | 中 |
| C12 | 审计检索与外送 | 按集群、对象 UID、变更编号定位脱敏前后差异；支持脱敏导出、保留期限、外送重试和失败计数 | 中 |
| C13 | 多副本与升级恢复验证 | 使用受支持的共享数据库跑双副本；切换实例时定时任务不重复、长任务可追踪、配置一致；明确单机存储部署限制 | 大 |
| C14 | 受控批量操作 | 批量修改标签、重启或扩缩前展示目标和影响；限制并发、可取消待执行项，报告逐项成败和重试条件 | 中 |
| C15 | 工作台一致性和可访问性 | 统一中英文、时间与错误格式；常用列表支持列偏好和收藏；键盘可完成搜索、开详情、关闭和返回，窄屏可用 | 中 |

### P3 · 有明确使用场景后投入

| 编号 | 任务 | 交付时如何验证 | 工作量 |
| --- | --- | --- | --- |
| D01 | 渐进式发布 | 接 Argo Rollouts，显示批次、权重、分析和暂停原因；批准后推进或中止，展示回退结果 | 大 |
| D02 | GPU 与批任务队列 | 有 GPU 资源时展示容量、已申请与可用，接 Kueue 后可定位队列配额和等待原因；无采集不显示利用率 | 中 |
| D03 | 受限网络集群接入 | 先验证一个仅允许出站的测试集群，支持注册、撤销、重连、版本兼容和连接状态；在有客户需求后实施 | 大 |
| D04 | 临时调试容器 | 在受控环境为无 shell 的工作负载按权限发起临时调试，确认镜像和目标，记录会话及不可逆限制 | 中 |
| D05 | 镜像仓库与流水线关联 | 先读取 Harbor 镜像摘要和现有 CI 结果；应用版本可追到提交、构建和扫描报告；不在平台内重建流水线引擎 | 中 |
| D06 | 离线环境升级和兼容包 | 测试无外网环境的依赖清单和完整性校验、版本预检、断点恢复；明确支持的 CNI、系统和架构组合 | 大 |

## 5. 实施顺序与复用建议

**第一批先做 A01、A02、A03、A05、A07，并从 B15 开始补回归。** 这五项可以用两个逻辑测试集群、受限用户和可控的指标响应覆盖。A04、A06、A08、A09 随后完成，分别作为多集群监控、容器交付、恢复、变更功能的前置验证。多人正式使用前应复核全部 P0。

**第二批用一次失败发布串起 B03、B04、B07、B11、B13、B14。** 先复用原生资源和现有界面，B01 分页和 B05 Helm 升级可以独立交付。以一个演示应用验收下列路径。

1. 在隔离环境中选择应用和版本，查看当前 Deployment、关联 Service 和最近发布。预演新清单，展示默认值、镜像差异和准入结论。
2. 用测试夹具模拟新版本未就绪。部署详情显示新旧 ReplicaSet、不可用副本和关联 Warning。跳到指定容器日志时保留集群、命名空间和时间窗。
3. AI 引用同一批事件和日志给出建议。操作员选择历史修订，查看 Pod 模板差异。Git 管理的资源回到 Git 变更流程；普通 Deployment 只回退 Pod 模板，不自动还原外部配置或数据。
4. 审批绑定目标、基线和变更内容。批准前若对象更新，要求重新预演。执行后等待 observedGeneration 与期望版本一致并检查可用副本。未达到条件时显示失败原因和下一步。
5. 时间线关联发起人、审批人、旧版本、新版本、执行结果与告警恢复时间。只有真实样本支持时展示错误率恢复，缺样时显示验证范围。

**第三批按实际用户选扩展。** 多租户团队从 C01、C02、C05 开始；交付团队优先 C03、C09；私有化客户优先 C04、C10、C13，确有离线升级需求时提前 D06；排障与预算压力大的团队优先 C06–C08。新增服务通过 B16 判断是否可用，默认安装保持轻量。

| 可复用的实现 | 建议改动位置与注意事项 |
| --- | --- |
| [通用资源 API](../../internal/handlers/resource_handler.go) 和 [前端资源请求](../../web/src/api/resources.ts) | 现有后端已接收 labelSelector、limit、continue，前端仅返回 items。新增保留 metadata 的分页调用，兼容旧调用方。现有 Watch 路由挂在对象路径下，处理器按集合选择器订阅，接列表前先统一语义，处理断流和 410。参照 [Kubernetes API](https://kubernetes.io/docs/reference/using-api/api-concepts/) |
| [全局搜索](../../web/src/hooks/useGlobalSearchHits.ts)、[Fleet](../../internal/service/cluster_service.go) 和 [时间线](../../internal/service/timeline_service.go) | 搜索现取五类完整列表再本地匹配。先做有权限边界的元数据检索；Fleet 按授权和并发预算探测。时间线默认 15 秒扫描、保留 7 天，Pod 与事件单次上限分别为 2000 和 500，需处置分页及限流 |
| [通用变更服务](../../internal/service/base_resource_service.go) 和 [审批模型](../../internal/models/ops.go) | 现有通用 Patch 主要处理 replicas，审批模型与备份 ID 相关。先定义操作类型、目标、版本、预演结果、申请人、期限和逐项结果。审批与执行状态分离，预演成功也可能在正式写入时失败。参考 [Deployment 修订](https://kubernetes.io/docs/concepts/workloads/controllers/deployment/) |
| [Helm 服务](../../internal/service/helm_service.go)、[市场请求](../../web/src/api/helm.ts) 和 [已安装列表](../../web/src/pages/MarketplacePage.tsx) | 复用 GET 与 PUT Release 和指定 revision 的回退。补 [helm history](https://helm.sh/docs/helm/helm_history/) 与版本差异，区分用户设置值和合并默认值。不要从展示字符串反推唯一仓库来源 |
| [告警服务](../../internal/service/monitoring_service.go) 与 [监控页面](../../web/src/pages/MonitoringPage.tsx) | 保留平台登录和权限告警，集群告警接 [Alertmanager](https://prometheus.io/docs/alerting/latest/alertmanager/)。在本平台保存认领和处理记录；上游负责通知分组、抑制与静默。日志用 [Loki 查询](https://grafana.com/docs/loki/latest/reference/loki-http-api/)，网络观测用 [Hubble](https://docs.cilium.io/en/stable/observability/hubble/) |
| 各类可选控制器 | [Velero](https://velero.io/docs/main/how-velero-works/) 对接资源和卷恢复；[Trivy Operator](https://aquasecurity.github.io/trivy-operator/latest/) 与 [Kyverno](https://kyverno.io/docs/guides/reports/) 读取现有报告；[Kueue](https://kueue.sigs.k8s.io/docs/overview/) 用于队列和资源配额。优先读取状态，写操作按能力和角色单独开放 |

## 6. 验证记录与范围

| 检查 | 本次结果 |
| --- | --- |
| 本地服务 | 前端首页、经 Vite 的 OAuth providers、后端 /health、/ready 能响应。/ready 的检查项是固定值，不能据此断言下游可用 |
| Kubernetes 只读检查 | 当前 kubectl 上下文 API Server 为 v1.37.0，发现 metrics.k8s.io/v1beta1。查询结果中未见 Argo CD、Velero、Kueue、Gateway API 等目标 API 组。仅代表这个上下文可见的 API，不能推断其他集群或外部服务状态 |
| Go | go test -count=1 -cover ./... 通过。包内语句覆盖率为 internal/service 42.6%、internal/handlers 1.0%、internal/initialization 3.9%、internal/ai 26.5%、pkg/k8s 22.8%。优先补处理器及路由集成测试 |
| 竞态检查 | go test -race -count=1 ./internal/service ./internal/handlers ./pkg/k8s 通过。编译 sqlite3 依赖时有一条 C 编译器 const 限定告警 |
| 静态检查 | go vet ./... 未通过。[showcase_terminal.go 第 47 行](../../internal/service/showcase_terminal.go#L47) 的自定义 WriteByte 缺少约定的 error 返回值。建议替换为标准 strings.Builder |
| 前端 | tsc -b 与 Vite 生产构建通过，产物放到临时目录。Oxlint 有 18 条警告，其中 6 条为 React Hooks 依赖，12 条为 Fast Refresh 组件导出。web/package.json 未提供 test 脚本 |
| Helm | helm lint 通过，提示可补 Chart 图标。helm template 默认值以及开启 Ingress 与 HPA 两种配置均能渲染。未安装 Chart 或运行容器镜像 |
| 未覆盖范围 | 未登录逐页操作、执行集群写入、进行真实升级恢复、验证隔离租户、做浏览器端到端或万级资源压测。文中的验收场景均为后续任务，不代表已通过。未在本次评估中修改业务代码或安装任何集群组件 |

<div align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/tron/logo-dark.png">
    <img alt="CiliKube" width="96" height="96" src="docs/tron/logo-light.png">
  </picture>
  <h1>CiliKube</h1>
  <span><a href="./README.md">English</a> | 中文</span>
</div>

<div align="center">
  <img src="https://img.shields.io/badge/Source-v1.8.0-blue?style=flat-square" alt="Source v1.8.0">
  <img src="https://img.shields.io/badge/Frontend-React%2019-61DAFB?style=flat-square&logo=react" alt="React 19">
  <img src="https://img.shields.io/badge/Frontend-TypeScript%207-blue?style=flat-square&logo=typescript" alt="TypeScript 7">
  <img src="https://img.shields.io/badge/Frontend-Vite%208-blue?style=flat-square&logo=vite" alt="Vite 8">
  <img src="https://img.shields.io/badge/Frontend-Tailwind%204-38BDF8?style=flat-square&logo=tailwindcss" alt="Tailwind 4">
  <img src="https://img.shields.io/badge/Backend-Go%201.26+-blue?style=flat-square&logo=go" alt="Go 1.26+">
  <img src="https://img.shields.io/badge/Backend-Gin-blue?style=flat-square&logo=gin" alt="Gin">
  <img src="https://img.shields.io/badge/Kubernetes-1.36.2-blue?style=flat-square&logo=kubernetes" alt="Kubernetes 1.36.2">
  <img src="https://img.shields.io/badge/License-AGPL--3.0-red?style=flat-square" alt="License: AGPL-3.0">
  <img src="https://img.shields.io/github/stars/ciliverse/cilikube?style=social" alt="GitHub Stars">
  <img src="https://img.shields.io/github/forks/ciliverse/cilikube?style=social" alt="GitHub Forks">
</div>

CiliKube 是开源的 Kubernetes 多集群管理平台。你可以从告警定位到 Pod，让只读 AI 调查员结合日志和事件查找原因，再在控制台核对并确认变更。

[体验模拟集群](https://cilikube.cillian.website) · [服务端 v1.8.0](https://github.com/ciliverse/cilikube/releases/tag/v1.8.0) · [桌面版](https://github.com/ciliverse/cilikube/releases/tag/v1.8.0-desktop.1) · [部署指南](deployments/README.md) · [API 文档](api/v1/README.md)

**[在线体验 TRON](https://cilikube.cillian.website)** · 演示站使用模拟数据，提供 1.9 界面预览。在登录页选择 **TRON Light**，或点击控制台右上角的太阳和月亮切换深浅模式。下载包和容器镜像仍为 1.8.0。

![TRON 深色集群总览，显示三个模拟集群的节点、异常 Pod 和告警事件](docs/tron/zh-fleet-dark.png)

[查看同一页面的 TRON Light 浅色版](docs/tron/zh-fleet-light.png)

## 下载 CiliKube 1.8.0

**[AI 兼容性修复 #152](https://github.com/ciliverse/cilikube/issues/152)**　2026 年 12 月 26 日更新了同版本安装包与镜像。OpenAI 模型留空时默认使用 `gpt-6-luna`。若设置中已指定 `gpt-4o-mini`，请在「系统设置 → AI」中清空模型名并保存，或填写服务商支持的模型。Mock 保持本地运行。已安装首版 1.8.0 的用户请[重新下载或拉取镜像](deployments/README.md#refreshing-180)。

| 使用方式 | 下载 |
| --- | --- |
| Linux 服务端，内含控制台 | [amd64](https://github.com/ciliverse/cilikube/releases/download/v1.8.0/CiliKube-1.8.0-linux-amd64.tar.gz) · [arm64](https://github.com/ciliverse/cilikube/releases/download/v1.8.0/CiliKube-1.8.0-linux-arm64.tar.gz) · [配置说明](deployments/linux/README.md) |
| Docker 离线镜像 | [amd64](https://github.com/ciliverse/cilikube/releases/download/v1.8.0/CiliKube-1.8.0-images-linux-amd64.tar.gz) · [arm64](https://github.com/ciliverse/cilikube/releases/download/v1.8.0/CiliKube-1.8.0-images-linux-arm64.tar.gz) · [compose.yaml](https://github.com/ciliverse/cilikube/releases/download/v1.8.0/compose.yaml) |
| Kubernetes | [Helm Chart 1.8.0](https://github.com/ciliverse/cilikube/releases/download/v1.8.0/cilikube-1.8.0.tgz) · [原生清单](deployments/kubernetes/README.md) |
| Windows x64 | [安装版](https://github.com/ciliverse/cilikube/releases/download/v1.8.0-desktop.1/CiliKube-1.8.0-win-x64-setup.exe) · [便携版](https://github.com/ciliverse/cilikube/releases/download/v1.8.0-desktop.1/CiliKube-1.8.0-win-x64-portable.exe) |
| macOS | [Apple Silicon DMG](https://github.com/ciliverse/cilikube/releases/download/v1.8.0-desktop.1/CiliKube-1.8.0-mac-arm64.dmg) · [Intel DMG](https://github.com/ciliverse/cilikube/releases/download/v1.8.0-desktop.1/CiliKube-1.8.0-mac-x64.dmg) |
| Linux x64 | [AppImage](https://github.com/ciliverse/cilikube/releases/download/v1.8.0-desktop.1/CiliKube-1.8.0-linux-x86_64.AppImage) |
| SHA-256 | [服务端、镜像与 Chart](https://github.com/ciliverse/cilikube/releases/download/v1.8.0/SHA256SUMS) · [桌面版](https://github.com/ciliverse/cilikube/releases/download/v1.8.0-desktop.1/SHA256SUMS) |

安装前请用对应的 SHA-256 文件校验下载内容。桌面安装包未签名。全新私有部署使用 `admin` / `12345678` 首次登录后需立即修改密码。公网演示站使用独立演示账号和模拟数据。

**从 1.7 升级** · 启动前备份数据库、上传文件、配置和密钥。沿用原加密密钥，前后端同步升级。SQLite 仅支持单实例。扩容前请阅读 [PostgreSQL 多副本要求](deployments/helm/README.md#high-availability)。

## 使用 Docker Compose

把 [compose.yaml](https://github.com/ciliverse/cilikube/releases/download/v1.8.0/compose.yaml) 下载到独立目录。控制台监听 <http://127.0.0.1:8088>，API 由前端代理。仅在**首次安装**时生成密钥。

```bash
umask 077
if [ ! -e .env ]; then
  printf 'JWT_SECRET=%s\nENCRYPTION_KEY=%s\n' "$(openssl rand -hex 32)" "$(openssl rand -hex 16)" > .env
fi
docker compose -f compose.yaml up -d --wait
curl -fsS http://127.0.0.1:8088/api/v1/system/version
```

以下镜像支持 Linux amd64 和 arm64。离线环境先[导入对应架构的镜像包](deployments/docker/README.md)，再使用 `--pull never` 启动。卷校验镜像只用于专用恢复样本。

```text
ghcr.io/ciliverse/cilikube:v1.8.0
ghcr.io/ciliverse/cilikube-web:v1.8.0
ghcr.io/ciliverse/cilikube:volume-check-v1.8.0
```

## 使用 Helm 安装

先按 [Helm 指南](deployments/helm/README.md#quick-start)创建包含私有密钥的 `~/.cilikube-values.yaml`，并核对 Kubernetes 权限。请使用独立命名空间和支持写入的存储类。

```bash
helm repo add ciliverse https://charts.cillian.website
helm repo update ciliverse
helm upgrade --install cilikube ciliverse/cilikube --version 1.8.0 \
  -n cilikube --create-namespace -f "$HOME/.cilikube-values.yaml" --wait
kubectl -n cilikube port-forward svc/cilikube-frontend 8888:80
```

## 桌面版

[桌面版](desktop/README.md)内置控制台和仅监听本机的 Go 服务。通过「接入集群」从本机 kubeconfig 导入上下文。升级前备份应用数据目录。Windows SmartScreen 和 macOS Gatekeeper 可能会提示安装包未签名。

## v1.8.0 更新

- 在头像菜单的「外观与布局」中调整顶栏样式和菜单顺序，也可以点击侧栏图钉固定页面。
- 在集群总览中筛选需关注的集群，单独刷新失败的卡片。进入集群概览后可自定义仪表盘布局和刷新间隔，查看六项组件与 API 检测结果。
- 在「可观测 → 告警中心」查看集群事件、平台告警和 Alertmanager 告警。数据库模式支持管理员确认、静默、恢复记录与 Webhook 重试。仪表盘布局和已读状态按账号保存在当前浏览器。[接入说明](docs/design/alert-center.zh-CN.md)
- 按 `Ctrl+K` 或 `⌘K` 查看固定入口和最近访问，输入关键词搜索菜单和当前集群资源。最近访问仅在当前标签页保留菜单路径。
- [资源列表](api/v1/README.md#resource-pages-and-favorites)默认每页 100 条，按 `Alt+/` 定位筛选，可调整列、跨页收藏，五分钟内从详情返回可恢复原位置。启用自动刷新后每 30 秒更新普通列表首页，翻页和查看收藏时暂停。
- 资源详情、快捷 YAML 和 Pod 工作台的[删除确认](api/v1/README.md#conditional-resource-deletion)固定集群、对象 UID 和版本。确认期间发生修改或同名重建时需要重新核对，控制台不会退回按名称删除。
- 通过「集群信息 → 跨集群搜索」查找 Pod、Deployment、Service、StatefulSet 和 Node。搜索链接包含筛选条件，详情在新标签页中打开对应集群。
- 在「关于 CiliKube」中核对前后端版本、查看构建信息。版本不同会显示提醒。
- 各标签页独立选择目标集群。编辑 YAML 遇到版本冲突时保留草稿，快照恢复前可预览对象，默认排除 Secret。
- [定向调查](api/v1/README.md#workload-investigations)固定集群和对象 UID。核对 Deployment 历史模板后可手动预演回退。普通对话可能向已配置的模型提供历史和工具结果。
- 通过[只读报告](api/v1/README.md#read-only-reports)检查升级风险、Argo CD 漂移、服务端点、七日用量和可选的 OpenCost 分摊。
- 在「安全与合规」按工作负载、严重度、例外到期日筛选 Trivy 和 Kyverno 报告并复查。从告警或 Pod 进入「历史日志」，查询 Loki 保留的日志，按配置跳转到追踪平台。
- 从 PVC 查看[存储诊断与卷快照](api/v1/README.md#storage-diagnostics-and-snapshots)，创建卷快照需要服务端预演和用户确认。管理员可在审计页查看[保留与外送](api/v1/README.md#audit-retention-and-delivery)。自动清理和 HTTPS 外送默认关闭，接入方式见 [Helm 配置](deployments/helm/README.md#compliance-logs-storage-and-audit)。
- 批量变更工作负载前逐项预演，按批次编号查[审计记录](api/v1/README.md#audit-history)。在个人资料中管理验证器和 Passkey。
- 通过[项目与团队](api/v1/README.md#projects-and-operations)分配命名空间预算并按 OIDC 组授权。管理员可核对插件版本和权限，在模拟环境预演分批升级，确认健康达标后再放行。
- 查看 [Velero 和 CSI 备份证据](api/v1/README.md#volume-recovery-drills)，隔离恢复专用样本卷并导出演练报告。[PostgreSQL 多副本](deployments/helm/README.md#high-availability)共享确认票据和任务租约，SQLite 继续用于单实例。
- 使用[隔离集成测试](tests/integration/README.md)在两套临时 Kubernetes API Server 上验证生产构建的控制台。

## 控制台预览

**TRON Light** · 在集群概览中查看值班待办、近期事件与资源用量。

![TRON Light 浅色概览，展示 prod-east 模拟集群的待办、事件与节点用量](docs/tron/zh-overview-light.png)

<details>
<summary>查看告警中心、Pod 排障和只读 AI 工作台</summary>

![TRON 告警中心，按来源查看模拟告警](docs/tron/zh-alerts-dark.png)

![TRON Light 的 Pod 排障视图，显示异常状态、重启次数和日志入口](docs/tron/zh-pods-light.png)

![TRON 只读 AI 工作台，显示当前集群、命名空间和模拟模型](docs/tron/zh-ai-dark.png)

</details>

## 🚀 技术架构

**系统要求**:
- Node.js 24.x, pnpm 10.33.0
- Go >= 1.26.0 及 CGO 所需的 C 编译器
- Kubernetes / kubectl 1.36.2 （测试版本）
- Kubernetes / kubectl 1.36.2（与 client-go 对齐）

**前端架构**:
- **核心技术**: `React 19` `TypeScript 7` `Vite 8` `Tailwind CSS 4`
- **数据 / 路由**: `TanStack Query` `React Router`
- **动效 / 图表**: `Framer Motion` `Recharts`
- **HTTP 客户端**: `Axios`
- 原 Vue 前端仍保留在独立仓库 [cilikube-web](https://github.com/ciliverse/cilikube-web)

**后端架构**:
- **框架**: `Go` `Gin`
- **Kubernetes 集成**: `client-go`
- **身份认证**: `JWT`
- **实时通信**: `Gorilla WebSocket`
- **配置管理**: `Viper`
- **日志系统**: `Zap Logger`
- **AI**: mock / OpenAI 兼容 SSE（只读工具调用）

## ✨ 现有功能

- **AI 工作台**: 登录首页、SSE 对话、只读工具、Skill（含 `/` 与自定义）、资源页「用 AI 调查」、会话历史、一键进控制台
- **应用市场**: Helm Chart 目录与搜索、仓库管理、Chart README 与默认 values、安装与升级、已安装 Release 的回滚与卸载
- **集群总览**: 多集群健康卡片、环境标签、单卡 AI 巡检 / 舰队巡检
- **认证与权限**: JWT 登录、GitHub OAuth（可选）、Casbin RBAC；用户 / 角色 / 系统设置；安全审计
- **导航**: 管理员按角色控制侧栏可见性、用户自行排序与隐藏、上下文栏按路由作用域显隐
- **多集群**: 集群导入与切换、本地 kubeconfig 上下文导入
- **概览与检索**: 全局资源搜索、Events 事件流
- **集群资源**:
  - Nodes（cordon / uncordon / drain、污点与标签）/ Namespaces / CRDs
  - Workloads：Pods（日志 / Web 终端）、Deployments、StatefulSets、DaemonSets、ReplicaSets、ReplicationControllers、PodTemplates、Jobs、CronJobs、HPA、PDB
  - Network：Services、Endpoints、EndpointSlices、Ingress、IngressClasses、ServiceCIDRs、GatewayClasses、Gateways、HTTPRoutes、NetworkPolicies
  - Config：ConfigMaps、Secrets、ServiceAccounts、ResourceQuotas、LimitRanges、Mutating / ValidatingWebhooks
  - Storage：PV / PVC / StorageClass、VolumeAttachments、CSIDrivers、CSINodes
  - Scheduling：PriorityClasses、RuntimeClasses、Leases
  - Access：Roles、RoleBindings、ClusterRoles、ClusterRoleBindings
- **可观测与运维**: Monitoring（Prometheus）、Topology、Timeline、审计、API Proxy、资源 YAML 查看 / 编辑
- **多主题 / 中文界面**

## 💻 本地开发

### 环境准备
1. 安装 [Node.js](https://nodejs.org/) (24.x) 和 [pnpm](https://pnpm.io/) (10.33.0)
2. 安装 [Go](https://go.dev/) (>=1.26)
3. 拥有一个 Kubernetes 集群，并配置好 kubeconfig 文件 (默认读取 `~/.kube/config`)

### 运行前端
```bash
# 进入前端目录（本仓库 monorepo 下的 web/）
cd web
# 安装依赖
pnpm install --frozen-lockfile
# 启动开发服务器
pnpm dev
```

访问 http://localhost:8888 即可看到前端界面。

### 运行后端
```bash
# 在仓库根目录
# 运行后端服务 (默认监听 8080 端口)
# 配置文件在 configs/config.yaml 中修改
go run cmd/server/main.go
```

### 构建项目
```bash
# 构建前端生产环境包 (输出到 web/dist)
cd web
pnpm build

# 构建后端可执行文件
cd ..
go build -o bin/cilikube cmd/server/main.go
```

### 集成测试

按[隔离测试说明](tests/integration/README.md)准备依赖后运行 `make test-integration`。脚本使用两套临时 Kubernetes API Server 和 Chromium，无需现有集群。

### 版本维护

以根目录的 `VERSION` 为准。修改后执行 `make sync-version` 同步 Web、桌面端、部署清单和 Chart，再用 `make check-version` 核对。Go 编译时嵌入版本号，运行时可用 `CILIKUBE_VERSION` 覆盖。

<details>
<summary>历史版本 v1.0–v1.7</summary>

### v1.7.0

- **健康扫描**：调查员先调用 `scan_health`。覆盖等待原因（CrashLoop、ImagePull、配置缺失）、Pending / Failed Pod、副本没就绪的 Deployment、NotReady 或有压力的节点，以及最近的 Warning 事件。Pod 列表和详情页会在这些原因旁边给一行说明。
- **对话里看指标**：`get_metrics` 读 metrics-server 的 Pod 或节点用量。配了 Prometheus 时，`query_prometheus` 跑一条即时 PromQL；公网演示用模拟曲线回答。
- **只读 MCP**：`POST /api/v1/ai/mcp` 走 MCP streamable HTTP，Cursor 可以列出并调用同一套工具。这套工具不能改集群。用登录后的 Bearer token，并用 `clusterId` 选集群。

```json
{
  "mcpServers": {
    "cilikube": {
      "url": "https://<host>/api/v1/ai/mcp?clusterId=<id>",
      "headers": { "Authorization": "Bearer <token>" }
    }
  }
}
```

### v1.6.0

- **集群终端**：管理员可在控制台打开本机 `kubectl`（使用已保存的集群凭据），或对某个节点拉起临时特权 Pod 进入主机，断开后删除该 Pod
- **浏览器打开 Service**：editor / admin 可把 Service 的 HTTP 端口经 API 代理在新标签页打开
- **身份**：登录可接 TOTP 二次验证、Passkey，以及按配置启用的 LDAP 目录账号（首次登录建成 viewer）
- **插件**：`plugins/<id>/plugin.json` 会在侧栏增加入口；`resources` 里点名的资源详情页也会链到该插件
- **主题工作室**：在内置主题之外，把一套自定义配色保存在浏览器里
- **公网演示**：舰队仍是模拟数据。kubectl 和节点终端只回答一小段只读命令，不会在 API 主机上执行；在浏览器里打开 Service 看到的是演示页；目录账号登录不会去连外部目录

### v1.5.0

- **应用市场**：可搜索的 Helm Chart 目录，装之前先看 Chart README 与默认 values，仓库管理和已安装 Release 也在同一处；入口提到顶栏三段切换（AI / Console / Marketplace），不再藏在控制台里
- **资源覆盖**：新增 15 种资源 —— ReplicaSet、ReplicationController、PodTemplate、Endpoints、EndpointSlice、IngressClass、ServiceCIDR、PriorityClass、RuntimeClass、Lease、Mutating/ValidatingWebhook、VolumeAttachment、CSIDriver、CSINode
- **节点运维**：cordon / uncordon / drain（含驱逐进度）、污点与标签编辑
- **环境 / 应用**：应用分组视图与访问范围管理
- **导航可配置**：管理员按角色隐藏侧栏分组（黑名单式，新功能默认可见）；用户再在自己浏览器里排序或隐藏剩下的菜单
- **上下文栏**：集群与命名空间选择器从拥挤的顶栏挪出来，只在真正按其取值的页面出现
- **UI 重构**：排版与间距重做、表格更紧凑；新增 graphite、carbon 两套中性主题，连同原有八套共十套
- **登录页**：重新设计的网格 / 粒子光场，会跟随页面布局避让
- 字体精简为浏览器默认 + Maple Mono（选 `Maple Mono CN` 时全站统一一种字形）
- 许可证变更为 AGPL-3.0-only

### v1.0.1

- **拓扑图**（Observe）：Ingress → Service → 工作负载 → Pod，Traffic 模式 RPS 流动（含分摊到 Pod）
- **时间线**（Observe）：状态色带 + 实时 Event 标记；Showcase 预置演示历史
- 导航：侧栏分组可折叠；详情页 Back / 浏览器返回与 Logs 控制台历史更合理
- Showcase：kube-dns ↔ coredns 连线，拓扑 Traffic 演示更完整

### v1.0.0

相对此前版本的主要变化：

- **AI 工作台**：登录首页、Skill（精选 / 巡检 / 排障 / 导航 + `/` 菜单 + 自定义 Prompt）、资源页「用 AI 调查」
- **集群总览**：多集群健康卡片、单卡 / 舰队巡检
- **资源控制台**：工作负载 / 网络（含 Gateway API）/ 配置 / 存储 / RBAC、日志与 Web 终端
- **Monitoring**：metrics-server 快照 + Prometheus 时序（Demo 为 Showcase 曲线）
- **桌面客户端**：Windows / macOS / Linux，内嵌后端读本机 kubeconfig
- **多主题**：tron / paper / matrix / amber / nord / sakura / midnight-violet / solarized

</details>

## 🌟 项目支持

感谢您对 CiliKube 的关注。如果您认为本项目对您的 Kubernetes 管理工作具有价值，请考虑为仓库点亮星标 ⭐。社区支持是推动项目持续发展和改进的重要动力。

关注微信公众号**希里安**，获取最新版本发布信息和技术洞察。

## 🤝 贡献者

<a href="https://github.com/ciliverse/cilikube/graphs/contributors">
  <img src="https://contrib.rocks/image?repo=ciliverse/cilikube" />
</a>

我们向所有通过代码贡献、问题报告和功能建议帮助改进 CiliKube 的贡献者表示诚挚的谢意。

## 🏢 赞助支持

本项目的 CDN 加速和安全防护服务由腾讯 EdgeOne 慷慨赞助。

<a href="https://edgeone.ai/zh?from=github">
  <img src="https://edgeone.ai/media/34fe3a45-492d-4ea4-ae5d-ea1087ca7b4b.png" alt="EdgeOne" width="350" height="50">
</a>

## 🎨 历史界面（Vue）

<details>
<summary>点击查看历史 Vue 截图</summary>

<table>
  <tr>
    <td width="50%">
      <img src="docs/login.png" alt="登录界面" width="100%">
      <p align="center"><strong>登录界面</strong></p>
    </td>
    <td width="50%">
      <img src="docs/dashboard.png" alt="仪表盘" width="100%">
      <p align="center"><strong>仪表盘概览</strong></p>
    </td>
  </tr>
  <tr>
    <td width="50%">
      <img src="docs/cilikube12.png" alt="导航菜单" width="100%">
      <p align="center"><strong>导航菜单</strong></p>
    </td>
    <td width="50%">
      <img src="docs/cluster.png" alt="集群管理" width="100%">
      <p align="center"><strong>集群管理</strong></p>
    </td>
  </tr>
  <tr>
    <td width="50%">
      <img src="docs/pod.png" alt="Pod管理" width="100%">
      <p align="center"><strong>Pod 管理</strong></p>
    </td>
    <td width="50%">
      <img src="docs/shell.png" alt="Web终端" width="100%">
      <p align="center"><strong>Web 终端</strong></p>
    </td>
  </tr>
</table>

</details>

## 🤝 贡献指南

我们欢迎各种形式的贡献！如果您想参与改进 CiliKube，请：

1. Fork 本仓库
2. 创建您的特性分支 (`git checkout -b feature/AmazingFeature`)
3. 提交您的更改 (`git commit -m 'feat: Add some AmazingFeature'`) - 请遵循 Git 提交规范
4. 将您的分支推送到 Github (`git push origin feature/AmazingFeature`)
5. 提交 Pull Request

### Git 提交规范

请遵循 Conventional Commits 规范：

- `feat`: 新增功能
- `fix`: 修复 Bug
- `perf`: 性能优化
- `style`: 代码样式调整（不影响逻辑）
- `refactor`: 代码重构
- `revert`: 撤销更改
- `test`: 添加或修改测试
- `docs`: 文档或注释修改
- `chore`: 构建流程、依赖管理等杂项更改
- `workflow`: 工作流改进
- `ci`: CI/CD 配置相关
- `types`: 类型定义修改
- `wip`: 开发中的提交（不建议合入主分支）

## 📞 联系方式

- Email: cilliantech@gmail.com
- Website: https://www.cillian.website
- 公众号: 希里安

<img src="docs/wechat400x400.png" width="100" height="100" />

## 📜 许可证

本项目基于 GNU Affero General Public License v3.0 开源。

[![License](https://img.shields.io/badge/License-AGPL--3.0-red.svg)](./LICENSE)

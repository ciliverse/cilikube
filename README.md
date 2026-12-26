<div align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/tron/logo-dark.png">
    <img alt="CiliKube" width="96" height="96" src="docs/tron/logo-light.png">
  </picture>
  <h1>CiliKube</h1>
  <span>English | <a href="./README.zh-CN.md">中文</a></span>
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

CiliKube is an open-source Kubernetes console for teams managing multiple clusters. Follow an alert to a Pod, inspect logs and events with the read-only AI investigator, then review and confirm changes in the console.

[Try the simulated fleet](https://cilikube.cillian.website) · [Server v1.8.0](https://github.com/ciliverse/cilikube/releases/tag/v1.8.0) · [Desktop](https://github.com/ciliverse/cilikube/releases/tag/v1.8.0-desktop.1) · [Deployment](deployments/README.md) · [API guide](api/v1/README.md)

**[Try TRON in the live demo](https://cilikube.cillian.website)** · Preview the 1.9 interface with simulated data. Choose **TRON Light** on the sign-in page or use the sun and moon buttons in the top bar to switch modes. Downloads and container images remain at 1.8.0.

![TRON fleet view with node health, unhealthy Pods and warning events across three simulated clusters](docs/tron/en-fleet-dark.png)

[View the same fleet in TRON Light](docs/tron/en-fleet-light.png)

## Get CiliKube 1.8.0

**[AI compatibility fix #152](https://github.com/ciliverse/cilikube/issues/152)** · The 1.8.0 packages and images were refreshed on December 26, 2026. An empty OpenAI model now defaults to `gpt-6-luna`. If you pinned `gpt-4o-mini`, clear Model under **Settings → AI** and save, or select a model your provider supports. Mock stays local. [Refresh an existing 1.8.0 installation](deployments/README.md#refreshing-180).

| Distribution | Download |
| --- | --- |
| Linux server with console | [amd64](https://github.com/ciliverse/cilikube/releases/download/v1.8.0/CiliKube-1.8.0-linux-amd64.tar.gz) · [arm64](https://github.com/ciliverse/cilikube/releases/download/v1.8.0/CiliKube-1.8.0-linux-arm64.tar.gz) · [Setup](deployments/linux/README.md) |
| Offline Docker images | [amd64](https://github.com/ciliverse/cilikube/releases/download/v1.8.0/CiliKube-1.8.0-images-linux-amd64.tar.gz) · [arm64](https://github.com/ciliverse/cilikube/releases/download/v1.8.0/CiliKube-1.8.0-images-linux-arm64.tar.gz) · [compose.yaml](https://github.com/ciliverse/cilikube/releases/download/v1.8.0/compose.yaml) |
| Kubernetes | [Helm Chart 1.8.0](https://github.com/ciliverse/cilikube/releases/download/v1.8.0/cilikube-1.8.0.tgz) · [Manifests](deployments/kubernetes/README.md) |
| Windows x64 | [Setup](https://github.com/ciliverse/cilikube/releases/download/v1.8.0-desktop.1/CiliKube-1.8.0-win-x64-setup.exe) · [Portable](https://github.com/ciliverse/cilikube/releases/download/v1.8.0-desktop.1/CiliKube-1.8.0-win-x64-portable.exe) |
| macOS | [Apple Silicon DMG](https://github.com/ciliverse/cilikube/releases/download/v1.8.0-desktop.1/CiliKube-1.8.0-mac-arm64.dmg) · [Intel DMG](https://github.com/ciliverse/cilikube/releases/download/v1.8.0-desktop.1/CiliKube-1.8.0-mac-x64.dmg) |
| Linux x64 | [AppImage](https://github.com/ciliverse/cilikube/releases/download/v1.8.0-desktop.1/CiliKube-1.8.0-linux-x86_64.AppImage) |
| SHA-256 | [Server, images and chart](https://github.com/ciliverse/cilikube/releases/download/v1.8.0/SHA256SUMS) · [Desktop](https://github.com/ciliverse/cilikube/releases/download/v1.8.0-desktop.1/SHA256SUMS) |

Verify the matching checksums before installing. Desktop packages are unsigned. On a new private installation sign in with `admin` / `12345678` and change the password immediately. The public Showcase uses separate demo accounts and simulated data.

**Upgrading from 1.7** · Back up the database, uploads, configuration and keys before first start. Keep the original encryption key and deploy matching web and server versions. SQLite supports one instance. Review the [PostgreSQL requirements](deployments/helm/README.md#high-availability) before scaling.

## Run with Docker Compose

Download [compose.yaml](https://github.com/ciliverse/cilikube/releases/download/v1.8.0/compose.yaml) into a fresh directory. The console listens on <http://127.0.0.1:8088> and proxies requests to the backend. Only generate keys for a **new** installation.

```bash
umask 077
if [ ! -e .env ]; then
  printf 'JWT_SECRET=%s\nENCRYPTION_KEY=%s\n' "$(openssl rand -hex 32)" "$(openssl rand -hex 16)" > .env
fi
docker compose -f compose.yaml up -d --wait
curl -fsS http://127.0.0.1:8088/api/v1/system/version
```

The images below support Linux amd64 and arm64. For an offline installation, [load the matching archive](deployments/docker/README.md) and use `--pull never`. The volume probe is only for dedicated recovery samples.

```text
ghcr.io/ciliverse/cilikube:v1.8.0
ghcr.io/ciliverse/cilikube-web:v1.8.0
ghcr.io/ciliverse/cilikube:volume-check-v1.8.0
```

## Install with Helm

Follow the [Helm guide](deployments/helm/README.md#quick-start) to prepare `~/.cilikube-values.yaml` with private keys and review the Kubernetes permissions. Use a dedicated namespace and a writable storage class.

```bash
helm repo add ciliverse https://charts.cillian.website
helm repo update ciliverse
helm upgrade --install cilikube ciliverse/cilikube --version 1.8.0 \
  -n cilikube --create-namespace -f "$HOME/.cilikube-values.yaml" --wait
kubectl -n cilikube port-forward svc/cilikube-frontend 8888:80
```

## Desktop

The [desktop app](desktop/README.md) runs the console and a local Go server on loopback. Use **Connect cluster** to import a context from your kubeconfig. Back up the application data directory before upgrading. Windows SmartScreen and macOS Gatekeeper may warn about unsigned builds.

## What’s new in v1.8.0

- Use **Appearance & layout** in the account menu to style and reorder navigation. Pin pages directly from the sidebar.
- Filter the fleet to clusters needing attention and retry individual cards. In the cluster overview, customize the dashboard layout and refresh interval and inspect six component and API checks.
- Open **Alert center** for cluster warnings, platform alerts and Alertmanager. Database mode retains acknowledgements, silences, recovery history and webhook retries. Read status and dashboard preferences are browser-local per account. [Integration guide in Chinese](docs/design/alert-center.zh-CN.md)
- Press `Ctrl+K` or `⌘K` to open recent and pinned pages, then type to search menus and resources in the selected cluster. Recent pages store only menu paths for the current tab.
- [Resource lists](api/v1/README.md#resource-pages-and-favorites) start at 100 items per page. Use `Alt+/` to filter, choose columns and star objects across pages. Going back from details restores the previous position for up to five minutes. Optional 30-second refresh runs only on the first regular page.
- [Delete confirmation](api/v1/README.md#conditional-resource-deletion) pins the reviewed cluster, object UID and version. A concurrent edit or replacement requires a new review. The console never falls back to a name-only delete.
- Use **Cross-cluster search** for Pods, Deployments, Services, StatefulSets and Nodes. Shared links include the filters. Results open the target cluster in a new tab.
- Open **About CiliKube** to compare web and server versions, inspect build metadata and identify mismatched deployments.
- Each tab keeps its own cluster. YAML conflicts preserve drafts. You can preview objects before a restore, and snapshots exclude Secrets by default.
- [Targeted investigations](api/v1/README.md#workload-investigations) bind the target cluster and object UID. Review retained Deployment templates before previewing a rollback. Ordinary chat may share history and tool output with the configured provider.
- Check upgrade risks, Argo CD drift, service endpoints, seven-day usage and optional OpenCost allocations in [read-only reports](api/v1/README.md#read-only-reports).
- In **Security & compliance**, filter Trivy and Kyverno findings by workload, severity and exception expiry. Open **Log history** from an alert or Pod to search retained Loki streams and follow a configured trace link.
- From a PVC, inspect its [storage binding and volume snapshots](api/v1/README.md#storage-diagnostics-and-snapshots). The optional creation flow requires a server dry run and explicit confirmation. Administrators can check [audit retention and delivery](api/v1/README.md#audit-retention-and-delivery). Automatic pruning and HTTPS delivery default to off. See [Helm configuration](deployments/helm/README.md#compliance-logs-storage-and-audit).
- Preview workload batches and trace the outcome by batch ID in the [audit history](api/v1/README.md#audit-history). Manage authenticator codes and passkeys in your profile.
- Manage [team membership, namespace budgets and OIDC group access](api/v1/README.md#projects-and-operations). Review local plugin compatibility and permissions. Rehearse upgrades with simulated batches and check health before approving each group.
- Inspect [Velero and CSI evidence](api/v1/README.md#volume-recovery-drills), restore a dedicated sample volume in isolation and export its drill report. [PostgreSQL replicas](deployments/helm/README.md#high-availability) share confirmations and coordinate jobs. SQLite remains single-instance.
- Run [the isolated integration tests](tests/integration/README.md) against two disposable Kubernetes API servers and the production console.

## Console preview

**TRON Light** · Check pending work, recent events and resource usage in the cluster overview.

![TRON Light overview with pending tasks, events and node usage for the simulated prod-east cluster](docs/tron/en-overview-light.png)

<details>
<summary>View the alert center, Pod triage and read-only AI workspace</summary>

![TRON alert center with simulated alerts grouped by source](docs/tron/en-alerts-dark.png)

![TRON Light Pod triage with failure states, restart counts and log shortcuts](docs/tron/en-pods-light.png)

![TRON read-only AI workspace showing the current cluster, namespace and mock model](docs/tron/en-ai-dark.png)

</details>

## 🚀 Technology Stack

**System Requirements**:
- Node.js 24.x, pnpm 10.33.0
- Go >= 1.26.0 with CGO and a C compiler
- Kubernetes / kubectl 1.36.2 (tested API version)
- Kubernetes / kubectl 1.36.2 (client-go aligned)

**Frontend Architecture**:
- **Core**: `React 19` `TypeScript 7` `Vite 8` `Tailwind CSS 4`
- **Data / Routing**: `TanStack Query` `React Router`
- **Motion / Charts**: `Framer Motion` `Recharts`
- **HTTP Client**: `Axios`
- The previous Vue UI remains in [cilikube-web](https://github.com/ciliverse/cilikube-web)

**Backend Architecture**:
- **Framework**: `Go` `Gin`
- **Kubernetes Integration**: `client-go`
- **Authentication**: `JWT`
- **Real-time Communication**: `Gorilla WebSocket`
- **Configuration**: `Viper`
- **Logging**: `Zap Logger`
- **AI**: mock / OpenAI-compatible SSE (read-only tool calls)

## ✨ Current Features

- **AI workspace**: home after login, SSE chat, read-only tools, Skills (`/` + custom), Investigate-with-AI, session history, jump into console
- **Marketplace**: Helm chart catalog with search and repository management, chart README / default values, install and upgrade, installed releases with rollback and uninstall
- **Fleet overview**: multi-cluster health cards, env tags, per-card / fleet AI inspect
- **Auth & RBAC**: JWT login, optional GitHub OAuth, Casbin roles; user / role / settings admin; security audit log
- **Navigation**: per-role sidebar visibility for admins, per-user reordering and hiding, context bar scoped to the route
- **Multi-cluster**: import and switch clusters, local kubeconfig context import
- **Overview & search**: global resource search, Events stream
- **Cluster resources**:
  - Nodes (cordon / uncordon / drain, taints and labels) / Namespaces / CRDs
  - Workloads: Pods (logs / web terminal), Deployments, StatefulSets, DaemonSets, ReplicaSets, ReplicationControllers, PodTemplates, Jobs, CronJobs, HPA, PDB
  - Network: Services, Endpoints, EndpointSlices, Ingress, IngressClasses, ServiceCIDRs, GatewayClasses, Gateways, HTTPRoutes, NetworkPolicies
  - Config: ConfigMaps, Secrets, ServiceAccounts, ResourceQuotas, LimitRanges, Mutating / ValidatingWebhooks
  - Storage: PV / PVC / StorageClass, VolumeAttachments, CSIDrivers, CSINodes
  - Scheduling: PriorityClasses, RuntimeClasses, Leases
  - Access: Roles, RoleBindings, ClusterRoles, ClusterRoleBindings
- **Observe & ops**: Monitoring (Prometheus), Topology, Timeline, Audit, API Proxy, resource YAML view / edit
- **Themes / Chinese UI**

## 💻 Local Development

### Environment Preparation
1. Install [Node.js](https://nodejs.org/) (24.x) and [pnpm](https://pnpm.io/) (10.33.0)
2. Install [Go](https://go.dev/) (>=1.26)
3. Have a Kubernetes cluster and configure the kubeconfig file (defaults to reading `~/.kube/config`)

### Running the Frontend
```bash
# Navigate to the frontend directory (monorepo path: web/)
cd web
# Install dependencies
pnpm install --frozen-lockfile
# Start the development server
pnpm dev
```

Visit http://localhost:8888 to see the frontend interface.

### Running the Backend
```bash
# From the repository root
# Run the backend service (listens on port 8080 by default)
# Configuration files are modified in configs/config.yaml
go run cmd/server/main.go
```

### Building the Project
```bash
# Build frontend production package (output to web/dist)
cd web
pnpm build

# Build backend executable
cd ..
go build -o bin/cilikube cmd/server/main.go
```

### Integration tests

Follow the [isolated test setup](tests/integration/README.md) to run `make test-integration` with two temporary Kubernetes API servers and Chromium. No existing cluster is required.

### Version maintenance

Edit `VERSION` at the repository root, run `make sync-version` to update the web, desktop, manifests and chart, then run `make check-version`. The Go binary embeds the version. Set `CILIKUBE_VERSION` to override it at runtime.

<details>
<summary>Earlier releases, v1.0–v1.7</summary>

### v1.7.0

- **Health scan**: the investigator calls `scan_health` first — waiting reasons (CrashLoop, ImagePull, missing config), Pending and Failed pods, deployments with unavailable replicas, NotReady or pressured nodes, and recent Warning events. Pod lists and the detail page show a one-line cause next to those reasons.
- **Metrics in the conversation**: `get_metrics` reads metrics-server for a pod or a node. `query_prometheus` runs one instant PromQL query when Prometheus is configured; the public exhibit answers with its simulated series.
- **Read-only MCP**: `POST /api/v1/ai/mcp` speaks MCP streamable HTTP, so Cursor can list and call the same tools. Nothing in that set can change the cluster. Use the logged-in Bearer token and `clusterId`.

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

- **Cluster shell**: admins can open a local `kubectl` (stored cluster credential) or a temporary privileged pod on a node; the pod is deleted on disconnect
- **Open Service in browser**: editors and admins can open a Service HTTP port through the API proxy
- **Identity**: TOTP as a second factor, passkeys, and optional LDAP directory login (first sign-in creates a viewer)
- **Plugins**: each `plugins/<id>/plugin.json` adds a sidebar entry, and named resources link to it from the detail page
- **Theme studio**: save a custom palette in the browser, on top of the built-in themes
- **Public exhibit**: the demo fleet stays simulated. kubectl and node shells answer a small read-only set and never run on the API host; opening a Service shows an exhibit page; a directory account signs in without contacting an external directory

### v1.5.0

- **Marketplace**: a Helm chart catalog you can search, read (chart README and default values), and install from — promoted to a three-way top switcher (AI / Console / Marketplace) rather than buried in the console; repositories and installed releases are managed in the same place
- **Resource coverage**: 15 more kinds — ReplicaSets, ReplicationControllers, PodTemplates, Endpoints, EndpointSlices, IngressClasses, ServiceCIDRs, PriorityClasses, RuntimeClasses, Leases, Mutating/ValidatingWebhooks, VolumeAttachments, CSIDrivers, CSINodes
- **Node operations**: cordon / uncordon / drain with eviction progress, taint and label editing
- **Environments / Applications**: app-group surfaces and access-scope management
- **Configurable navigation**: admins hide sidebar groups per role (a blocklist, so new features stay visible by default); each user can then reorder or hide what remains in their own browser
- **Scoped context bar**: cluster and namespace pickers left the crowded topbar and now appear only on routes that are actually scoped
- **UI overhaul**: reworked typography and spacing, denser tables, and two neutral themes (graphite, carbon) joining the existing eight
- **Login**: redesigned lattice / particle field that reacts to the page layout
- Fonts simplified to browser default + Maple Mono (`Maple Mono CN` applies one face to every surface)
- License moved to AGPL-3.0-only

### v1.0.1

- **Topology** (Observe): Ingress → Service → Workload → Pod graph, Traffic mode with RPS flow (incl. fan-out to pods)
- **Timeline** (Observe): status segments + live Event markers; Showcase backfills demo history
- Nav UX: collapsible sidebar groups; reliable detail Back / browser history with Logs console
- Showcase: kube-dns ↔ coredns wiring so Topology Traffic demos cleanly

### v1.0.0

Highlights vs earlier releases:

- **AI workspace**: home after login, Skills (Featured / Inspect / Troubleshoot / Navigate + `/` menu + custom prompts), **Investigate with AI** from resources
- **Fleet overview**: multi-cluster health cards, per-card / fleet inspect
- **Resource console**: workloads / networking (incl. Gateway API) / config / storage / RBAC, logs & web terminal
- **Monitoring**: metrics-server snapshots + Prometheus series (Showcase curves on the public demo)
- **Desktop apps**: Windows / macOS / Linux with embedded backend reading local kubeconfig
- **Themes**: tron / paper / matrix / amber / nord / sakura / midnight-violet / solarized

</details>

## 🌟 Project Support

We appreciate your interest in CiliKube. If you find this project valuable for your Kubernetes management needs, please consider starring the repository ⭐. Community support drives continuous development and improvement.

Stay updated with the latest releases and technical insights by following our WeChat Official Account **希里安**.

## 🤝 Contributors

<a href="https://github.com/ciliverse/cilikube/graphs/contributors">
  <img src="https://contrib.rocks/image?repo=ciliverse/cilikube" />
</a>

We extend our gratitude to all contributors who have helped improve CiliKube through code contributions, bug reports, and feature suggestions.

## 🏢 Sponsorship

This project's CDN acceleration and security protection services are generously sponsored by Tencent EdgeOne.

<a href="https://edgeone.ai/zh?from=github">
  <img src="https://edgeone.ai/media/34fe3a45-492d-4ea4-ae5d-ea1087ca7b4b.png" alt="EdgeOne" width="350" height="50">
</a>

## 🎨 Previous UI (Vue)

<details>
<summary>Click to view historical Vue screenshots</summary>

<table>
  <tr>
    <td width="50%">
      <img src="docs/login.png" alt="Login" width="100%">
      <p align="center"><strong>Login Interface</strong></p>
    </td>
    <td width="50%">
      <img src="docs/dashboard.png" alt="Dashboard" width="100%">
      <p align="center"><strong>Dashboard Overview</strong></p>
    </td>
  </tr>
  <tr>
    <td width="50%">
      <img src="docs/cilikube12.png" alt="Navigation" width="100%">
      <p align="center"><strong>Navigation Menu</strong></p>
    </td>
    <td width="50%">
      <img src="docs/cluster.png" alt="Cluster" width="100%">
      <p align="center"><strong>Cluster Management</strong></p>
    </td>
  </tr>
  <tr>
    <td width="50%">
      <img src="docs/pod.png" alt="Pods" width="100%">
      <p align="center"><strong>Pod Management</strong></p>
    </td>
    <td width="50%">
      <img src="docs/shell.png" alt="Shell" width="100%">
      <p align="center"><strong>Web Terminal</strong></p>
    </td>
  </tr>
</table>

</details>

## 🤝 Contribution Guide

We welcome contributions of all forms! If you'd like to help improve CiliKube, please:

1. Fork this repository
2. Create your feature branch (`git checkout -b feature/AmazingFeature`)
3. Commit your changes (`git commit -m 'feat: Add some AmazingFeature'`) - Please follow the Git Commit Guidelines
4. Push your branch to your fork (`git push origin feature/AmazingFeature`)
5. Submit a Pull Request

### Git Commit Guidelines

Please follow the Conventional Commits specification:

- `feat`: Add new features
- `fix`: Fix issues/bugs
- `perf`: Optimize performance
- `style`: Change the code style without affecting the running result
- `refactor`: Refactor code
- `revert`: Revert changes
- `test`: Test related, does not involve changes to business code
- `docs`: Documentation and Annotation
- `chore`: Updating dependencies/modifying scaffolding configuration, etc.
- `workflow`: Workflow Improvements
- `ci`: CICD related changes
- `types`: Type definition changes
- `wip`: Work in progress (should generally not be merged)

## 📞 Contact

- Email: cilliantech@gmail.com
- Website: https://www.cillian.website
- WeChat: 希里安

<img src="docs/wechat400x400.png" width="100" height="100" />

## 📜 License

This project is licensed under the GNU Affero General Public License v3.0.

[![License](https://img.shields.io/badge/License-AGPL--3.0-red.svg)](./LICENSE)

# 告警中心接入与验收

打开 `/alerts`，按来源查看告警。页面每 30 秒刷新一次，展示当前条件下最近 200 条记录。搜索和未读筛选作用于本次返回的记录。

| 来源 | 范围 | 状态管理 |
| --- | --- | --- |
| 集群事件 | 当前集群和命名空间中的 Kubernetes Warning | 保留在 Kubernetes 中。重复次数或时间变化会重新标记未读 |
| 平台告警 | 平台安全与系统告警 | 数据库模式下支持确认、静默和手动标记恢复。同类型告警在 10 分钟内去重 |
| Alertmanager | 当前集群，需要全集群读取权限 | 按集群和指纹聚合。接收 firing 和 resolved，忽略重复及过期推送。新一轮触发会清除上一轮确认 |

标记已读只影响当前账号在本机浏览器的显示。管理员可确认告警、静默 1 小时或取消静默。静默暂停 CiliKube 的待发送通知，无法撤回已投递或正在发送的消息。上游 Alertmanager 规则和通知策略保持不变。变更记录显示最近 50 次操作。状态已变化时，过期的操作返回 409，刷新核对后再提交。

## 存储与部署

服务端使用数据库存储时，启动会自动创建 `monitoring_alerts` 和 `alert_changes`。请在升级前备份数据库。SQLite 容器应持久化 `/app/data`。内存存储仅提供临时平台记录。外部收发都需要数据库，默认关闭。以下配置通过后端进程环境注入，变更后重启后端。使用部署环境的密钥管理功能，避免把凭据提交到 Git。

## 接收 Alertmanager 推送

1. 从集群管理接口 `GET /api/v1/clusters` 确认目标集群的 ID。每个集群分配独立随机令牌，例如使用 `openssl rand -hex 32`。令牌最短 32 字符，不能包含空白或在多个集群之间复用。
2. 后端环境变量 `CILIKUBE_ALERTMANAGER_TOKENS` 使用 JSON 对象，键为集群 ID，值为对应令牌。把同一枚令牌挂载到对应 Alertmanager 的凭据文件中。
3. 在现有 Alertmanager 配置的 receivers 列表加入下列接收器，替换域名和集群 ID，再按现有路由策略引用。使用 HTTPS 并限制来源网络。接收地址按令牌绑定集群，忽略推送中的集群标签。

```yaml
receivers:
  - name: cilikube
    webhook_configs:
      - url: https://console.example.com/api/v1/integrations/alertmanager/CLUSTER_ID
        send_resolved: true
        http_config:
          authorization:
            type: Bearer
            credentials_file: /etc/alertmanager/secrets/cilikube-token
```

每次接收最多 1 MiB、200 条告警。超限或任一成员无效时整批拒绝。发送端应控制分组大小，避免截断。每条告警需提供 fingerprint、labels.alertname、status、startsAt，恢复还需提供 endsAt。正文优先使用 annotations.summary，缺失时读取 annotations.description。避免在摘要和描述中包含密钥。到 `/alerts?source=alertmanager` 核对当前集群、状态和变更记录。

## 向外部 Webhook 投递

将 `CILIKUBE_ALERT_WEBHOOK_URL` 设置为可信的 HTTPS 接收地址。它是平台级统一出口，可收到平台及所有已接入集群的告警摘要。接收方需具备相应的数据访问权限。地址不接受用户名、密码或片段，投递不跟随重定向。入站令牌不会转发。

每 30 秒最多处理 20 个到期任务。POST JSON 含 id、deliveryId、clusterId、fingerprint、source、level、title、description、resolved、timestamp。接收方按 `Idempotency-Key` 去重，成功返回 2xx。单次超时 5 秒，失败后依次等待至少 30、60、120、240 秒，最多尝试 5 次。重启保留进度。每条告警仅投递最新状态，恢复会替代旧的待发触发通知。操作轨迹保存在变更记录中。切换出口前应检查待发任务，避免向新地址发送历史内容。

## 上线复核

使用隔离测试集群分别演练触发、重复推送、静默、解除、恢复和延迟重放。验证命名空间受限用户无法读取集群级 Alertmanager 告警，普通用户无法变更状态。接收端先返回 503 再改为 204，核对重试标识与重启后的状态。生产部署仍需根据告警量评估保留周期和数据库容量，当前未启用自动清理。

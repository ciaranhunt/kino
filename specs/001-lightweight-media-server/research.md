# Research: 轻量个人媒体服务器

## Decision: 单进程 Go HTTP 服务及内置 Web UI

**Rationale**: 符合轻量部署目标，统一页面、API、媒体访问授权；标准库避免引入单独前端运行时。

**Alternatives considered**: SPA 加独立 API 需要额外构建和部署；微服务不适合单节点家庭规模。

## Decision: SQLite 本地持久化

**Rationale**: 无需安装外部数据库，方便备份及容器卷持久化；数据库存索引和观看状态，不存媒体内容。

**Alternatives considered**: JSON 难处理关系、并发和授权查询；PostgreSQL 会增加安装依赖。实现 spike 比较纯 Go 与 CGO 驱动，并验证目标架构、备份、并发和 migration。

### Phase 2 driver spike result

选择 modernc.org/sqlite v1.64.0。该版本声明 Go 1.26 最低版本且不要求 CGO；在 Go 1.27.5 下已通过本地 migration 集成测试及 Linux/arm64 交叉构建。对比的 github.com/mattn/go-sqlite3 v1.14.55 声明 Go 1.21 且需要 CGO；当前主机有 amd64 gcc，但无 aarch64-linux-gnu-gcc，交叉构建还需目标 C 工具链。家庭媒体规模优先采用无 CGO、单二进制跨架构构建的便利，性能需在以后基线测试中确认。Go 1.27.5 为本次工具链版本，项目 go directive 定为 1.27.0。

## Decision: 原文件直放和 HTTP Range

**Rationale**: 无需 FFmpeg 运行时，允许兼容浏览器定位播放，符合轻量首版。

**Alternatives considered**: 转码增加 FFmpeg、设备矩阵和硬件运维；以后可在播放能力接口后单独扩展。

## Decision: 自有版本化 API，与领域模型解耦

**Rationale**: 稳定资源 ID 和显式契约方便客户端演进，也为后续 Emby adapter 留边界。

**Alternatives considered**: 直接仿 Emby 会立即扩大到认证、设备、播放会话及历史数据语义；当前未指定目标客户端，也难定义可验证的最小兼容集。

## Decision: 本地 NFO/图片，远程元数据延后

**Rationale**: 无外部账号和网络依赖，仍能利用用户已有的 sidecar 资料。

**Alternatives considered**: 在线 provider 会引入匹配歧义、限流、缓存和密钥管理，可作为以后独立 provider adapter。

## Implementation validation

- SQLite driver 的目标架构和迁移幂等性已验证；并发写入和备份/恢复仍列入发布验收。
- 选择成熟 Argon2id 实现和合理参数，不自行设计密码算法。
- 建立命名样本集，量化标题/年份/季集识别率及误识别率。
- 单独盘点目标 Emby 客户端、认证、API、播放会话、媒体 URL 和历史数据迁移；不阻塞 v1。

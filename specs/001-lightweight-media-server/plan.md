# Implementation Plan: 轻量个人媒体服务器

**Branch**: 001-lightweight-media-server | **Date**: 2026-12-22 | **Spec**: [spec.md](./spec.md)

## Summary

第一版交付一个 Go 单进程家庭媒体服务及内置 Web 界面，闭环覆盖管理员初始化、电影/剧集目录扫描、账号与库授权、浏览搜索、浏览器原文件直放和按用户续播。SQLite 保存索引及用户状态；服务提供自有版本化 v1 HTTP 契约。Emby 客户端兼容、转码、远程元数据和远程服务均不属于本版本。

面向未来替换 Emby：领域模型与 HTTP 表示分开；稳定标识不暴露数据库行号；媒体授权集中在应用用例；传输保留 Range/HEAD 语义。以后可增加 Emby 协议适配层复用目录、授权和播放能力，但这不意味着 v1 已兼容 Emby。

## Technical Context

**Language/Version**: Go 1.27.0 minimum，验证工具链 Go 1.27.5  
**Primary Dependencies**: Go 标准库 HTTP、HTML 模板和嵌入式静态资源；modernc.org/sqlite v1.64.0；golang.org/x/crypto v0.62.0 的 Argon2id。避免单独的前端构建链。  
**Storage**: SQLite 单文件；媒体和图片留在配置目录。  
**Testing**: go test；单元、SQLite 集成、HTTP/Range 与授权契约、端到端 quickstart。  
**Target Platform**: Linux amd64/arm64，Docker 或裸机单进程。  
**Project Type**: 单体 Web 服务（Go 后端与同进程 Web 客户端）。  
**Performance Goals**: 10,000 条目目录/搜索低于 2 秒；兼容样本 3 秒内开始播放。  
**Constraints**: 无外部数据库或云服务依赖；不转码；限制媒体根目录；所有用户和媒体请求都在服务端授权。  
**Scale/Scope**: 单节点家庭部署，电影和剧集，面向数万级条目。

## Constitution Check

本方案按已批准的 .specify/memory/constitution.md v1.0.0 复核：采用单节点优先、外部契约版本化、服务端强制授权、关键行为自动化测试及可恢复持久化。

| Gate | Result | Reason |
|---|---|---|
| 小而内聚的系统 | PASS | 单进程、本地 SQLite，无队列和外部服务 |
| 稳定外部契约 | PASS | 版本化 v1 契约，Emby 兼容留给独立适配器 |
| 默认安全 | PASS | 所有敏感请求检查授权，媒体路径限制在配置根目录 |
| 可验证行为 | PASS | scanner、授权、存储、HTTP Range 均有集成/行为测试任务 |
| 可运维及恢复 | PASS | 有序 migration、扫描失败保留目录、备份恢复文档列入任务 |

## Architecture

依赖方向为 HTTP/Web → Application → Domain；SQLite、扫描器、文件系统和会话实现位于 adapter 层。建议目录：

- cmd/kino：进程入口、配置装配和生命周期。
- internal/app：setup、library、catalog、auth、playback 用例及端口接口。
- internal/domain：用户、媒体库、媒体条目和播放进度规则。
- internal/httpapi/v1：版本化 JSON 与媒体端点。
- internal/web：页面 handler、模板和静态资源。
- internal/store/sqlite：schema migration 和 repository。
- internal/scanner：文件发现、NFO/图片读取及命名解析。
- internal/media：安全路径解析和 Range 传输。
- internal/auth：密码哈希、session cookie 和 CSRF。
- internal/config：启动参数和配置验证。
- migrations、docs：迁移与运维/契约文档。

页面和 v1 API 共用应用用例，避免 handler 直接依赖 SQLite。Emby 适配层未来作为另一种 transport，不写入核心实体的 Emby 专有字段。

## 核心技术决策

- SQLite 保存用户、媒体库、媒体条目、媒体文件索引、扫描、授权和观看进度；媒体不复制到数据库。
- 使用不透明稳定 ID，不公开行号或文件路径作为资源标识；重扫后可匹配的条目保持 ID。
- 扫描使用幂等 upsert；同一媒体库最多一项扫描进行中。低置信度文件不得猜测关联。
- 版本化 HTTP 前缀采用 /api/v1；错误、分页、排序和搜索参数写入契约。只有不兼容变化才升级主版本。
- 浏览器 session 使用 HttpOnly、SameSite cookie；有副作用的请求需 CSRF 防护。密码哈希依赖成熟实现，不自创算法。
- 直放支持 GET、HEAD、Accept-Ranges、单段 Range、206/416、Content-Length、Content-Type 和 ETag/Last-Modified；不做 HLS/DASH 或转码。
- 文件响应前验证登录、媒体库授权和路径仍处在该库根目录内。

## 里程碑

1. 基础安全：配置、SQLite migration、健康检查、首次管理员、登录/session、路径边界测试。
2. 媒体发现：库管理、扫描状态、电影/剧集识别、本地 NFO/图片、重扫同步。
3. 浏览授权：目录、详情、搜索、账号管理、跨库授权隔离。
4. 播放续播：Range 文件服务、Web 播放页、进度和继续观看。
5. 发布验收：Docker/裸机说明、命名样本语料、端到端 quickstart、性能基线。

## Risks and Tradeoffs

- 文件命名多样，样本覆盖率比“支持所有命名”承诺更可验证；误解析必须可见。
- 浏览器 codec 支持各异，首版只能提示不兼容，转码后续再评估。
- Emby 兼容范围依赖目标客户端；稳定自有 API 是隔离边界，不是自动兼容。
- SQLite 适合单节点；多节点和大规模并发扫描不属于首版目标。
- Session、CSRF 和目录逃逸是发布阻断风险，必须有集成测试。

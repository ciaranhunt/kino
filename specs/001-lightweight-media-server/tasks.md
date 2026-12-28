---
description: "轻量个人媒体服务器第一版实施任务"
---

# Tasks: 轻量个人媒体服务器

**Input**: 设计文档来自 specs/001-lightweight-media-server/  
**Prerequisites**: plan.md、spec.md、research.md、data-model.md、contracts/openapi.yaml、quickstart.md  
**测试策略**: Constitution 要求对用户行为、持久化和安全边界做有意义的自动化验证。每个故事先添加会失败的验收测试，再实现功能；使用 go test，HTTP/存储/文件系统交界处使用集成测试。

**任务格式**: 每个任务为 checkbox、顺序 ID、可选并行标记、故事标记和包含精确文件路径的动作。

## Phase 1: Setup（项目初始化）

**目标**：建立可编译、可测试的 Go 项目骨架。

- [x] T001 初始化 Go module 和 Go 版本约束于 go.mod
- [x] T002 创建进程入口和包目录于 cmd/kino/main.go、internal/app、internal/domain、internal/httpapi/v1、internal/web、internal/store/sqlite、internal/scanner、internal/media、internal/auth、internal/config
- [x] T003 [P] 添加常用开发命令和 Go/Docker 忽略规则于 Makefile、.gitignore、.dockerignore

## Phase 2: Foundational（故事共享的阻塞基础）

**目标**：完成持久化、安全、配置和 HTTP 运行基础；此阶段完成后才进入用户故事。

- [x] T004 验证 Linux amd64/arm64 上 SQLite driver 的纯 Go/CGO 取舍并记录选择、备份和并发验证方式于 specs/001-lightweight-media-server/research.md
- [x] T005 定义 User 和 Library 的 SQLite schema 与约束于 migrations/0001_users_libraries.sql；字段逐一遵循 data-model.md 的 User.id、User.name、User.password_hash、User.role、User.enabled、User.created_at、User.updated_at、Library.id、Library.name、Library.type、Library.root_path、Library.enabled、Library.created_at、Library.updated_at
- [x] T006 定义目录索引 schema 于 migrations/0002_media_catalog.sql；字段逐一遵循 data-model.md 的 MediaItem.id、MediaItem.library_id、MediaItem.parent_id、MediaItem.kind、MediaItem.title、MediaItem.sort_title、MediaItem.year、MediaItem.overview、MediaItem.season_number、MediaItem.episode_number、MediaItem.metadata_source、MediaItem.created_at、MediaItem.updated_at、MediaItem.last_seen_scan_id、MediaFile.id、MediaFile.media_item_id、MediaFile.relative_path、MediaFile.size_bytes、MediaFile.modified_at、MediaFile.content_type、MediaFile.etag
- [x] T007 定义访问和状态 schema 于 migrations/0003_access_progress_scans.sql；字段逐一遵循 data-model.md 的 UserLibraryGrant.user_id、UserLibraryGrant.library_id、PlaybackProgress.user_id、PlaybackProgress.media_item_id、PlaybackProgress.position_ms、PlaybackProgress.duration_ms、PlaybackProgress.state、PlaybackProgress.updated_at、Scan.id、Scan.library_id、Scan.status、Scan.started_at、Scan.finished_at、Scan.files_seen、Scan.items_created、Scan.items_updated、Scan.items_removed、Scan.error_summary
- [x] T008 实现有序、可重复执行且遇错停止的 migration runner 于 internal/store/sqlite/migrate.go 和 internal/store/sqlite/migrate_test.go
- [x] T009 [P] 实现已验证配置加载及媒体根目录规范化于 internal/config/config.go 和 internal/config/config_test.go
- [x] T010 [P] 实现结构化日志、request ID 和统一 JSON 错误响应于 internal/httpapi/v1/errors.go、internal/httpapi/v1/middleware.go 和 internal/httpapi/v1/middleware_test.go
- [x] T011 [P] 实现安全密码哈希与恒定时间校验封装于 internal/auth/password.go 和 internal/auth/password_test.go；同时在 go.mod 锁定所选成熟哈希依赖
- [x] T012 实现 session cookie、过期、登出和 CSRF 校验于 internal/auth/session.go、internal/auth/csrf.go 及对应测试
- [x] T013 实现 SQLite repository 连接、关闭、健康检查和稳定不透明 ID 生成于 internal/store/sqlite/store.go、internal/store/sqlite/health.go、internal/domain/id.go
- [x] T014 装配配置、日志、SQLite、会话、路由和健康端点于 cmd/kino/main.go、internal/httpapi/v1/router.go、internal/web/router.go；添加启动与关闭集成测试于 internal/httpapi/v1/router_test.go

## Phase 3: User Story 1 - 配置家庭媒体库（P1，早期 MVP）

**目标**：管理员建立首次账号、配置电影/剧集目录、扫描内容并看到扫描结果。

**独立验收**：干净实例中创建管理员，添加含命名样本的电影和剧集目录，运行扫描后能查看条目数量、层级和问题；重扫反映新增/删除且错误不清空上次完整目录。

### US1 验收测试（先写并确认失败）

- [x] T015 [P] [US1] 为首次管理员创建、重复初始化冲突和登录编写 HTTP 集成测试于 internal/httpapi/v1/setup_test.go
- [x] T016 [P] [US1] 为电影/剧集目录扫描、符号链接跳过、缺失根目录、失败保留旧目录、索引增删变更和同库并发扫描编写测试于 internal/scanner/scan_test.go、internal/httpapi/v1/scan_handlers_test.go、internal/store/sqlite/scan_repository_test.go

### US1 实现

- [x] T017 [US1] 实现首次初始化原子检查、管理员创建和账号 repository 于 internal/app/setup.go、internal/store/sqlite/user_repository.go；User 字段约束引用 data-model.md 的 User.id、User.name、User.password_hash、User.role、User.enabled、User.created_at、User.updated_at
- [x] T018 [US1] 实现 setup/status、setup、session 和 me API 并按 contracts/openapi.yaml 返回状态于 internal/httpapi/v1/us1_handlers.go
- [x] T019 [US1] 实现电影/剧集 Library repository 和用例于 internal/store/sqlite/library_repository.go、internal/app/libraries.go；Library 字段约束引用 data-model.md 的 Library.id、Library.name、Library.type、Library.root_path、Library.enabled、Library.created_at、Library.updated_at
- [x] T020 [US1] 实现库新增/查看/移除 API、仅管理员可读的媒体根路径并保证移除索引不删除媒体文件于 internal/httpapi/v1/us1_handlers.go
- [x] T021 [US1] 实现根目录内安全遍历、符号链接逃逸拒绝和相对路径解析于 internal/scanner/walk.go、internal/media/path.go、internal/media/path_test.go 及相关安全测试
- [x] T022 [US1] 实现常见电影/剧集命名解析和低置信度结果处理于 internal/scanner/parser.go、internal/scanner/parser_test.go
- [x] T023 [US1] 实现本地 NFO 与图片识别和字段优先级于 internal/scanner/local_metadata.go、internal/scanner/local_metadata_test.go
- [x] T024 [US1] 实现 MediaItem/MediaFile repository 幂等 upsert、变化追踪和扫描失败保留旧目录于 internal/store/sqlite/media_repository.go；字段约束引用 data-model.md 的 MediaItem.id、MediaItem.library_id、MediaItem.parent_id、MediaItem.kind、MediaItem.title、MediaItem.sort_title、MediaItem.year、MediaItem.overview、MediaItem.season_number、MediaItem.episode_number、MediaItem.metadata_source、MediaItem.created_at、MediaItem.updated_at、MediaItem.last_seen_scan_id、MediaFile.id、MediaFile.media_item_id、MediaFile.relative_path、MediaFile.size_bytes、MediaFile.modified_at、MediaFile.content_type、MediaFile.etag
- [x] T025 [US1] 实现 Scan 状态迁移、同一库互斥和统计写入于 internal/app/scans.go、internal/store/sqlite/scan_repository.go；字段约束引用 data-model.md 的 Scan.id、Scan.library_id、Scan.status、Scan.started_at、Scan.finished_at、Scan.files_seen、Scan.items_created、Scan.items_updated、Scan.items_removed、Scan.error_summary
- [x] T026 [US1] 实现管理员启动扫描和查询扫描状态 API 于 internal/httpapi/v1/scan_handlers.go
- [x] T027 [P] [US1] 实现首次设置和管理员媒体库配置页面，显示配置根目录及条目关联文件路径于 internal/web/templates/setup.html、internal/web/templates/admin_libraries.html、internal/web/static/admin_libraries.js
- [x] T028 [US1] 验证 US1 集成测试、go test ./... 和规格中的首次设置/扫描场景

## Phase 4: User Story 2 - 浏览和查找内容（P1）

**目标**：家庭用户按库浏览电影/剧集层级、查看详情、搜索标题，并读取可用图片。

**独立验收**：用固定 catalog fixture 作为输入，验证列表分页、季集层级、搜索命中和空结果；授权 fixture 验证无权用户的目录、详情、图片均不泄露。

### US2 验收测试（先写并确认失败）

- [x] T029 [P] [US2] 为目录分页、层级导航、搜索、详情和未知 ID 编写 API 集成测试于 internal/httpapi/v1/catalog_handlers_test.go
- [x] T030 [P] [US2] 为图片读取、未授权隐藏和越界路径拒绝编写安全集成测试于 internal/httpapi/v1/artwork_handlers_test.go

### US2 实现

- [x] T031 [US2] 实现按 library、parent、排序键和游标查询目录于 internal/app/catalog.go、internal/store/sqlite/catalog_repository.go；MediaItem 字段约束引用 data-model.md 的 MediaItem.id、MediaItem.library_id、MediaItem.parent_id、MediaItem.kind、MediaItem.title、MediaItem.sort_title、MediaItem.year、MediaItem.overview、MediaItem.season_number、MediaItem.episode_number、MediaItem.metadata_source、MediaItem.created_at、MediaItem.updated_at、MediaItem.last_seen_scan_id
- [x] T032 [US2] 实现题名搜索、大小写/空格归一化和限制结果数于 internal/app/search.go、internal/store/sqlite/search_repository.go、internal/store/sqlite/catalog_repository.go
- [x] T033 [US2] 实现媒体详情、父子季集导航、无权资源不披露策略及仅管理员可读的条目文件路径端点于 internal/app/catalog.go、internal/httpapi/v1/item_handlers.go
- [x] T034 [US2] 实现有权条目的本地 artwork 读取、内容类型和缓存校验头于 internal/httpapi/v1/artwork_handlers.go、internal/media/artwork.go
- [x] T035 [P] [US2] 实现库列表、网格、详情和搜索页面于 internal/web/templates/library.html、internal/web/templates/item.html、internal/web/pages_catalog.go、internal/web/static/catalog.js
- [x] T036 [US2] 验证 US2 集成测试、分页稳定性和 10,000 条目目录/搜索参考基线并记录于 docs/performance-baseline.md

## Phase 5: User Story 3 - 播放并续播（P1）

**目标**：授权用户在浏览器对原文件直放、定位，并保存个人播放位置。

**独立验收**：对兼容样本验证 GET、HEAD、Range 206、无效范围 416、授权拒绝和越界路径拒绝；保存进度后重启并确认可续播且用户之间隔离。

### US3 验收测试（先写并确认失败）

- [x] T037 [P] [US3] 为完整文件、起始/中间/后缀 Range、越界 Range、HEAD 和权限拒绝编写媒体端点集成测试于 internal/httpapi/v1/stream_handlers_test.go
- [x] T038 [P] [US3] 为用户独立进度、更新和数据库重启保留编写集成测试于 internal/app/progress_test.go

### US3 实现

- [x] T039 [US3] 实现授权后的安全文件打开、ETag、Content-Length 和单 Range 传输于 internal/media/stream.go、internal/media/stream_test.go；MediaFile 字段约束引用 data-model.md 的 MediaFile.id、MediaFile.media_item_id、MediaFile.relative_path、MediaFile.size_bytes、MediaFile.modified_at、MediaFile.content_type、MediaFile.etag
- [x] T040 [US3] 实现 progress repository 和按当前用户读写用例于 internal/store/sqlite/progress_repository.go、internal/app/progress.go；字段约束引用 data-model.md 的 PlaybackProgress.user_id、PlaybackProgress.media_item_id、PlaybackProgress.position_ms、PlaybackProgress.duration_ms、PlaybackProgress.state、PlaybackProgress.updated_at
- [x] T041 [US3] 实现 progress GET/PUT API 和完整/未完成状态边界于 internal/httpapi/v1/progress_handlers.go
- [x] T042 [US3] 实现浏览器播放器、进度节流保存、续播和不支持格式提示于 internal/web/templates/player.html、internal/web/pages_player.go、internal/web/static/player.js
- [x] T043 [US3] 验证 Range/HEAD、安全授权、重启持久化和两用户进度隔离，并记录兼容样本时延于 specs/001-lightweight-media-server/quickstart.md

## Phase 6: User Story 4 - 管理家庭账号（P2）

**目标**：管理员创建/停用家庭用户并设置媒体库授权，撤权后请求立即失效。

**独立验收**：建立两个 viewer 并分别授予不同库，确认列表、详情和流请求隔离；停用用户或撤权后其已有会话也不能再取受保护内容。

### US4 验收测试（先写并确认失败）

- [x] T044 [P] [US4] 为用户创建、停用、授权变更和已有 session 撤权编写 API 集成测试于 internal/httpapi/v1/user_handlers_test.go
- [x] T045 [P] [US4] 为目录/详情/图片/媒体在用户间隔离编写授权矩阵集成测试于 internal/app/authorization_test.go

### US4 实现

- [x] T046 [US4] 实现用户列表、创建、启停及库授权用例于 internal/app/users.go、internal/store/sqlite/user_repository.go；User 字段约束引用 data-model.md 的 User.id、User.name、User.password_hash、User.role、User.enabled、User.created_at、User.updated_at
- [x] T047 [US4] 实现 UserLibraryGrant repository 和授权检查用例于 internal/store/sqlite/grant_repository.go、internal/app/authorization.go；字段约束引用 data-model.md 的 UserLibraryGrant.user_id、UserLibraryGrant.library_id
- [x] T048 [US4] 在每个目录、详情、artwork、progress 和 stream 用例统一校验当前 enabled 状态与 UserLibraryGrant 于 internal/app/authorization.go 及各用例
- [x] T049 [US4] 实现用户管理和授权变更 API 于 internal/httpapi/v1/user_handlers.go
- [x] T050 [P] [US4] 实现账号列表、创建/停用及媒体库授权界面于 internal/web/templates/admin_users.html、internal/web/pages_users.go、internal/web/static/admin_users.js
- [x] T051 [US4] 验证完整授权矩阵、已有 session 撤权立即生效及 US1-US3 回归测试于 internal/app/authorization_test.go

## Phase 7: User Story 5 - 扫描状态、错误处理和重扫一致性

**目标**：管理员可恢复查看最近扫描状态和错误；扫描状态遵循明确迁移，失败不破坏现有目录，成功重扫原子同步增删并保留匹配条目 ID。

**独立验收**：检查扫描历史 API 和管理页面；验证同库活动扫描冲突、失败摘要、失败保留目录，以及新增/删除后成功重扫的统计和稳定 ID。

- [x] T057 [US5] 为扫描状态迁移、历史查询、活动扫描冲突、失败摘要和成功重扫一致性编写存储及 HTTP 集成测试于 internal/store/sqlite/scan_repository_test.go、internal/httpapi/v1/scan_handlers_test.go
- [x] T058 [US5] 强制扫描状态合法迁移并持久化启动/结束时间、错误摘要和最新优先历史查询于 internal/store/sqlite/scan_repository.go
- [x] T059 [US5] 实现按媒体库查询扫描历史 API、limit 验证及明确冲突响应于 internal/app/scans.go、internal/httpapi/v1/scan_handlers.go、internal/httpapi/v1/us1_handlers.go
- [x] T060 [US5] 验证扫描失败保留目录、成功重扫原子增删、统计和稳定媒体 ID 于 internal/store/sqlite/media_repository.go、internal/httpapi/v1/scan_handlers_test.go
- [x] T061 [P] [US5] 在管理页面恢复展示最近扫描状态、时间、结果统计和错误摘要于 internal/web/static/admin_libraries.js、internal/web/templates/admin_libraries.html
- [x] T062 [US5] 验证 US5 的状态、错误、并发、重扫场景及 US1-US4 回归测试

## Phase 8: Polish & Cross-Cutting Concerns

**目标**：达到可部署、可备份和可复验的 v1 发布质量。

- [x] T063 [P] 添加最小 Docker 镜像和示例挂载/持久卷配置于 Dockerfile、compose.yaml、.dockerignore
- [x] T064 [P] 编写启动配置、媒体目录只读建议、SQLite 备份/恢复和升级说明于 README.md、docs/operations.md
- [x] T065 [P] 固化电影/剧集命名回归语料及预期分组于 tests/fixtures/naming-cases.json，并添加准确率测试于 internal/scanner/parser_test.go
- [x] T066 完整执行 specs/001-lightweight-media-server/quickstart.md 并修复失败项；把实际命令和参考环境结果更新到 specs/001-lightweight-media-server/quickstart.md
- [x] T067 检查 gofmt、go test ./...、API 契约和迁移升级路径，并记录发布候选验证结果于 docs/release-check.md

## Phase 9: 发布前审计修复

- [x] T068 修复异常重启后活动扫描永久阻塞，并将目录更新与 completed 状态改为原子提交；补充存储与真实进程启动恢复验证于 internal/store/sqlite/scan_repository.go、internal/store/sqlite/media_repository.go、internal/app/scans.go、cmd/kino/main.go
- [x] T069 加固扫描与本地持久化边界：符号链接与非普通文件不进入目录，符号链接根目录失败并保留目录，NFO 限制为 1 MiB，SQLite 文件权限收紧为 0600，密码长度按契约使用字符数；补充回归测试于 internal/scanner、internal/store/sqlite、internal/auth、internal/httpapi/v1/setup_test.go
- [x] T070 补齐 OpenAPI 健康检查、CSRF 与响应结构，修正 Compose 默认仅绑定回环地址，并复跑格式、测试、竞态、静态检查、交叉构建、契约、性能基线和只读容器健康检查
- [x] T071 为常见电影目录和季目录中的裸集数文件增加保守目录回退识别，拒绝无法确定剧集的根目录裸集数文件，并将回归语料扩充为 42 条
- [x] T072 将 HTTP 登录与当前用户认证、Web 初始化与管理员检查统一收敛到应用服务，补齐敏感的 JSON/HTML 响应防缓存头并验证停用账号重定向
- [x] T073 为剧集和季条目继承对应剧集/季目录本地图片，并阻止媒体库根目录图片被套用到全部剧集

## 依赖与执行顺序

- Phase 1 不依赖其他阶段。
- Phase 2 依赖 Phase 1，完成后阻塞解除。
- US1 是第一个垂直切片，依赖 Phase 2；提供初始化和可扫描 catalog。
- US2 消费 US1 的 catalog；可先用 fixture 独立测试，但端到端需要 US1。
- US3 依赖 US1 的媒体文件映射和 US2 的 item/授权读取；播放端点可用 fixture 单独测试。
- US4 的授权模型和基础登录在 Phase 2；完整用户管理可独立实现，但需要 US2/US3 的请求点共同接入并做最终矩阵验证。
- US5 复用 US1 的扫描任务和目录同步能力，需在 US1 完成后执行；扫描历史 UI 需要管理员页面。
- Polish 依赖所有要发布的故事完成。

## 并行机会

- Phase 1 的 T003 可与 T001/T002 并行准备；代码骨架需等 module 约定后集成。
- Phase 2 中 T009、T010、T011 的文件边界不同，可在约定共享接口后并行。
- 每个故事的验收测试可并行编写；其实现任务按 repository/use case/handler/UI 的依赖串行。
- US2 的 UI（T035）、US4 的管理 UI（T050）可与各自后端不同文件工作并行。
- US1 完成后，US2/US3 的 fixture 驱动工作可并行；端到端合并仍需依赖链顺序验证。

## MVP 策略

US1 是首个可演示的管理端 MVP（初始化、配置、扫描及结果）。对家庭观看者可用的最小发布需要 US1、US2、US3；US4 为多账号和细粒度库授权的 P2 增量，但通用授权基础和默认拒绝策略必须在前置阶段完成。

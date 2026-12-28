# Quickstart 验收：轻量个人媒体服务器

本文件记录 v1 的端到端验收路径。以下命令已在 2026-12-24 发布候选环境中执行；只使用用户拥有或可合法使用的短片段样本。

## 先决条件

- Linux 或 Docker；电影和剧集样例目录；服务数据目录可写、媒体目录可读。
- 兼容浏览器的短视频、影片命名样本、至少两集样本；可准备本地 NFO 和图片。

## 验收路径

1. 启动空白实例，创建管理员并登录；之后首次设置入口不得重置账号。
2. 添加电影和剧集库并扫描；检查影片/剧集/季/集层级。添加 NFO 和图片重扫，确认本地资料被读取。
3. 建立 viewer A、viewer B，分别只授予电影库和剧集库；验证目录、搜索、详情、图片、媒体读取都执行权限检查。
4. 以 A 播放电影，检查文件起始/中段/末尾 Range、HEAD 无正文、越界 Range 明确失败；访问未授权剧集须拒绝。
5. 浏览器播放并跳转，重开后验证续播；B 的观看进度与 A 独立。
6. 增加、修改、删除文件后重扫并检查变化。移走剧集目录后扫描，错误可见且电影库仍能使用。
7. 重启后验证账号、授权、条目和进度保留。
8. 在约定的 10,000 条目数据集测目录/搜索；在固定主机网络测开始播放时间，并记录环境、样本和重复测量。
9. 在登录状态访问 `/libraries`，从库列表进入网格，尝试标题搜索、加载更多及条目详情；剧集/季可继续进入下级，缺图条目显示占位状态。
10. 运行 `go test ./internal/web ./internal/httpapi/v1` 验证页面授权和 API 集成；运行 `go test ./internal/httpapi/v1 -run '^$' -bench '^BenchmarkCatalog10K$' -benchtime=3s -count=1` 重测目录与搜索。
11. 管理员打开 `/admin/users` 创建 viewer，授予媒体库后确认其能登录并只看到授权库和条目；撤销授权后使用该 viewer 的已有会话立即失去对应库访问；停用账号后其已有会话访问 `/api/v1/me`、目录、详情、图片、流和进度均被拒绝，且不能重新登录。
12. 管理员刷新 `/admin/libraries`，检查每个媒体库保留最近扫描状态、时间、统计和错误摘要；访问 `/api/v1/libraries/{libraryId}/scans?limit=5` 检查历史顺序和空错误摘要。
13. 在一个媒体库已有 queued/running 扫描时再次点击扫描，检查返回 409 且页面显示冲突；移走扫描根目录后扫描，检查任务为 failed、错误摘要非空且旧目录仍可浏览；恢复根目录并增删文件后重扫，检查统计和未变化条目的 ID。
14. 在扫描任务处于 queued/running 时终止服务进程并重启，检查遗留任务转为 failed、错误摘要说明服务重启中断、原目录保持可用，且同一媒体库可以立即再次发起扫描。

## 验收条件

- 不依赖外部元数据、身份、数据库或中继服务。
- 猜测 ID、路径或 Range 不能绕过授权读出媒体。
- 不兼容格式有明确提示，不调用转码。
- 样本集达到 spec SC-002 后，将样本文件名和预期分组存为回归语料。

## US3 验证记录（2026-12-22）

- 环境为 Intel N100、约 16 GB RAM、Linux amd64、Go 1.27.5、modernc.org/sqlite v1.64.0，服务与 headless Chrome 161.0.8219.4 同机，通过 127.0.0.1 访问。
- 样本为自行生成的 20 秒 MP4，H.264 320×180 / 24 fps、AAC 音频、faststart，文件大小 766,306 bytes。FFmpeg 用于生成验收样本。
- 从详情点击播放到视频 currentTime 超过 0.1 秒且处于播放状态，三次测得 665、210、203 ms。播放时收到 206 响应。家庭局域网及其他浏览器的启动耗时留待发布阶段实测。
- 浏览器验证了进入播放页、播放与暂停、定位到 8 秒、进度保存、刷新后续播、从头播放及播放结束后的已看完状态。只打开已完成条目而未播放时，完成状态保留。
- 停止并重启服务后，已有会话能读回相同位置、完成状态和 updatedAt。重新定位到 6 秒后可保存并刷新续播。
- 无效 MP4 样本显示浏览器无法直接播放容器或编码的提示。
- 自动化测试覆盖完整 GET、HEAD、起始/中间/后缀/开放末尾 Range、416、空文件、ETag/If-Range、授权撤销与账号停用、越界路径与 symlink、进度 CSRF/数值校验、两用户隔离和 SQLite 重新打开后的状态保留。

### 复现

使用 Go 1.27.5 运行以下命令生成样本。

    go test ./internal/app ./internal/media ./internal/httpapi/v1 ./internal/web
    mkdir -p /tmp/kino-playback-sample
    ffmpeg -hide_banner -loglevel error -f lavfi -i testsrc2=size=320x180:rate=24 -f lavfi -i sine=frequency=440:sample_rate=44100 -t 20 -c:v libx264 -pix_fmt yuv420p -c:a aac -movflags +faststart -y /tmp/kino-playback-sample/Sample.2026.mp4

配置 KINO_SESSION_SECRET 为至少 32 字节的随机值，保留该值供重启使用。设置 KINO_DATABASE 为持久数据库路径，运行 go run ./cmd/kino，然后在浏览器访问默认地址 http://127.0.0.1:8090。完成首次设置，将 /tmp/kino-playback-sample 添加为电影库并扫描。从媒体库进入详情及播放页，验证定位、暂停保存、刷新续播及看完状态。保持相同的会话密钥和数据库路径重启后再次核对进度。

播放器每 5 秒节流保存，并在暂停、定位结束、播放结束和页面离开时尝试保存。页面关闭时的最后一次请求受浏览器生命周期影响，验证应以界面确认已保存的位置为准。

进度 API 使用当前会话用户。未知时长用 durationMs=0 表示，显式 completed=true 或到达已知时长末尾会标为已完成，重新提交较早位置可恢复为未看完。存在多个关联文件时，v1 按 relative_path、id 选择第一个文件。

## US4 验证记录（2026-12-22）

- 账号管理页 `/admin/users` 只允许当前仍启用的管理员访问；匿名、viewer 和已停用管理员的旧会话都会被重定向到登录页，静态脚本 `/static/admin_users.js` 可正常加载。
- 管理员可通过页面创建 viewer、设置初始媒体库权限、启用/停用 viewer、保存/撤销媒体库授权并退出登录；创建账号请求使用与登录/初始化一致的密码字段。
- API 集成测试覆盖管理员与 viewer 权限边界、CSRF、大小写不敏感重名、密码哈希不回传、更新授权为空数组撤权、管理员保护、更新失败保持原子性，以及停用账号后目录/搜索/详情/图片/流/进度立即拒绝。
- 应用层授权矩阵覆盖两个 viewer 的跨媒体库隔离、停用后的所有受保护用例拒绝，以及撤权后的实时拒绝；`go test ./internal/app ./internal/httpapi/v1 ./internal/web` 和全量 `go test ./...` 作为回归门槛。

### US5 验证记录（2026-12-22）

- 扫描 repository 测试覆盖 queued/running/completed/failed 合法迁移、终态拒绝再次迁移、启动/结束时间、统计和错误摘要持久化、同库活动扫描冲突及最新优先历史查询。
- HTTP 集成测试覆盖扫描历史、limit 校验、不存在媒体库、409 冲突、根目录缺失失败摘要、失败保留旧 catalog，以及成功重扫新增/删除统计和未变化媒体条目的稳定 ID。
- 管理页面刷新时从扫描历史接口恢复最近状态；已完成扫描显示文件数和新增/更新/移除统计，失败扫描显示错误摘要。

## 发布候选验收记录（2026-12-24）

### 环境与启动

- 环境：Intel N100、约 16 GB RAM、Linux amd64、Go 1.27.5、Docker 28.5.2、Chromium 161.0.8219.4、FFmpeg 样本生成器。
- 样本：4 秒 MP4（H.264 320×180 / 24 fps、AAC、faststart）、同名 NFO 和 PNG 海报；电影目录含两部和待删除条目，剧集目录含两集。
- 裸机构建与启动命令：

      /tmp/kino-go1.27.5/bin/go build -o /tmp/kino-quickstart ./cmd/kino
      KINO_LISTEN_ADDR=127.0.0.1:18090 \
      KINO_DATABASE=/tmp/kino-quickstart/data/kino.sqlite \
      KINO_SESSION_SECRET="$(openssl rand -hex 32)" \
      /tmp/kino-quickstart

- 容器验证使用只读根文件系统、`/data` 持久卷、`/media:ro` 只读挂载、UID/GID `10001`、丢弃全部 capability 和 `no-new-privileges`。`docker compose up -d --no-build` 启动后，`/api/v1/healthz` 返回 `200`，Compose 状态在 15 秒内变为 `healthy`。

### API 与持久化结果

- 首次设置、重复设置 `409`、登录、管理员媒体库创建和电影/剧集扫描均通过；NFO 标题、简介、年份和 PNG 海报被正确读取。
- 原文件响应通过完整 GET、HEAD、起始 Range、后缀 Range、开放末尾 Range 和越界 Range `416`；`Accept-Ranges`、`Content-Length` 和 `Content-Range` 均符合契约。
- 两个 viewer 分别只获得电影库和剧集库权限；无权目录、详情、图片、流和进度均不泄露。撤销授权后已有会话立即失去对应访问；停用账号后 `/api/v1/me` 返回 `401`，重新登录被拒绝。
- 移走剧集根目录后扫描任务为 `failed` 且 `errorSummary` 非空，旧剧集目录仍可浏览，电影库保持可用；恢复目录后重扫成功。
- 电影库新增一个文件并删除一个文件后重扫统计为 `filesSeen=2、itemsCreated=1、itemsUpdated=1、itemsRemoved=1`；未变化的《The Matrix》条目 ID 保持不变，删除条目消失。
- 同库并发扫描请求结果为 `202` 和 `409 scan_active`，未破坏目录；扫描历史在刷新后仍显示失败摘要和完成统计。
- 真实进程启动恢复验证在 SQLite 中预置 `running` 扫描后重新启动服务，任务自动转为 `failed`、写入重启中断摘要和结束时间，活动槽位随即释放；目录更新与 `completed` 状态由同一事务提交。
- 服务重启后账号状态、授权、目录、扫描历史和 Bob 的 `1500 ms` 播放进度保持；停止服务后归档整个数据目录、替换数据目录并恢复该归档，再次启动后同一组状态完整恢复。
- 迁移升级测试先应用前三个 migration，写入用户和媒体库，再重新打开数据库应用全部五个 migration，确认原数据保留、`artwork_path` 和单管理员索引存在。

### 浏览器与性能结果

- 无头 Chromium 完成管理员登录、媒体库列表、媒体库管理页刷新恢复扫描历史、标题搜索、详情图片与本地简介、播放页播放、账号管理页检查；未发现非预期的页面或控制台错误。
- 浏览器从播放页启动后，视频在 4 秒样本上正常推进并暂停；Range 请求使用 `206`。
- 发布前审计复测的 10,000 条目基准（3 秒）结果：目录首页 `0.264 ms`，末条搜索命中 `7.364 ms`，无匹配搜索 `7.201 ms`；均低于两秒目标。
- 命名回归语料 `tests/fixtures/naming-cases.json` 共 42 条：37 条应匹配样本全部正确识别（100%），5 条负例均未误识别。

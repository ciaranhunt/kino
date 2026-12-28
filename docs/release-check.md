# Kino v1 发布候选检查

**检查日期**：2026-12-24  
**检查范围**：US1–US5、发布前可靠性/安全审计、部署材料、SQLite 迁移升级、命名回归语料、quickstart 与性能基线  
**结论**：通过；发布前审计发现的拒绝项已修复并有回归验证，可进入 v1 发布

## 环境

- Linux amd64，Intel N100，约 16 GB RAM
- Go 1.27.5
- modernc.org/sqlite v1.64.0
- Docker 28.5.2
- Node.js 22.22.1
- Chromium 161.0.8219.4（headless，此前 quickstart 浏览器验收环境；本次审计环境未安装浏览器）

## 自动化检查

| 检查 | 命令 | 结果 |
| --- | --- | --- |
| Go 格式 | `gofmt -l cmd internal migrations` | 通过，无未格式化文件 |
| 单元与集成测试 | `go test ./...` | 通过 |
| 竞态检测 | `go test -race ./...` | 通过 |
| 静态检查 | `go vet ./...` | 通过 |
| 原生构建 | `go build ./cmd/kino` | 通过 |
| ARM64 交叉构建 | `GOOS=linux GOARCH=arm64 go build ./...` | 通过 |
| 前端语法 | `node --check internal/web/static/*.js` | 全部通过 |
| OpenAPI 契约 | PyYAML 重复键检查与本地 `$ref` 解析 | 通过，OpenAPI 3.1.0、18 条路径、13 个引用全部可解析 |
| Compose 配置 | 提供会话密钥后执行 `docker compose config -q` | 通过 |

## 部署验证

- `DOCKER_BUILDKIT=0 docker build --tag kino:release-final .` 在审计修复后成功重建多阶段镜像。
- 最终镜像以只读根文件系统、临时 `/tmp`、UID/GID `10001`、独立持久 `/data` 卷、`cap_drop: ALL` 和 `no-new-privileges` 启动；`/api/v1/healthz` 返回 `200`，Docker 健康检查状态为 `healthy`，无容器重启，`/data` 权限为 `700`，`/data/kino.sqlite` 权限为 `600`。
- 将同一镜像标记为 `kino:local` 后执行 `docker compose up -d --no-build --wait`，Compose 健康检查通过，宿主机健康接口返回 `200`。Compose 默认端口仅绑定 `127.0.0.1`，数据卷名固定为 `kino-data`；验收使用独立测试卷、临时媒体目录和测试端口隔离现有部署数据，完成后已停止并移除测试资源。
- 某个环境的默认 BuildKit 镜像源返回 `401 Unauthorized` 时，可使用 Docker 旧版构建器完成同一 Dockerfile 的构建。该限制来自镜像源配置，Dockerfile 内容本身已验证。

## Quickstart 与持久化

完整执行结果见 [specs/001-lightweight-media-server/quickstart.md](../specs/001-lightweight-media-server/quickstart.md) 的“发布候选验收记录”：

- 首次设置、媒体库创建、电影/剧集扫描、本地 NFO 和海报读取通过。
- 完整 GET、HEAD、起始/后缀/开放末尾 Range 和越界 Range `416` 通过。
- 两个 viewer 的媒体库隔离、撤权即时生效、停用账号拒绝已有会话和重新登录通过。
- 缺失根目录扫描为 `failed` 并保留旧目录；恢复后重扫成功。
- 新增/删除媒体重扫统计正确，未变化条目的 ID 保持不变。
- 同库并发扫描返回 `202` 和 `409 scan_active`。
- 预置 `running` 扫描后真实重启服务进程，任务自动变为 `failed`、写入服务重启中断摘要和 `finishedAt`，并释放该媒体库扫描槽位；目录与 `completed` 状态在单事务内提交。
- 重启后账号、授权、目录、扫描历史和播放进度保留。
- 停止服务后归档整个 SQLite 数据目录并恢复，重启后状态完整恢复。
- 迁移升级测试先应用前三个 migration、写入用户和媒体库，再重新打开数据库应用全部五个 migration，确认原数据保留且 `artwork_path`、单管理员索引存在。
- 无头 Chromium 完成登录、媒体库管理历史、搜索、详情图片、播放页和账号管理页验收；无非预期页面或控制台错误。

## 命名与性能

- [tests/fixtures/naming-cases.json](../tests/fixtures/naming-cases.json) 共 42 条：37 条应匹配样本全部正确识别（100%），5 条负例均未误识别。
- 10,000 条目目录/搜索基准（3 秒）：
  - 目录首页：`0.264 ms/op`
  - 末条搜索命中：`7.364 ms/op`
  - 无匹配搜索：`7.201 ms/op`
- 三项均低于两秒目标，复现命令和数据集说明见 [docs/performance-baseline.md](performance-baseline.md)。

## 发布前审计修复

- **扫描异常退出恢复**：启动时把上次进程遗留的 `queued/running` 任务标记为 `failed`，写入明确中断摘要并释放活动槽位，避免媒体库永久返回 `409 scan_active`。
- **原子目录提交**：目录 upsert、清理和 `completed` 状态现在位于同一 SQLite 事务；进程在提交前退出不会发布半完成目录，也不会把已发布目录留成未完成状态。
- **扫描输入边界**：扫描只收录普通视频文件并跳过符号链接；本地 NFO 最多读取 1 MiB，无效或超限资料不会阻止条目和海报被识别。
- **常见目录结构识别**：支持 `Movie (2020)/movie.mkv` 与 `Show/Season 01/S01E01.mkv` 等常见布局补全标题和年份；无法从目录确定剧集名的根目录裸集数文件保持拒绝。
- **季集图片层级**：季和剧集条目分别继承季目录和剧集目录的本地海报，同时阻止媒体库根目录通用图片泄漏到所有剧集。
- **持久化权限**：SQLite 主文件启动时收紧为 `0600`，新数据目录以 `0700` 创建，避免同机其他账号直接读取账号哈希、库路径和观看记录。
- **凭据契约一致性**：新密码的 12–1024 长度限制统一按 Unicode 字符计数，与 OpenAPI `minLength`/`maxLength` 一致，避免多字节字符在 API 与页面之间表现不同。
- **认证边界与缓存**：登录、会话用户读取、初始化状态和 Web 管理员检查统一调用应用服务；敏感的 API JSON 与 HTML 响应使用 `Cache-Control: private, no-store`，HTML 静态外壳不会在退出或撤权后从浏览器缓存恢复。
- **契约与部署默认值**：OpenAPI 补充 `/healthz`、CSRF 双提交要求、管理目录响应结构和关键错误；Compose 默认仅把端口发布到宿主机 `127.0.0.1`，需要家庭局域网访问时显式设置 `KINO_BIND_ADDR=0.0.0.0`。
- **补充回归**：新增存储状态恢复、事务回滚、NFO 超限和 Unicode 密码边界测试；`go test -race ./...`、`go vet ./...`、格式检查、ARM64 交叉构建、OpenAPI 解析、Compose 解析、只读容器健康检查和 10,000 条目基准全部通过。

## 已记录的验证边界

- 浏览器验收使用本机 headless Chromium；实体电视、手机、其他浏览器矩阵和真实家庭局域网时延留待目标设备实测。
- 本次发布前审计未重跑浏览器页面验收；当前环境没有可用的 Chromium/Playwright/Selenium，沿用“Quickstart 与持久化”中此前记录的 Chromium 验收结果。
- ARM64 已完成交叉构建，尚未在 ARM64 主机上运行集成测试或容器。
- 本机 BuildKit 镜像源返回 `401`，因此镜像构建使用旧版 Docker 构建器验证；Compose 使用已构建镜像验证运行路径。

# Kino 配置化部署指南

本文提供可公开复用的部署与回滚流程，不包含真实域名、IP、路径、媒体名称或容器名。部署者应从自己的密钥管理工具或本地 `.env` 注入实际值。

## 容器部署

复制 `.env.example` 为 `.env`，填写：

```sh
KINO_SESSION_SECRET=<至少 32 字节的随机会话密钥>
KINO_MEDIA_ROOT=/path/to/media
KINO_BIND_ADDR=127.0.0.1
KINO_PORT=8090
KINO_SECURE_COOKIES=false
```

然后启动：

```sh
docker compose up -d --build
docker compose ps
curl http://127.0.0.1:8090/api/v1/healthz
```

直接暴露到可信家庭局域网时，将 `KINO_BIND_ADDR` 改为 `0.0.0.0`；跨网络或公网访问必须在 HTTPS 反向代理后设置 `KINO_SECURE_COOKIES=true`。不要把 `KINO_SESSION_SECRET`、URL 中的认证信息或真实媒体目录写入 Git。

硬件加速可额外使用 `compose.hw.yaml`：

```sh
docker compose -f compose.yaml -f compose.hw.yaml up -d --build
```

## 只读私有媒体视图

当媒体目录属主与容器 UID `10001` 不一致时，可在主机使用 `scripts/run-readonly.sh` 创建只读 bindfs 视图。脚本要求设置 `MOVIES_ROOT` 和 `SERIES_ROOT`；不要把真实路径提交到仓库。生产环境由管理员在受限 shell 中启动，确认视图只读、容器移除全部 Linux 能力，并将 MoviePilot 令牌文件与媒体目录隔离。

`deploy/views` 是视图脚本的模板，读取：

- `KINO_CONFIG_DIR`：模板化配置与 `bindfs` 所在目录，默认 `/etc/kino`。
- `KINO_VIEWS_DIR`：只读视图目录，默认 `/run/kino`。

`deploy/kino.service.example` 是 systemd 示例，复制后替换所有 `@...@` 占位符并设置 `EnvironmentFile`。不要在日志、聊天或提交中输出 `docker inspect`、环境文件或真实路径。

## MoviePilot 自动同步

`compose.sync.yaml` 为同一个 `kino` 服务启用进程内后台任务。默认部署关闭同步。启用前在私有环境文件设置以下变量。

- `MOVIEPILOT_URL` 使用 HTTPS 源站地址。仅在同一网络命名空间的回环地址允许 HTTP。桥接容器的 `127.0.0.1` 指向自身。
- `MOVIEPILOT_TOKEN_FILE` 指向构建目录外的私有普通文件，属主 UID 10001，权限 `0600`，只读挂载到 `/run/secrets/moviepilot_token`。每轮重新读取。令牌值不得进入环境变量、镜像、命令行或日志。
- `KINO_POSTER_CACHE` 指向原始缓存，`KINO_SYNC_OVERRIDES` 可指定数据卷内的私有人工锁定 JSON。`KINO_SYNC_INTERVAL` 默认 `24h`。

```sh
docker compose -f compose.yaml -f compose.sync.yaml up -d --build
```

只启动一个 Kino 容器。同步任务只向配置的 MoviePilot 源站发送识别、搜索、详情及分季信息的 GET 请求，禁用代理和重定向。图片请求不携带令牌。优先使用仅允许上述操作的只读身份。部分 MoviePilot 版本的固定 API 密钥绑定超级用户，应用内的请求限制无法降低密钥本身的权限。主进程与其子进程共享 UID，能读取挂载文件。启用前须核对凭据权限和信任边界，使用独立只读媒体视图，避免将其他服务的配置或凭据目录挂入容器。

启动后立即同步，成功后从结束时刻起计算下一次间隔。失败保留上一版，最多等 5 分钟重试。管理员通过 `GET /api/v1/sync` 查询，带 CSRF 校验的 `POST /api/v1/sync` 或管理页「立即同步」触发。已排队或执行中返回 HTTP 409。入库通知合并为一次待同步任务，运行中有新入库则结束后补跑一次。关机取消请求和图片转换，等待后台任务退出，重启恢复未完成工作。

同步使用独立只读 SQLite 连接。`/sync` 持久卷由文件锁保护，保存暂存目录、当前版本和上一版。校验通过后原子替换 `status.json`，海报与简介同时切换。首次成功前使用 `KINO_POSTER_CACHE`。预留三版缓存空间。首次部署应检查管理页状态，并在同一播放会话中跨一次同步连续取流。

### 隔离验收与故障判断

- 用独立的 `/data` 和 `/sync`、合成媒体及新建的隔离管理员登录验收。空库启动时首轮同步会失败；先扫描至少一个可识别的电影或剧集，再点「立即同步」。确认 `state` 变为 `success` 且 `version` 更新，不能只看旧缓存仍可访问。
- 核对容器挂载的 `RW=false` 和容器内 `/proc/1/mountinfo`：对应挂载点的第六列应包含 `ro`。只读绑定挂载仍保留源文件的属主和权限位，不能只凭 `test -w` 判断是否可写。不要向真实令牌或媒体试写。
- 分别验证[入库通知](emby-compatibility.md#moviepilot-自动入库)与元数据同步。确认 MoviePilot 查询用户可用；仅收到定向刷新 HTTP 204，不能证明自动通知已启用。还要核对目标库扫描完成、样本可播放及后续同步版本发布。

### 双容器升级与回滚

从双容器升级时先停止旧同步容器，再停止 Kino 和只读挂载。备份数据卷、同步卷、私有配置与容器参数，保留旧容器和镜像。沿用原 `/sync` 卷和人工锁定文件。由 systemd 先挂载 bindfs 再启动单容器，关闭容器的独立自动重启，避免绕过挂载步骤。回滚时先停止新容器，按需恢复备份，再由 systemd 启动旧 Kino，确认健康及只读挂载后启动原同步容器。任何时刻只允许一个缓存写入者。

## 外挂字幕与多音轨

多音轨、内嵌文本字幕和外挂字幕不需要数据库迁移。播放会话会在请求时探测媒体并临时保存轨道选择，服务重启后会话失效。

外挂字幕必须与视频位于同一目录，文件名以视频主文件名开头并以 `.srt`、`.ass`、`.ssa` 或 `.vtt` 结尾，例如 `Movie.zh-Hans.srt`。Kino 只读取媒体根目录内的普通文件，不跟随符号链接；只读媒体挂载继续生效。

字幕按需转换为 WebVTT，单次转换超时为 10 分钟、输出上限为 32 MiB。成功后写入 `KINO_SUBTITLE_CACHE`（默认是数据库目录下的 `subtitle-cache`），同一媒体和字幕轨的并发请求只运行一次 FFmpeg，重启或新建播放会话后直接读取缓存；源媒体大小或修改时间变化时会自动重新提取。超大 UHD 媒体首次提取可能需要数分钟，之后播放无需重复扫描整片。

内嵌 PGS、VobSub 等图像字幕不会出现在可选列表。ASS/SSA 可转换为 WebVTT 文本，但不保留完整 ASS 布局或字体特效。若客户端缓存了旧的轨道或图片信息，请在部署后刷新媒体库并重新打开条目。

## 备份、升级与回滚

升级前停止服务，归档整个数据目录（SQLite、WAL、SHM 和配置），并确认 `PRAGMA integrity_check` 为 `ok`。不要把真实备份路径或备份包提交到仓库。

1. 备份当前数据与配置，并记录现有镜像和容器参数。
2. 用新镜像创建临时实例，在隔离数据卷和只读媒体视图上检查健康接口、扫描、播放与权限。
3. 停止主服务，切换镜像与缓存目录；保留旧容器作为回滚点，避免两个实例同时写入同一数据卷。
4. 启动后检查 `/api/v1/healthz`、管理员登录、媒体库、播放进度和日志。

回滚时停止服务，恢复上一镜像与容器，启动后重新检查健康接口。数据库迁移通常只向前；如应用了不兼容的新迁移，必须恢复升级前的数据库和媒体备份。

## 验证命令

```sh
go test ./...
go vet ./...
node --test tests/player.test.cjs
npm run build --prefix frontend
```

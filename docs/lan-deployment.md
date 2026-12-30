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

当媒体目录属主与容器 UID `10001` 不一致时，可在主机使用 `scripts/run-readonly.sh` 创建只读 bindfs 视图。脚本要求设置 `MOVIES_ROOT` 和 `SERIES_ROOT`；不要把真实路径提交到仓库。生产环境由管理员在受限 shell 中启动，确认视图只读、容器移除全部 Linux 能力，并且不向服务容器传入 MoviePilot 令牌。

`deploy/views` 是视图脚本的模板，读取：

- `KINO_CONFIG_DIR`：模板化配置与 `bindfs` 所在目录，默认 `/etc/kino`。
- `KINO_VIEWS_DIR`：只读视图目录，默认 `/run/kino`。

`deploy/kino.service.example` 是 systemd 示例，复制后替换所有 `@...@` 占位符并设置 `EnvironmentFile`。不要在日志、聊天或提交中输出 `docker inspect`、环境文件或真实路径。

## MoviePilot 自动同步

使用 `compose.sync.yaml` 启用独立的 `kino-sync`。在私有环境文件中配置 `MOVIEPILOT_URL`、`MOVIEPILOT_TOKEN_FILE`（宿主机上的 `0600` 文件，只读挂载给同步进程）和现有缓存的容器内路径 `KINO_POSTER_CACHE`。已有人工锁定时，设置 `KINO_SYNC_OVERRIDES` 指向数据卷内、同步进程可读的私有 JSON 文件。两个容器都以 UID 10001 运行，媒体挂载只读。令牌只传给同步容器。

```sh
docker compose -f compose.yaml -f compose.sync.yaml up -d --build
```

同步进程启动后执行一次，之后按上次执行结束起算的 `KINO_SYNC_INTERVAL` 定时执行，默认 `24h`。管理页的「立即同步」使用同一个任务。管理员可通过 `GET /api/v1/sync` 查看状态，用带 CSRF 校验的 `POST /api/v1/sync` 触发同步。已排队或执行中的任务返回 HTTP 409。

两端共用独立数据卷挂载的 `KINO_SYNC_DIR`，示例为 `/sync`。首次成功前继续读取 `KINO_POSTER_CACHE`。同步在独立目录生成并校验新缓存，原子替换 `status.json` 中的版本指针。失败时继续读取原版本。后续切换无需重启 Kino。请为当前版本、上一版和暂存目录预留空间，并保留初始缓存。

首次部署后，先在管理页确认同步结果，再在同一播放会话中跨一次同步连续取流，检查海报和简介是否更新。回滚时停止同步进程，恢复原服务配置和原缓存路径。

## MoviePilot 离线同步

独立的 `kino-sync` 工具只读访问 MoviePilot V3 的媒体元数据和图片接口，不依赖 Emby 数据库，也不把令牌传给常驻的 Kino 服务。来源、令牌和视图目录从环境读取：

```sh
export MOVIEPILOT_URL='https://moviepilot.example.com'
export MOVIEPILOT_TOKEN='<从本地密钥管理工具读取>'
export KINO_VIEWS_DIR='/path/to/read-only-views'
```

构建离线工具：

```sh
go build -o /tmp/kino-sync ./cmd/kino-sync
```

先暂存并人工核对，再发布到一个**全新的**版本目录：

```sh
/tmp/kino-sync -database /path/to/kino.sqlite -views "$KINO_VIEWS_DIR" \
  -stage /tmp/kino-sync-preview
/tmp/kino-sync -database /path/to/kino.sqlite -views "$KINO_VIEWS_DIR" \
  -stage /tmp/kino-sync-verified -previous /tmp/kino-sync-preview \
  -apply /path/to/poster-cache/<new-version>
```

不要把未经验证的暂存目录挂入服务。`-apply` 拒绝覆盖已有目录；发布完成后在容器配置中更新 `KINO_POSTER_CACHE` 为新目录并重启。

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

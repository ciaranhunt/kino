# Kino

Kino 是一个轻量的个人媒体服务器，使用单个 Go 进程、内置 Web 界面和本地 SQLite。支持电影/剧集目录扫描、本地 NFO 与图片、MoviePilot 元数据同步、家庭账号和媒体库授权、浏览搜索、原片直放、音轨与文本字幕选择、换封装、转码、多码率 HLS 自适应串流、个人播放进度及 Emby 兼容接口。

媒体文件保留在管理员配置的只读目录中。Kino 只保存索引、账号、播放状态及 MoviePilot 离线图片缓存；临时播放会话不写入数据库。

## Docker Compose 启动

1. 准备媒体目录，例如 `/srv/media/movies` 和 `/srv/media/series`。
2. 在项目根目录创建 `.env`，并生成一次会话密钥：

   ```sh
   printf 'KINO_SESSION_SECRET=%s\nKINO_MEDIA_ROOT=/srv/media\nKINO_BIND_ADDR=127.0.0.1\nKINO_PORT=8090\nKINO_SECURE_COOKIES=false\n' \
     "$(openssl rand -hex 32)" > .env
   ```

   部署后保持 `KINO_SESSION_SECRET` 不变；更换密钥会使已有登录会话失效。默认只把端口发布到宿主机回环地址；直接向家庭局域网提供服务时，将 `KINO_BIND_ADDR` 改为 `0.0.0.0`。

3. 构建并启动：

   ```sh
   docker compose up -d --build
   docker compose ps
   curl http://127.0.0.1:8090/api/v1/healthz
   ```

4. 打开 `http://127.0.0.1:8090/setup` 创建管理员。在“媒体库管理”中添加目录时填写容器内路径，例如 `/media/movies` 或 `/media/series`。

Compose 默认以只读方式挂载 `/srv/media` 到 `/media`，以命名卷 `kino-data` 保存 `/data/kino.sqlite`。容器以 UID/GID `10001` 运行，根文件系统只读。

### NAS 上有混合属主的私有目录

若默认 UID 10001 无法遍历整理目录，可使用 [只读映射启动脚本](scripts/run-readonly.sh)。它通过主机 bindfs 分别映射电影和剧集目录，Kino 仍以 10001:10001 运行并移除全部 Linux 能力。依赖、启动和清理步骤见[实库验收文档](docs/local-media-validation.md)。

## 裸机运行

需要 Go 1.27 或兼容版本：

```sh
go build -o kino ./cmd/kino
mkdir -p ./data
export KINO_SESSION_SECRET="$(openssl rand -hex 32)"
export KINO_DATABASE="$PWD/data/kino.sqlite"
./kino
```

默认监听 `127.0.0.1:8090`。通过反向代理访问时保持该监听地址并设置 `KINO_SECURE_COOKIES=true`；直接提供给家庭局域网时，可将 `KINO_LISTEN_ADDR` 设置为 `0.0.0.0:8090`。

## 配置

| 环境变量 | 默认值 | 说明 |
| --- | --- | --- |
| `KINO_LISTEN_ADDR` | `127.0.0.1:8090` | HTTP 监听地址 |
| `KINO_DATABASE` | `./data/kino.sqlite` | SQLite 数据库路径 |
| `KINO_SESSION_SECRET` | 无，必须设置 | 至少 32 字节的随机会话签名密钥 |
| `KINO_SECURE_COOKIES` | `false` | HTTPS 部署时设为 `true` |
| `KINO_TRANSCODE` | `auto` | `auto` 启用探测与按需转码；`disabled` 仅保留原片；`software` 强制软件编码 |
| `KINO_HWACCEL` | `auto` | `auto` 按 VAAPI、NVENC、QSV 探测；`none` 使用软件；也可指定单一编码后端 |
| `KINO_TRANSCODE_CONCURRENCY` | `2` | 同时运行的 FFmpeg 分片任务数，范围 1–16 |
| `KINO_HLS_SEGMENT_SECONDS` | `6` | HLS 目标分片时长，范围 2–12 秒 |
| `KINO_SUBTITLE_CACHE` | 数据库目录下的 `subtitle-cache` | 已转换字幕的持久缓存目录；媒体文件变化后自动重新提取 |
| `KINO_FFMPEG` / `KINO_FFPROBE` | `ffmpeg` / `ffprobe` | FFmpeg 与 FFprobe 可执行文件 |
| `KINO_VAAPI_DEVICE` | `/dev/dri/renderD128` | VAAPI 渲染设备 |
| `KINO_QSV_DEVICE` | `/dev/dri/renderD128` | Intel QSV 设备 |
| `KINO_NVENC_DEVICE` | `/dev/nvidia0` | NVIDIA 设备节点 |

## 转码、封装转换与自适应串流

播放页先请求 `GET /api/v1/items/{id}/playback`，服务端根据容器、视频和音频编码选择原片或 HLS。Emby 兼容层在 `PlaybackInfo` 中返回同一决策，Web 和 SenPlayer 使用同一套账号、库授权和进度。

- H.264/AAC 且容器可直放时保留原片和 Range 请求，不启动编码任务。
- 只有容器不兼容时，可按关键帧对齐复制 H.264 视频和兼容音频并重新封装为 MPEG-TS HLS；音频不兼容时只把音轨转为 AAC。
- HEVC 等视频需要转换时输出 H.264/AAC，按片源分辨率提供最多 1080p、720p、480p 档位，不放大低分辨率片源。
- 播放决策返回全部音轨、可转换文本字幕和当前选择。Web 播放页可以切换音轨、显示或关闭字幕，并在重建播放会话时保留当前时间。
- 外挂字幕仅发现与视频同目录、同主文件名的 `.srt`、`.ass`、`.ssa` 和 `.vtt` 普通文件；内嵌 SubRip、ASS/SSA、WebVTT 和 mov_text 也可按需转换为 WebVTT。字幕转换受 10 分钟超时和 32 MiB 输出上限约束，结果写入 `KINO_SUBTITLE_CACHE` 供后续播放复用。
- Emby `PlaybackInfo` 返回 `MediaStreams` 和默认音轨/字幕索引，并接受 `AudioStreamIndex`、`SubtitleStreamIndex`；`-1` 表示关闭字幕。轨道选择绑定到对应 HLS 会话。
- 每个分片请求都会重新检查登录身份、播放会话归属和当前媒体库授权；撤权、过期、跨账号和不存在的分片均被拒绝。
- 硬件探测和实际分片编码失败时，会在同一时间范围回退软件编码，并在当前进程内停用失败硬件后端。`KINO_TRANSCODE=disabled` 可立即保留纯原片模式。

Docker 镜像内置 FFmpeg、FFprobe 和 `intel-media-driver`。Intel VAAPI 可直接使用可选覆盖文件：

```sh
docker compose -f compose.yaml -f compose.hw.yaml up -d --build
```

`compose.hw.yaml` 映射 `/dev/dri/renderD128` 并加入渲染组。QSV 同样需要 Intel 设备与驱动；NVENC 需要支持 `h264_nvenc` 的 FFmpeg 构建和 NVIDIA Container Runtime。Alpine 官方 FFmpeg 包不包含 NVENC 编码器，因此默认镜像会自动跳过它。

当前范围不包括 PGS/VobSub 等图像字幕、字幕烧录、ASS 样式与字体保留、字幕搜索下载、DASH、HDR 色调映射和完整 Emby 设备配置文件。硬件加速不可用时仍可使用软件转码。

## 本地元数据约定

- 电影和剧集以文件名为主要识别依据；当文件名为 `movie`/`video` 或剧集文件只含 `S01E01`、`01x02` 等集数标记时，保守读取直接目录或季目录的上级名称补全标题。根目录中没有剧集名的裸集数文件会被忽略，避免错误关联。
- 视频条目读取与视频文件同目录、同主文件名的 `.nfo`，例如 `The.Matrix.1999.nfo`；无效或超过 1 MiB 的 NFO 会被忽略，不影响条目浏览。
- 图片读取视频所在目录中的 `poster.jpg`、`poster.png`、`folder.jpg` 或 `folder.png`，并按上述顺序选择；剧集和季条目会分别继承剧集目录、季目录中的图片，但不会把媒体库根目录图片套用到所有剧集。服务只提供有效的 JPEG/PNG，单个文件最大 20 MiB。
- 扫描不跟随符号链接，只收录普通视频文件。支持一至三位集号和 MPEG-TS（`.ts`）原文件传输，浏览器能否播放取决于容器及编码支持。
- 扫描剧集时从剧集目录的 `tvshow.nfo`、季目录的 `season.nfo` 分别读取标题、年份和简介。每轮扫描仅解析每份父级文件一次，沿用普通文件和 1 MiB 限制。媒体库根目录的父级 NFO 不会套用到所有剧集。缺少父级简介时留空。
- 同目录下仅 `-PartA`、`-PartB` 标记不同的配对视频分别显示分段 A、B，各自保存进度。播放页在检测不到画面时停止写入进度。在提供解码音频字节计数的浏览器上，播放一秒后仍无音频解码会给出提示。
- 见[本地 Emby 和 MoviePilot 实库验证](docs/local-media-validation.md)，了解只读挂载、权限要求和验收步骤。

## 验证与运维

MoviePilot 联动使用独立的 Go 工具 `go build -o /tmp/kino-sync ./cmd/kino-sync`，不依赖 Emby 数据库。它从环境读取 `MOVIEPILOT_URL` 和 `MOVIEPILOT_TOKEN`，只读查询元数据，默认只暂存。通过 `-apply` 发布新版本，Kino 通过 `KINO_POSTER_CACHE` 离线读取。构建、人工锁定、备份与切换见[局域网部署](docs/lan-deployment.md)。不要向常驻服务传入 MoviePilot 令牌。

```sh
go test ./...
go vet ./...
node --test tests/player.test.cjs
```

部署、SQLite 备份恢复和升级步骤见 [docs/operations.md](docs/operations.md)。完整验收路径见 [specs/001-lightweight-media-server/quickstart.md](specs/001-lightweight-media-server/quickstart.md)，v1 契约见 [specs/001-lightweight-media-server/contracts/openapi.yaml](specs/001-lightweight-media-server/contracts/openapi.yaml)。
自适应播放的设计与验收记录见 [specs/002-adaptive-transcoding/spec.md](specs/002-adaptive-transcoding/spec.md) 和 [specs/002-adaptive-transcoding/validation.md](specs/002-adaptive-transcoding/validation.md)。
字幕与多音轨的设计和验收记录见 [specs/003-subtitles-audio-tracks/spec.md](specs/003-subtitles-audio-tracks/spec.md) 和 [specs/003-subtitles-audio-tracks/validation.md](specs/003-subtitles-audio-tracks/validation.md)。
真实浏览器和 SenPlayer 验收使用的固定片单见 [真实客户端验收片单](docs/acceptance-test-playlist.md)。
相对 Emby 的已覆盖功能和剩余缺口见 [docs/emby-feature-gaps.md](docs/emby-feature-gaps.md)。

首版功能及兼容范围见 [v1.0.0 发布说明](docs/release-v1.0.0.md)。本项目采用 [MIT 许可证](LICENSE)。

## Web 界面开发

Vue 3 + TypeScript 源码位于 frontend/src。服务端沿用 Go 路由和权限检查，浏览器使用 Vue 响应式状态。Node 22 下执行以下命令更新内嵌资源，再重建 Go 二进制。生产页面无需外部 CDN。Dockerfile 会自动构建前端。

```sh
npm ci --prefix frontend
npm run build --prefix frontend
node tests/player.test.cjs
go test ./...
go build -o kino ./cmd/kino
```

Vite 输出在 internal/web/static/ui。提交界面修改时同步更新该目录，便于无需 Node 的直接 Go 构建。播放器复用 internal/web/static/player.js 的直放、错误处理和续播逻辑。

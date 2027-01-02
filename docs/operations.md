# Kino 运维说明

## 数据位置

Kino 只写 SQLite 数据库及其 WAL 临时文件。默认位置为 `./data/kino.sqlite`；容器内固定为 `/data/kino.sqlite`，由命名卷 `kino-data` 持久化。媒体文件始终留在管理员配置的媒体根目录中。

服务会把数据库主文件权限收紧为 `0600`；新数据目录以 `0700` 创建。备份与排障应以运行 Kino 的账号、容器 root 或受控备份账号执行。

容器示例：

- `/data`：可写，保存 `kino.sqlite`、`kino.sqlite-wal` 和 `kino.sqlite-shm`。
- `/media`：只读挂载建议，供媒体库使用。
- 根文件系统：只读；仅 `/data` 和临时 `/tmp` 可写。

媒体库路径在添加时必须是服务进程可见且可读的目录。Compose 示例只读挂载一个宿主目录到 `/media`；如需多个独立挂载点，可在 `compose.yaml` 中增加只读卷。

## 启动配置

| 环境变量 | 默认值 | 要求 |
| --- | --- | --- |
| `KINO_LISTEN_ADDR` | `127.0.0.1:8090` | 容器内需要监听 `0.0.0.0:8090` |
| `KINO_DATABASE` | `./data/kino.sqlite` | 父目录必须可写；容器内为 `/data/kino.sqlite` |
| `KINO_SESSION_SECRET` | 无 | 至少 32 字节；建议用 `openssl rand -hex 32` 生成并长期保存 |
| `KINO_SECURE_COOKIES` | `false` | HTTPS 反向代理后设为 `true` |

Compose 会在缺少 `KINO_SESSION_SECRET` 时拒绝启动。该密钥只用于签发会话 Cookie，不要提交到版本库。更换密钥后，所有已有登录会话都会失效，但账号、授权、目录和播放进度仍保留。

裸机部署默认只监听本机，Compose 默认也只把 `${KINO_PORT:-8090}` 发布到宿主机 `127.0.0.1`。直接暴露到家庭局域网时，裸机可将 `KINO_LISTEN_ADDR` 设为 `0.0.0.0:8090`，Compose 可将 `.env` 中的 `KINO_BIND_ADDR` 设为 `0.0.0.0`；并仅在可信网络中使用。跨网络或公网访问应在 HTTPS 反向代理后启用 `KINO_SECURE_COOKIES=true`。

## 备份

不要在服务运行时只复制 `kino.sqlite`。SQLite 的 WAL 模式可能把尚未合并的数据保存在 `-wal` 文件中；不一致的单文件副本可能丢失最近的账号、目录或播放进度。

最可靠的备份方式是短暂停止服务后归档整个数据目录。以 Compose 为例：

```sh
mkdir -p backups
docker compose stop kino
docker run --rm \
  -v kino-data:/data:ro \
  -v "$PWD/backups:/backup" \
  alpine:3.23 \
  tar -czf "/backup/kino-data-$(date -u +%Y%m%dT%H%M%SZ).tgz" -C /data .
docker compose start kino
```

归档中包含数据库、WAL 和临时共享内存文件（如果存在），以及数据库目录中的其他持久文件。请把备份保存在服务数据卷之外，并定期在测试目录中演练恢复。

裸机部署可先停止进程，再归档 `KINO_DATABASE` 所在目录：

```sh
tar -czf "kino-data-$(date -u +%Y%m%dT%H%M%SZ).tgz" -C "$KINO_DATA_DIR" .
```

## 恢复

恢复前停止 Kino，并保留当前数据目录作为回退副本。以 Compose 为例：

```sh
docker compose stop kino
docker run --rm \
  -v kino-data:/data \
  -v "$PWD/backups:/backup:ro" \
  alpine:3.23 \
  sh -c 'rm -rf /data/* && tar -xzpf /backup/kino-data-20260101T000000Z.tgz -C /data'
docker compose start kino
```

将示例文件名替换为实际备份。恢复时使用与备份时相同的 `KINO_SESSION_SECRET` 可保留现有会话；即使密钥不同，用户也可重新登录，数据仍完整保留。启动后检查 `/api/v1/healthz`、管理员登录、媒体库和播放进度。

## 升级与迁移

1. 先按上面的步骤完成备份。
2. 构建或拉取新镜像，然后执行 `docker compose up -d`；裸机部署则替换二进制并重启进程。
3. Kino 启动时会按编号顺序执行内嵌迁移，并在 `schema_migrations` 中记录版本。已经应用的迁移不会重复执行。
4. 检查健康端点、管理员登录、媒体库扫描和最近播放进度。

数据库迁移是向前的，不提供自动降级。若必须回到旧版本，应恢复升级前的数据库备份，再运行旧二进制或旧镜像。不要在发布后修改已有迁移的文件名或编号。

## 健康检查与日志

- `GET /api/v1/healthz` 返回 `200` 和 `{"status":"ok"}` 表示进程和 SQLite 连接可用；返回 `503` 时应检查数据卷权限和磁盘状态。
- Docker 镜像和 Compose 已配置每 30 秒一次健康检查。
- 进程日志写入标准输出，使用结构化 `slog` 记录启动地址和数据库路径，不记录密码或会话密钥。
- 媒体根目录缺失、不可读或扫描失败不会删除上一版完整目录；管理员可在媒体库管理页查看最近扫描状态和错误摘要，修复目录后重新扫描。
- 服务异常退出时，未完成的扫描会在下次启动时标记为 `failed`，错误摘要记录为服务重启中断，并自动释放该媒体库的活动扫描槽位；目录与扫描完成状态在同一 SQLite 事务中提交，因此中断不会发布半完成目录。

## 常见问题

- **启动提示会话密钥不足 32 字节**：设置足够长的 `KINO_SESSION_SECRET` 并重启。
- **数据库目录不可写**：确认 `/data` 或 `KINO_DATABASE` 父目录对运行用户 UID `10001` 可写。
- **添加媒体库提示目录不存在或不可读**：管理员填写的是服务进程内路径。容器部署时，应填写挂载后的 `/media/...`，并确认宿主目录对容器只读挂载成功。
- **登录后会话立即失效**：确认重启前后 `KINO_SESSION_SECRET` 一致；通过 HTTPS 访问时设置 `KINO_SECURE_COOKIES=true`。
- **浏览器无法播放**：先确认 `KINO_TRANSCODE` 未设为 `disabled`，镜像内有 `ffmpeg` 和 `ffprobe`，并查看服务日志。HEVC 视频和 AC-3 音频会按需转码并通过 HLS 播放。启用转码后可选择音轨与文本字幕；若仍失败，可暂时设置 `KINO_HWACCEL=none` 排除硬件问题。当前不支持 HDR 色调映射、PGS/VobSub 等图像字幕、完整 ASS 样式和字幕烧录。仍可尝试原片直放。

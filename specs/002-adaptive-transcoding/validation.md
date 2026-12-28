# 002 验证记录

日期：2026-12-28  
基线：`main` 提交 `fc2b36e`。验证覆盖隔离运行实例和部署配置模板。

## 自动化与构建

| 检查 | 结果 |
| --- | --- |
| `gofmt -l cmd internal` | 无输出 |
| Go 1.27.5 Alpine 容器，安装 FFmpeg 后执行 `go test ./... -count=1` | 全部通过 |
| 同环境执行 `go vet ./...` | 通过 |
| `node --test tests/player.test.cjs` | 1 项通过 |
| `npm run build --prefix frontend` | `vue-tsc --noEmit` 和 Vite 6.4.3 构建通过，1570 个模块，生成 `hls-*.js` |
| `DOCKER_BUILDKIT=0 docker build --network host -t kino:transcode-check .` | 27 步全部通过，镜像 ID `b6585b81fd9c`，随后标记为 `kino:adaptive-fc2b36e` |

自动化测试覆盖原片 Range/HEAD/416、禁用和探测失败、换封装、仅音频转换、完整转码、无音轨、末段、会话过期与停止、256 个临时会话上限、并发限制、硬件缺失、运行期硬件失败后只回退一次、匿名/跨账号/撤权、非法档位和分片，以及 Emby 根路径、`/emby` 和双前缀兼容。

## 真实硬件与只读运行

VAAPI 集成测试在真实 Intel 渲染节点上执行：

```sh
docker run --rm --device /dev/dri/renderD128 --group-add 105 \
  -v "$PWD":/src -w /src \
  -e KINO_TEST_VAAPI_DEVICE=/dev/dri/renderD128 \
  golang:1.27.5-alpine sh -c \
  'apk add --no-cache ffmpeg intel-media-driver >/dev/null && go test ./internal/transcode -run TestVAAPIHardwareEncodingWhenExplicitlyEnabled -count=1 -v'
```

结果通过。最终镜像又直接执行了一次 `h264_vaapi` 编码到空输出，退出码为 0。最终镜像的 FFmpeg 为 8.0.1，包含 `h264_vaapi` 与 `h264_qsv`；Alpine 包不包含 `h264_nvenc`。

最终镜像 `kino:transcode-check` 以 `--read-only --cap-drop ALL --security-opt no-new-privileges:true`、UID/GID `10001:10001`、tmpfs `/data` 和只读 `/media` 启动。通过 Web API 完成首次设置、创建电影库和扫描一个 8 秒 HEVC/E-AC-3 样本，再请求播放决策和 HLS：

- 播放决策为 `hls`，档位包含 `720p`。
- 主清单与变体清单均返回 200。
- 首段返回 `200 video/mp2t`，首字节为 MPEG-TS 同步字节 `0x47`。
- FFprobe 确认为 H.264 1280×720 + AAC。
- 转码前后源文件 SHA-256 一致。
- 临时容器和测试目录已清理。

## 线上部署验收

提交 `fc2b36e` 后，在部署环境中停止服务，按运维指南备份数据卷与受限配置并确认 SQLite 完整性为 `ok`，保留旧容器作为回滚点。新容器保持只读根文件系统、UID/GID `10001:10001`、`CAP_DROP ALL`、`no-new-privileges`、数据卷、只读媒体视图、端口和日志配置；按硬件环境增加 `/dev/dri/renderD128` 与渲染组，并启用 `KINO_TRANSCODE=auto`、`KINO_HWACCEL=auto`。

- systemd 为 `active`，Docker 健康状态为 `healthy`，`/api/v1/healthz` 返回 `{"status":"ok"}`，Emby 公共发现接口返回 200，匿名播放请求返回 401。
- 启动日志确认 `playback transcoding configured enabled=true mode=auto hardware=auto`。
- 切换前后用户、媒体库、条目、文件、授权、观看进度和 Emby 会话数量逐项一致，SQLite `integrity_check` 为 `ok`，数据与配置归档及 SHA-256 校验通过。
- 在线上容器内直接执行 VAAPI 编码成功，设备节点和渲染组权限有效。
- 使用生产数据库副本和只读媒体视图启动隔离验收容器，不修改生产账号或进度。通过 Emby `PlaybackInfo` 获取真实 4K HEVC/E-AC-3 电影的 HLS 地址，取得 1080p 清单和首段；响应为 `200 video/mp2t`、MPEG-TS 同步字节 `0x47`，FFprobe 确认为 H.264 1920×1080 + AAC。
- 所有临时隔离容器与目录已清理。

## 未测范围

- 当前环境没有 Chrome/Chromium 或 SenPlayer 真机，未完成真实浏览器限速换档、鼠标拖动复播和 SenPlayer HLS 真机播放。播放器脚本测试覆盖了推荐 HLS、致命错误回退原片和会话停止请求。
- QSV 未在真实 Intel 硬件上验收；NVENC 未验收，且默认 Alpine FFmpeg 不含 `h264_nvenc`。
- 字幕、DASH、多音轨选择、HDR 色调映射和完整 Emby 设备配置文件不属于本规格。
- 线上已部署，尚未推送到远程仓库。

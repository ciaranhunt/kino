# 003 字幕与多音轨验证记录

验证日期：2026-12-28（线上部署复验：2026-12-29）

## 自动化与构建

- `gofmt -l cmd internal` 无输出，`git diff --check` 通过。
- Go 1.27.5 离线容器执行 `go test ./... -count=1` 与 `go vet ./...` 全部通过，包括 `cmd/kino-sync`、HTTP API、Emby 兼容层、媒体扫描、SQLite 和转码测试。
- `node --test tests/player.test.cjs` 的 7 项测试全部通过，覆盖音轨选项、WebVTT 直放、切轨重建会话、续播和字幕失败降级。
- `npm run build --prefix frontend` 通过，Vue 类型检查及 Vite 生产构建成功，内嵌资源已更新。
- 以已推送的 main 提交 `f5ab897` 完整执行 28 步 Docker 构建，生成 `kino:tracks-f5ab897`（镜像 ID `c4e63438678d`），并保留完整提交哈希作为镜像 revision 标签。

## 真实 FFmpeg 测试样本

`internal/transcode` 的真实 FFmpeg 测试覆盖：

- 一条默认 AAC 中文音轨和一条 AC-3 英语音轨；
- 一条内嵌 SubRip 字幕和一个同目录外挂中文字幕；
- 默认选择首条音轨及非 forced 默认字幕；
- 选择第二音轨后输出 MPEG-TS 分片为 AAC，且保留第二音轨的 44.1 kHz 样本率；
- 选中字幕时 HLS 主清单包含 `EXT-X-MEDIA:TYPE=SUBTITLES`、字幕组引用及字幕清单 URI；
- 直放 WebVTT 和单段 HLS WebVTT 均可解析，后者包含 `X-TIMESTAMP-MAP`；
- SubRip、ASS、SSA、WebVTT、mov_text 可转换，图像字幕编码不会进入可选列表；
- 字幕转换结果写入持久缓存，新 Manager 实例直接读取同一缓存且不重复调用 FFmpeg；媒体元数据变化会生成新缓存键；
- 字幕转换达到配置超时时返回可识别的 `context.DeadlineExceeded`，不再与未知转换失败混为一谈；
- 无效音轨 ID、越界流索引和不存在字幕返回 `ErrInvalidTrack`。

Web 与 Emby 包进一步覆盖了根路径、`/emby`、旧 `/emby/emby` 兼容前缀，查询参数和 JSON 选择，`SubtitleStreamIndex=-1` 关闭字幕，匿名访问 401、跨用户 404、撤权后 404，以及外挂字幕路径和令牌不进入响应。

## 只读运行与硬件

- 在非 root UID `10001`、只读根文件系统、`CAP_DROP ALL`、`no-new-privileges` 和只读媒体挂载的隔离实例上，两条音轨和两条字幕可选择；第二音轨实际输出的分片为 AAC/44100 Hz；覆盖根路径和 `/emby`。
- 使用生产数据库的一致副本和真实只读媒体视图完成 23.53 GB 4K MKV 验收。该条目包含两条 E-AC-3 音轨、两条被正确排除的 PGS 图像字幕和四条可选 SubRip 文本字幕。
- 首次字幕接口请求完成整片字幕提取并返回 106,340 字节 WebVTT，与完整 FFmpeg 基准输出 SHA-256 一致；缓存写入持久卷，文件权限为 `0600`。容器重启后整套登录、双音轨播放、字幕直放、HLS 字幕清单与分片、Emby `PlaybackInfo` 验收于 5.77 秒完成。
- 23.53 GB 源文件在主机路径上的顺序读基准为 276.16 秒（85.2 MB/s）；预热后完整字幕转换为 61.82 秒。默认 10 分钟字幕超时可覆盖当前 NAS 上的冷读场景，转换成功后后续播放和重启直接读取缓存。
- 线上 `kino-lan` 已从 main `f5ab897` 部署为 `kino:tracks-f5ab897`，systemd 为 `active/enabled`，容器 `healthy`。用户仍为 `10001:10001`，根文件系统只读、移除全部能力、`no-new-privileges`，媒体视图只读，数据卷保留，显卡设备与补充组沿用原配置。
- 上线后 `/api/v1/healthz`、`/login`、`/System/Info/Public` 和 `/emby/System/Info/Public` 返回 200；匿名 `/api/v1/libraries` 返回 401；容器内可读取真实媒体并检测到 `h264_vaapi`。SQLite `quick_check` 为 `ok`，users 1、libraries 2、media_items 1478、media_files 1363、user_library_grants 0、playback_progress 2，与切换前一致。

## 尚未完成的设备验收

- 本次线上部署未使用用户管理员账号操作真实浏览器；真实浏览器中的字幕视觉位置、拖动和换轨续播仍需在目标浏览器确认。
- 未在 SenPlayer 真机验证字幕显示、音轨切换和 HLS 续播。
- 真实浏览器和 SenPlayer 的固定复测对象及通过标准见[真实客户端验收片单](../../docs/acceptance-test-playlist.md)。
- PGS、VobSub 等图像字幕，字幕烧录，完整 ASS 样式与字体，以及字幕搜索下载不在本次 P0 范围。

## 复测入口

```sh
go test ./...
go vet ./...
node --test tests/player.test.cjs
npm run build --prefix frontend
docker build -t kino:tracks-verify .
```

真实 VAAPI 设备存在时，可额外运行：

```sh
KINO_TEST_VAAPI_DEVICE=/dev/dri/renderD128 go test ./internal/transcode \
  -run TestVAAPIHardwareEncodingWhenExplicitlyEnabled -count=1
```

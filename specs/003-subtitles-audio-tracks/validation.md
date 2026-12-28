# 003 字幕与多音轨验证记录

验证日期：2026-12-28

## 自动化与构建

- `gofmt -l cmd internal` 无输出，`git diff --check` 通过。
- `node --test tests/player.test.cjs` 通过，覆盖音轨选项、WebVTT 直放、切轨重建会话、续播和字幕失败降级。
- `npm run build --prefix frontend` 通过，Vue 类型检查及 Vite 生产构建成功，内嵌资源已更新。
- 最终接口字段、AC-3 样本及外挂字幕大小写/后缀匹配调整后，使用本机离线 Go 工具链复核：`internal/transcode`、`internal/httpapi/v1`、`internal/httpapi/emby` 以及其余不要求监听本地端口的测试包全部通过；`go vet ./...` 与 `go build ./cmd/kino` 通过。
- 最终全量 Go 1.27.5 容器复跑受本机 Docker 自动审批超时限制，未能在最后一组小改动后重新执行。此前同一实现已完成 Go 1.27.5 全量测试与 `vet`；最终改动为 JSON 字段名补齐、测试断言与 AC-3 样本强化，已由上述离线复核重新编译并通过。
- `kino-sync` 包在本机最终沙箱复核时因测试需要监听 `[::1]:0` 被沙箱拒绝；该包本轮未修改，先前 Go 1.27.5 全量测试已通过。

## 真实 FFmpeg 测试样本

`internal/transcode` 的真实 FFmpeg 测试覆盖：

- 一条默认 AAC 中文音轨和一条 AC-3 英语音轨；
- 一条内嵌 SubRip 字幕和一个同目录外挂中文字幕；
- 默认选择首条音轨及非 forced 默认字幕；
- 选择第二音轨后输出 MPEG-TS 分片为 AAC，且保留第二音轨的 44.1 kHz 样本率；
- 选中字幕时 HLS 主清单包含 `EXT-X-MEDIA:TYPE=SUBTITLES`、字幕组引用及字幕清单 URI；
- 直放 WebVTT 和单段 HLS WebVTT 均可解析，后者包含 `X-TIMESTAMP-MAP`；
- SubRip、ASS、SSA、WebVTT、mov_text 可转换，图像字幕编码不会进入可选列表；
- 无效音轨 ID、越界流索引和不存在字幕返回 `ErrInvalidTrack`。

Web 与 Emby 包进一步覆盖了根路径、`/emby`、旧 `/emby/emby` 兼容前缀，查询参数和 JSON 选择，`SubtitleStreamIndex=-1` 关闭字幕，匿名访问 401、跨用户 404、撤权后 404，以及外挂字幕路径和令牌不进入响应。

## 只读运行与硬件

- 实现阶段的只读容器验证已通过：非 root UID `10001`、只读根文件系统、`CAP_DROP ALL`、`no-new-privileges`、只读媒体挂载下，两条音轨和两条字幕可选择；第二音轨实际输出的分片为 AAC/44100 Hz；覆盖根路径和 `/emby`。
- 同一实现阶段的真实 VAAPI 编码测试通过。最终验证环境没有可用的 `/dev/dri/renderD128`，且 Docker 自动审批超时，因此最后一组接口字段调整后没有重新构建容器镜像。
- 临时测试容器和挂载不属于项目交付，已清理；未修改或部署到线上 `kino-lan`。

## 尚未完成的设备验收

- 当前环境没有 Chrome/Chromium，真实浏览器中的视频显示、字幕视觉位置、拖动和换轨续播仍需在目标浏览器确认。
- 未在 SenPlayer 真机验证字幕显示、音轨切换和 HLS 续播。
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

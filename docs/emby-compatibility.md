# Kino 的 Emby 兼容接口

目标客户端是 SenPlayer。使用 Kino 账号登录后，应能看到已授权的媒体库、浏览电影与剧集层级，并通过 HTTP Range 播放原文件。停用账号或撤销媒体库访问权限后，客户端的已有令牌不得继续访问对应资源。

兼容路由同时支持根路径和 `/emby` 前缀，包括服务器发现、账号登录与登出、媒体库视图、条目列表与详情、季与分集、海报、播放信息、原文件流与播放进度。Kino 通过独立适配器调用现有账号、媒体库和播放用例。迁移 0006 添加服务器标识和客户端令牌哈希表。令牌有效期为 30 天，登出后立即作废。客户端发送令牌可使用 `X-Emby-Token`、Emby 授权头或 `api_key`。部署时请使用 HTTPS，避免记录带令牌的查询字符串。

当前范围包括电影与剧集的原文件直放，以及按需换封装、H.264/AAC 转码、多音轨选择、文本字幕和多码率 MPEG-TS HLS。`PlaybackInfo` 在转换可用时返回 `SupportsTranscoding` 和 `TranscodingUrl`；根路径、`/emby` 和兼容双前缀均可取主清单、变体清单、字幕清单和分片。直播、插件、Emby 服务端管理、数据导入及完整 Emby API/设备配置文件兼容仍未实现。完整缺口见[功能清单与缺口](emby-feature-gaps.md)。

`PlaybackInfo` 的 `MediaSources[].Path` 和 `DirectStreamUrl` 均为 `/Videos/{id}/stream.{ext}?Static=true`。SenPlayer 会自行拼接服务器基址，返回值不能额外携带 `/emby`。根路径、`/emby` 和旧缓存造成的 `/emby/emby/Videos/…` 均通过相同授权和 Range 处理，不在播放地址中嵌入令牌。转换 URL 使用 `/api/v1/playback/{session}/master.m3u8`，每次取清单和分片都重新检查当前账号、会话归属和媒体库授权。

## MoviePilot 自动入库

在 Kino 的「设置 → 媒体库管理 → MoviePilot 自动入库」中选择允许刷新的媒体库。每个库填写 **MoviePilot 容器看到的目录**。例如 Kino 的 `/media/movies` 和 `/media/series` 可以分别映射到 `/media/movie` 和 `/media/tvshow`。生成 API Key 后立即复制，关闭面板后只能撤销并重新生成。

在 MoviePilot 添加 Emby 媒体服务器，填写 Kino 根地址（不带 `/emby`）、用户名 `MoviePilot` 和刚生成的 API Key，启用整理后的媒体库刷新。密钥只允许查询已授权的库及其电影、剧集和发送刷新请求。Kino 只保存密钥摘要。不要让反向代理记录带 `api_key` 的查询字符串。

`POST /emby/Items/{id}/Refresh` 接受库或条目 ID，`POST /emby/Library/Refresh` 刷新密钥获准访问的库。HTTP 204 表示已受理。Kino 合并同库的连续通知并在后台扫描，扫描期间到达的通知会触发补扫。每 24 小时再核对一次已授权库。扫描成功后刷新首页即可查看新片，远程海报和简介由独立 `kino-sync` 后台补齐。管理页的「最近扫描」可查看入库结果。

## 字幕与多音轨

`PlaybackInfo` 的 `MediaSources[].MediaStreams` 包含视频、全部音轨和可转换字幕。每条音轨返回 `Index`、`Codec`、`Language`、`DisplayTitle`、`Channels`、`ChannelLayout` 和 `IsDefault`；字幕还返回 `IsExternal`、`IsTextSubtitleStream` 和 `DeliveryMethod`。`DefaultAudioStreamIndex` 和 `DefaultSubtitleStreamIndex` 与当前会话一致，未选字幕时为 `-1`。

客户端可通过查询参数或 POST JSON 指定 `AudioStreamIndex`、`SubtitleStreamIndex`；`SubtitleStreamIndex=-1` 明确关闭字幕。未知索引返回 400，不回退到其他轨道。非默认音轨、不兼容音频编码或需要字幕转换时，`TranscodingUrl` 指向绑定该选择的 HLS 会话。

Web 与 Emby 的字幕资源路由共享同一转换实现：

- `GET /api/v1/playback/{session}/subtitles/{track}.vtt`
- `GET /api/v1/playback/{session}/subtitles/{track}/index.m3u8`
- `GET /api/v1/playback/{session}/subtitles/{track}/00000.vtt`

根路径、`/emby` 和旧 `/emby/emby` 兼容前缀均支持这些路径。选中字幕时，HLS 主清单声明 `TYPE=SUBTITLES` 媒体组和变体 `SUBTITLES` 属性。响应只包含会话内轨道 ID，不暴露外挂字幕的本地文件路径或访问令牌。支持 SubRip、ASS/SSA、WebVTT 和 mov_text；PGS/VobSub 等图像字幕不在本次支持范围。

## 封面

分集提供 `Primary` 与 `Thumb` 标签，优先使用 Kino 缓存的 MoviePilot 单集剧照或独立的本地图片。与季海报共用同一文件不算独立剧照。缺图时依次尝试同库所属剧集背景、剧集海报，最后才用占位图。更新方法见 `lan-deployment.md`。

`Views` 和 `Items` 返回 `ImageTags.Primary` 和与请求前缀一致的 `ImagePrimaryUrl`。库还提供 `BackdropImageTags` 数组和 `Thumb`。图片请求需独立携带令牌，不在响应 URL 中嵌入密钥。`/Items/{id}/Images/Primary`、`Thumb` 和 `Backdrop` 支持可选的 `/0`。条目优先使用本地 JPEG/PNG，超过 20 MiB、超过 1200 万像素、缺失或无法完整解码时返回 PNG 占位图；电影库和剧集库分别使用独立图标。不写入媒体目录，不从外部下载封面。

## 验收

运行 `go test ./internal/httpapi/emby` 验证协议、访问控制、Range、HLS、音轨和字幕。自动化测试覆盖根路径、`/emby` 和旧双前缀、登录与错误密码、用户 ID 隔离、授权库浏览、季与集、搜索提示、海报、PlaybackInfo 轨道选择、原片 Range、HLS 分片、字幕清单与 WebVTT、进度保存和恢复、授权撤销、登出以及迁移。全量 `go test ./...` 和 `go vet ./...` 也应通过。

真机验收时在 SenPlayer 的「Emby」来源中填写 Kino 的地址，分别试根地址与以 `/emby` 结尾的地址；使用 Kino 账号登录，打开电影和剧集，拖动进度条后退出并重新进入确认续播。再用仅授权一个库的观看账号检查库隔离。部署使用 HTTP 时，令牌会以 `api_key` 查询参数发送，禁止在分享的日志、截图或报告中保留查询字符串。

海报、库封面、背景及单集剧照由 [MoviePilot 同步工具](lan-deployment.md)生成。Emby 兼容接口只读本地缓存和媒体目录，不需要 Emby 服务。

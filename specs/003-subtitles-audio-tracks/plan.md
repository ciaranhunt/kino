# 003 技术方案

## 目标

在现有 Go 单进程、临时播放会话和 FFmpeg 管线上增加轨道探测、选择与 WebVTT 字幕转换。前端使用本地打包的 `hls.js` 显示 HLS 字幕轨，直放时使用浏览器原生 `<track>`。所有选择均通过服务端会话生效，不新增数据库表；转换后的字幕写入可配置、可删除的派生缓存目录，避免大媒体在每次播放时重复扫描整片。

## 核心设计

1. `internal/transcode` 扩展 FFprobe JSON：保存所有音频流和可转换的内嵌文本字幕流。`CreateSessionWithOptions` 在探测后按稳定轨道 ID 或 Emby 流索引解析选择，并拒绝无效输入。
2. 播放会话保存所选音频和字幕。档位构建与 `segmentArgs` 使用所选音频的绝对流索引；所选音频编码决定复制还是转为 AAC。非首选音轨强制使用 HLS，避免浏览器直放固定第一条音轨。
3. 外挂字幕由受根目录约束的目录读取发现，只接受媒体主文件名的文本字幕后缀和普通文件。内部保存相对路径但不序列化到响应；打开仍使用 `os.OpenRoot`。
4. 字幕由 FFmpeg 按需转为 WebVTT。内嵌字幕以原视频为输入并固定映射服务端扫描到的绝对流索引；外挂字幕作为单独输入。转换设置 10 分钟超时和 32 MiB 输出上限，按源文件大小、修改时间、轨道索引和编码生成缓存键；同一键的并发请求共享一次任务，成功后原子写入 `KINO_SUBTITLE_CACHE`。
5. HLS 主清单选中字幕时声明 `EXT-X-MEDIA:TYPE=SUBTITLES`，每个变体引用同一字幕组。字幕清单使用单个 VOD WebVTT 分片，并附带标准 `X-TIMESTAMP-MAP`。另提供完整 WebVTT 供直放 `<track>`。
6. Web 播放器读取 `audioTracks`、`subtitleTracks` 和当前选择。控件变更时销毁旧播放器与会话，用查询参数创建新播放会话，并恢复到切换前时间。字幕失败只提示错误，不中断视频。
7. Emby `PlaybackInfo` 解析查询和 JSON 中的 `AudioStreamIndex`、`SubtitleStreamIndex`，返回 `MediaStreams`、`DefaultAudioStreamIndex`、`DefaultSubtitleStreamIndex`。轨道 URL 仅使用服务端会话和内部轨道 ID。

## 契约与安全

- Web `GET /api/v1/items/{id}/playback` 接受可选 `audio` 和 `subtitle`；`subtitle=none` 表示关闭，省略时使用服务端默认字幕。无效 ID 返回 400。
- Web 新增字幕清单 `GET /api/v1/playback/{session}/subtitles/{track}/index.m3u8`、HLS WebVTT 分片 `00000.vtt` 和直放字幕 `GET /api/v1/playback/{session}/subtitles/{track}.vtt`。
- Emby 根路径与 `/emby` 注册相同资源。PlaybackInfo 的 `MediaStreams[].Index` 使用 Emby/FFprobe 流索引；外挂字幕分配不碰撞的合成索引。
- 清单、VTT 和媒体分片都重新检查当前登录、会话用户、条目存在性和媒体库授权。响应设置私有无共享缓存与 `nosniff`。
- 不记录字幕文件名、媒体路径、请求体、令牌或转换命令到普通请求日志。

## 依赖与兼容

不新增运行时依赖。继续使用镜像内 FFmpeg/FFprobe；WebVTT 是浏览器和 `hls.js` 原生支持的文本字幕格式。PGS/VobSub 等图像字幕保持不可选并记录在规格范围之外。

## Constitution Check

- 小型内聚系统：继续使用现有 Go 包与临时会话，不增加服务、队列或数据库。
- 稳定外部契约：更新 Web 播放契约与 Emby 适配器测试，资源 ID 不暴露本地路径。
- 安全默认：外挂字幕受根目录与普通文件限制，逐请求鉴权，使用固定 FFmpeg 参数与大小/时间限制。
- 可验证行为：真实 FFmpeg 多音轨、外挂和内嵌字幕样本覆盖输出；负面测试覆盖无效轨道、匿名、跨用户和撤权。
- 可运维恢复：字幕缓存是可删除的派生文件，账号、进度、索引和授权仍只在 SQLite；重启后客户端重新协商，现有备份回滚流程不变。

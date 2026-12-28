# 播放接口补充契约 · 字幕与音轨

## Web 播放决策

`GET /api/v1/items/{id}/playback` 接受：

- `audio=<audioTrackID>`：可选，省略使用默认音轨。
- `subtitle=<subtitleTrackID>`：可选；`none` 表示关闭，省略使用服务端默认字幕。

成功响应保留既有字段并增加：

```json
{
  "selectedAudio": "audio-0",
  "selectedSubtitle": null,
  "audioTracks": [
    {"id":"audio-0","streamIndex":1,"codec":"aac","language":"zho","title":"","channels":6,"isDefault":true}
  ],
  "subtitleTracks": [
    {"id":"subtitle-0","streamIndex":3,"kind":"external","codec":"subrip","language":"zh","title":"中文","isDefault":true}
  ],
  "subtitles": {
    "available": true,
    "url": "/api/v1/playback/{session}/subtitles/subtitle-0.vtt",
    "hlsUrl": "/api/v1/playback/{session}/subtitles/subtitle-0/index.m3u8"
  }
}
```

`subtitles` 在未选字幕时仍可返回可用轨道列表，但当前 URL 为空。无效 ID 返回 400 `invalid_track`。

## WebVTT 与 HLS

- `GET /api/v1/playback/{session}/subtitles/{track}.vtt` 返回 `text/vtt` 完整 WebVTT，供直放 `<track>` 使用。
- `GET /api/v1/playback/{session}/subtitles/{track}/index.m3u8` 返回该字幕的 VOD 清单。
- `GET /api/v1/playback/{session}/subtitles/{track}/00000.vtt` 返回带 `X-TIMESTAMP-MAP` 的单段 WebVTT。
- 选中字幕时主清单包含 `EXT-X-MEDIA:TYPE=SUBTITLES`，每个变体包含对应 `SUBTITLES` 属性。

以上资源沿用 401/404 规则并设置 `Cache-Control: private, no-store` 与 `X-Content-Type-Options: nosniff`。

## Emby

`GET` 或 `POST /Items/{id}/PlaybackInfo` 同时支持根路径与 `/emby`。识别查询参数或 JSON 请求体：

- `AudioStreamIndex`：匹配返回 `MediaStreams` 中的音频 `Index`。
- `SubtitleStreamIndex`：匹配字幕 `Index`；`-1` 关闭字幕。

`MediaSources[]` 增加：

- `MediaStreams`：视频、全部音轨和可转换字幕轨；音频/字幕项包含 `Index`、`Type`、`Codec`、`Language`、`DisplayTitle`、`IsDefault`，字幕还包含 `IsExternal`、`IsTextSubtitleStream` 和 `DeliveryMethod`。
- `DefaultAudioStreamIndex` 与 `DefaultSubtitleStreamIndex`，后者未选时为 `-1`。
- 选中非默认音轨或需要 HLS 时，`TranscodingUrl` 指向已绑定选择的服务端 HLS 会话。

禁止在 `MediaStreams` 或 URL 中返回外挂字幕的本地文件路径和令牌。

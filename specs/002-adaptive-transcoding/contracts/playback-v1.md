# 播放接口补充契约 v1

## Web

| 方法与资源 | 成功语义 |
| --- | --- |
| GET /api/v1/items/{id}/playback | 200 JSON，给出可用播放方式、原片入口及可用时的 HLS 主清单 URL。禁用转换或探测失败时保留原片选择。 |
| GET 或 HEAD /api/v1/items/{id}/stream | 原片沿用 001 契约，GET 单范围响应 206，非法范围 416。 |
| GET /api/v1/playback/{session}/master.m3u8 | 200 HLS 主清单，每个可用档位一条 EXT-X-STREAM-INF，指向对应变体清单。 |
| GET /api/v1/playback/{session}/{variant}/index.m3u8 | 200 HLS 点播清单，包含有序时长、分片 URI 和结束标记。 |
| GET /api/v1/playback/{session}/{variant}/seg-xxxxx.ts | 200 MPEG-TS 字节。xxxxx 表示分片序号，接受服务生成的名称。 |

M3U8 使用 application/vnd.apple.mpegurl，TS 使用 video/mp2t。会话和档位均为服务端签发或列举的标识，客户端依次解析清单中的 URI。每次请求使用现有 Web 会话或适用的 Emby 凭据。服务拒绝匿名请求（401），对未授权条目、过期会话、跨用户及不存在的档位或分片隐藏资源（404）。临时超载或转换失败返回可识别的失败响应，禁止将错误页当作可播放的媒体。受保护响应限制共享缓存。

## Emby 兼容层

GET 或 POST /Items/{id}/PlaybackInfo 同时支持 /emby 前缀。保留原片 Path、DirectStreamUrl 以及既有 Range 行为。转换可用时 MediaSources 增加对应的 SupportsTranscoding 与 TranscodingUrl，指向同一播放会话的 HLS 主清单。处理 SenPlayer 拼接基址的行为，防止重复前缀。主清单、变体清单与分片都需携带有效身份。禁止在响应中暴露源路径、底层命令或在日志中写入令牌。进度仍通过 /Sessions/Playing/Progress 和 /Sessions/Playing/Stopped 按源时间上报。

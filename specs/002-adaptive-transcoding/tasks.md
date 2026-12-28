# 002 实施任务

每阶段先运行对应行为测试并确认缺失行为，再实现并复跑。按 [规格](spec.md) 的 FR 编号验收，测试记录中注明环境及跳过原因。

## A 原片与转换策略

- [x] T01 对照 001、现有 v1 和 Emby 路由，在本目录记录需求、计划、契约、临时状态及验收步骤。
- [x] T02 FR01 在 internal/httpapi/v1/stream_handlers_test.go 和 internal/httpapi/emby/router_test.go 回归原片 HEAD、206、416、禁用和探测失败。
- [x] T03 FR02–04 在 internal 的播放模块用真实小样本区分换封装、仅音频转换、完整转码和无音轨。实现 FFprobe 探测及 FFmpeg 参数选择。
- [x] T04 FR05 在 cmd/kino 及播放模块实现配置优先级、设备探测与软件回退。验证设备缺失和实际编码失败。

## B 多码率 HLS 与鉴权

- [x] T05 FR06 在播放模块测试并实现档位裁剪、清单、时间对齐、跨档切换、末段与随机定位。
- [x] T06 FR07–08 在播放模块验证用户绑定、超时、并发限制和停止清理，接入 cmd/kino/main.go 生命周期。
- [x] T07 FR07 在 internal/httpapi/v1 注册播放决策和 HLS 路由。覆盖匿名、跨账号、撤权、过期和非法序号。
- [x] T08 FR01、FR07 在 internal/httpapi/emby/playback.go 添加兼容协商，验证双前缀、原片和逐级鉴权。

## C 客户端与部署

- [ ] T09 FR06 在 frontend/src 和 internal/web/static/player.js 接入 HLS。用 tests/player.test.cjs 及浏览器验证定位、续播、错误处理和资源释放。自动化播放器测试已完成；当前环境没有 Chrome/Chromium 或 SenPlayer 真机，真实浏览器播放与拖动验收待补。
- [x] T10 FR05、FR08 在 Dockerfile 和 compose.yaml 提供编解码工具及可选硬件接入说明，验证只读媒体和非 root 软件路径。
- [x] T11 FR01–08 按 [验收步骤](quickstart.md) 运行全量回归，对照 [契约](contracts/playback-v1.md) 核实最终字段与配置，记录客户端及硬件实测范围。

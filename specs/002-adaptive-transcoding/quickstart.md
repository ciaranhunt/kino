# 002 验收步骤

在仓库根目录运行，使用单独的测试数据库和样本目录。检查 ffmpeg 和 ffprobe 在 PATH 内，FFmpeg 支持 libx264、AAC 和 AC-3。先生成一段含末尾短分片的 720p 视频，再构造仅需转音频的样本。

```sh
sample=$(mktemp -d)
ffmpeg -v error -f lavfi -i testsrc2=size=1280x720:rate=24 -f lavfi -i sine=sample_rate=48000 -t 19 -c:v libx264 -preset ultrafast -g 144 -sc_threshold 0 -pix_fmt yuv420p -c:a aac "$sample/Copy (2026).mkv"
ffmpeg -v error -i "$sample/Copy (2026).mkv" -c:v copy -c:a ac3 "$sample/Audio (2026).ts"
ffmpeg -v error -i "$sample/Copy (2026).mkv" -c:v libx265 -preset ultrafast -c:a eac3 "$sample/Encode (2026).mkv"
ffmpeg -v error -i "$sample/Copy (2026).mkv" -c:v copy -an "$sample/Silent (2026).mp4"
```

1. 启动测试实例，创建管理员和两个观看账号。扫描 sample 目录并授权。用浏览器观察 [播放契约](contracts/playback-v1.md) 中的请求。原片拖动应有 206，禁用转换或缺少工具时仍可读取原片。
2. 对 Copy 选择换封装，Audio 选择仅音频转换，Encode 选择自适应，Silent 检查无音轨。用 ffprobe 检查生成的分片，结合转换参数核实复制与编码。用 ffmpeg -v error -i 分片文件 -f null - 检查解码。确认音画同步且媒体文件校验值不变。
3. 检查 Encode 主清单，720p 片源应有 720p、480p。取两档同序号分片核对开始时间，再交替取不同档位连续分片验证音画。6 秒目标段长下，19 秒的编码样本预期有 4 段。另用长片在浏览器限速并恢复，观察实际请求档位、拖动位置和退出续播。
4. 用另一账号、匿名请求和已撤权账号分别读取主清单、变体和分片，期望 404、401、404。测试不存在的档位、越界分片及过期会话。并发超限时原片可用，任务取消、超时和退出后检查残留进程与临时输出。
5. 对根路径和 /emby 分别使用 Emby 登录及 PlaybackInfo。检查原片优先和可用转换 URL，逐级取清单与分片。单独记录 SenPlayer 实机播放结果。
6. 分别强制软件、自动探测及指定硬件。无可用设备时检查软件出片。在具备驱动和设备权限的主机上核实实际编码器、成功退出和可解码分片。列出编码器仅证明构建时支持。

## 回归命令

```sh
gofmt -l cmd internal
go test ./...
go vet ./...
node --test tests/player.test.cjs
npm ci --prefix frontend
npm run build --prefix frontend
docker build -t kino:adaptive-check .
```

格式检查应无输出，其余命令退出码均应为零。用新镜像、临时卷及只读测试媒体复核软件出片。记录镜像、驱动、浏览器、各项结果及未测原因。

# 本地 Emby 和 MoviePilot 实库验证
> 2026-12-27 已部署独立常驻实例，见[局域网部署与验收](lan-deployment.md)。下文临时容器及端口说明仅适用于前一轮测试，请勿占用当前 18090 端口。

2026-12-26，基线为 main 的 f636d32（v1.0.0）。下列结果含本次工作区改动。没有更新标签、发布镜像或改动外部服务。报告省略账号、密钥、宿主绝对路径、媒体名及条目 ID。

## 只读对照

| 本机入口 | 实际 GET 结果 |
| --- | --- |
| Emby 127.0.0.1:9000 → 8096 | `/emby/System/Info/Public` 返回 4.10.3.0。使用 MoviePilot 当前启用的 Emby 配置访问 `/emby/Library/VirtualFolders` 和 `/emby/Items` 均为 200 |
| MoviePilot 127.0.0.1:9002 → 3000 | `/api/v1/system/setting/Directories`、`/api/v1/system/setting/MediaServers` 均为 200，success 为 true，数据在 data.value。配置有一个启用的 Emby，旧环境字段中的 Emby 凭据返回 401 |

两个容器的 /media 指向同一宿主目录。MoviePilot 的电影、电视剧整理目标分别与 Emby 的 movies、tvshows 单一库根目录相同，均使用 link、重命名、刮削和分类子目录。音乐目录不在 Kino 的电影和剧集范围内。只选整理后的两个库根目录，分别只读映射到 Kino 的 /media/movies 和 /media/series。未挂载下载目录或任何服务配置。Kino 不需要这些服务的密钥，也没有实现 Emby 协议、订阅或下载控制。

## 权限诊断与部署

Btrfs 两个库共有 191 个目录，均为 0700。126 个归 root，65 个归库根属主。1,363 个视频都归库根属主且为 0700，其中 548 个位于 root 所有的直接父目录下。库根 ACL 仅有基础属主、组和其他项。匹配库根 UID 仍然无法遍历，补充组也无法获得执行权限。未修改媒体属主、权限、ACL 或服务配置。

使用 [scripts/run-readonly.sh](../scripts/run-readonly.sh) 在主机上创建两个临时只读 bindfs 视图。主机挂载进程须能读取上述目录，本机以 root 执行。视图置于 root 专用 0700 临时父目录内，启用 default_permissions、ro、nosuid、nodev、noexec，向容器映射的目录为 0500，普通文件为 0400，归 10001:10001。容器仅绑定这两个只读视图，根文件系统只读，启用 no-new-privileges。实测 UID 10001，CapEff 全零，未给 Kino 添加 DAC_OVERRIDE。bindfs 是持续运行的主机特权组件，需保持可信并及时更新。

### 本机复测

需要 Linux、Docker、FUSE、bindfs、mountpoint 和 umount。本机从已配置的 Debian 软件源下载 bindfs 1.14.7 到私有临时目录解包，未全局安装。可在主机管理员终端使用已安装的 bindfs，或用下列步骤准备临时副本。

```sh
tools=$(mktemp -d)
(cd "$tools" && apt-get download bindfs && dpkg-deb -x bindfs_*.deb .) &&
export PATH="$tools/usr/bin:$PATH"
```

设置 MOVIES_ROOT 和 SERIES_ROOT 为宿主机电影、剧集库的绝对路径。可从 Emby 的 /media 挂载源拼接对应库目录相对于 /media 的后缀。只选两个整理目标目录。项目根目录运行以下命令，使用本机验收镜像和内存数据库。

```sh
(
  export MOVIES_ROOT SERIES_ROOT
  export KINO_IMAGE=kino:verify-4624af26 KINO_EPHEMERAL=1
  export KINO_SESSION_SECRET="$(openssl rand -hex 32)"
  ./scripts/run-readonly.sh
)
```

打开 http://127.0.0.1:18090/setup 创建临时管理员，在 /admin/libraries 添加 /media/movies 和 /media/series 并扫描。远程工作站可用 SSH 转发回环端口。在另一个终端执行 `docker stop kino-readonly`，等待前台脚本退出并卸载两个视图。临时数据库随容器销毁。异常断电或强制终止后，先确认容器已停止，再用 `findmnt -t fuse.bindfs -o TARGET` 核实此次创建的挂载点，逐一 umount，最后用 rmdir 清理空目录。

持续使用时取消 KINO_EPHEMERAL，保持签名密钥固定，默认命名卷为 kino-readonly-data。每次启动均需重新运行脚本建立视图。此次验证使用临时模式，未验证持久卷重启或开机自启。

## 逐文件对账

以两个整理根目录为基准，取 Kino 分页目录的可播放条目，通过管理员 files 接口读取相对路径。Emby 查询 `/emby/Items`，分别使用 Recursive=true、IncludeItemTypes=Episode 或 Movie、Fields=Path,MediaSources,ProviderIds、Limit=2500。每个主条目只有一个 MediaSource。移除容器挂载前缀，按所在库归一化为相对路径，保留大小写，先区分目录和普通文件，再比较集合。

| 指标 | 剧集 | 电影 |
| --- | ---: | ---: |
| Emby 主条目 | 1297 | 31 |
| 其中路径为普通文件 | 1297 | 28 |
| 其中为蓝光目录 | 0 | 3 |
| AdditionalParts 追加文件 | 37 | 1 |
| 展开后普通文件路径 | 1334 | 29 |
| Kino 首扫新增 | 1334 | 29 |
| Kino 重扫更新 | 1334 | 29 |
| 展开后任一侧独有的普通文件 | 0 | 0 |

逐个请求 38 个带 -Part 的主条目的 `/emby/Videos/{id}/AdditionalParts?Fields=Path,ProviderIds`，每个返回一个分段 B，恰好覆盖原先全部 38 个差异路径。37 个剧集分段分布于三个季目录，数量为 12、12、13。每对视频在同一目录且文件名仅 PartA、PartB 不同，36 对具有一致的非空 ProviderIds，另两对均缺少该标识。库内视频 inode 各自唯一。差异来自分段统计方式，没有路径证据指向版本重复、过滤或漏识别。Kino 继续按文件独立直放，配对条目增加分段标识，不自动连播。

Emby 另外三条电影路径均为 bluray 容器目录，含 BDMV，分别含 1、2、1 个 m2ts。Kino 不解析蓝光播放列表，未将光盘片段误作独立电影。44 份 tvshow.nfo 中有两份同标题、同年份、同 TMDB ID，Kino 展示 43 部剧、72 季。145 个三位集号保留。按标题归组仍可能合并同名不同作品。

## 实际浏览器播放

使用本机 Playwright 驱动 Linux 无头 Chrome for Testing 161.0.8219.4，关闭 GPU，限制页面请求到本机临时 Kino。通过 UI 登录、进入库、选择条目、从详情打开播放器。用 ffprobe 只读确认七个样本的编码。监测 HTMLMediaElement 时间、解码帧、音频解码字节、MediaError、Chrome Media 解码器、seeked 事件及 Kino 进度接口。未录屏、导出音轨或保存媒体副本。

| 样本 | 播放时间（秒） | 解码帧 | 音频解码字节 | 结果 |
| --- | --- | --- | --- | --- |
| MKV H.264/AAC | 1.39 → 16.12 | 46 → 113 | 27135 → 65584 | 音画解码，保存 16120 ms |
| MP4 H.264/AAC | 1.61 → 16.12 | 43 → 184 | 47017 → 194265 | 音画解码，保存 16119 ms |
| MKV H.264/AC-3 | 1.71 → 16.12 | 45 → 121 | 0 | 仅画面，已提示未检测到音频解码 |
| MP4 HEVC/AAC | 1.61 → 16.11 | 0 | 46812 → 81899 | 仅音频，已提示无画面，进度保持 0 |
| MKV HEVC/E-AC-3 | 0 | 0 | 0 | NotSupportedError，MediaError 4，Chrome Media 14 |
| TS H.264/AAC | 0 | 0 | 0 | NotSupportedError，MediaError 4，Chrome Media 12 |
| TS H.264/MP2 | 0 | 0 | 0 | NotSupportedError，MediaError 4，Chrome Media 12 |

前四个样本将 currentTime 设为 15 秒后均收到 seeked，时间继续推进，MediaError 为空。后面三个均显示直放不兼容提示，无法测试拖动。H.264/AAC 两例都检测到 FFmpegVideoDecoder 和 FFmpegAudioDecoder，采样时丢帧计数为零。两库的 MKV 和 TS 均实际读取过 HEAD 200、Range 206 的 32 字节响应，TS 的结果说明传输成功不能代表浏览器可以解码。

修复前 HEVC/AAC 无画面时仍保存了 16121 ms，AC-3 无声时页面没有提示。修复后通过 videoWidth 阻止纯音频播放写入观看进度，并在浏览器报告已解码音频为零时提示可能无音轨或编码不兼容。音频计数属于可选浏览器能力，未确认扬声器输出。Kino 仍只提供原文件直放，不做转封装或转码，未验证其他浏览器、硬件解码或局域网性能。

另一次从空数据库复测登录和选片，在 Chrome 原生控件上实际按下鼠标、拖动并松开。待 seeking 结束后恢复播放，MKV 从约 16 秒跳至 1648 秒，解码帧从 115 增至 190，MP4 从约 16 秒跳至 1729 秒，解码帧从 184 增至 433。两者音频计数均继续上升，readyState 为 4，无媒体错误。

## 构建及清理

默认 Go 1.19.8 无法解析项目 go.mod，使用本机缓存的 Go 1.27.5 Alpine 构建环境，在断网、只读源码容器中通过 gofmt 检查、`go test ./...`、`go vet ./...` 和 CGO_ENABLED=0 原生构建。仓库 Dockerfile 离线构建为 kino:verify-4624af26。所有前端 JS 通过 node --check，`node tests/player.test.cjs` 三个模拟轨道测试通过。启动脚本通过 sh -n 和真实容器运行。实库重扫均无新增或移除，74 个剧集文件和 2 个电影文件显示分段标签。

一次测试驱动在容器就绪前超时，已停止对应容器并卸载两个视图。后续使用健康检查等待启动。所有临时验收实例与视图均已关闭，没有常驻监听端口。

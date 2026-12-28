# Data Model: 轻量个人媒体服务器

## User

- id：不透明稳定标识；name：实例内唯一登录名。
- password_hash：只保存安全哈希；role：administrator/viewer；enabled：停用状态。
- created_at、updated_at。viewer 通过 UserLibraryGrant 获得媒体库访问权。
- 首版只有一个 administrator，且不能停用。创建账号接口只创建 viewer；管理员账号通过首次设置产生。
- 停用或删除授权后，已有 session 的后续请求必须重新读取 User.enabled 与当前授权并立即拒绝。

## Library

- id：不透明稳定标识；name：显示名称；type：movies/series；root_path：管理员配置的本地根目录。
- enabled、created_at、updated_at。解析媒体路径不得越过 root_path。

## MediaItem

- id：稳定不透明标识；library_id：归属库；parent_id：剧集层级关系。
- kind：movie/series/season/episode；title、sort_title、year、overview、artwork_path、season_number、episode_number 可空。`artwork_path` 通过 `0005_media_artwork.sql` 添加，保留已应用 `0002_media_catalog.sql` 的兼容性。
- metadata_source：filename/nfo/mixed；created_at、updated_at、last_seen_scan_id。
- 仅 movie 和 episode 可播放。低置信度文件不得挂到不相关条目。

## MediaFile

- id、media_item_id、relative_path、size_bytes、modified_at、content_type、etag。
- relative_path 必须相对媒体库根目录，禁止绝对路径和上行段。响应前重新检查目标位于根目录中。

## UserLibraryGrant

- user_id、library_id 唯一组合。管理员有管理权限；viewer 只访问显式授权的库。
- 目录、详情、图片和媒体请求使用同一授权规则。
- 更新账号授权时在同一事务内替换全部授权；空集合表示撤销全部媒体库权限。授权集合中的每个媒体库必须在写入时存在且启用。

## PlaybackProgress

- user_id、media_item_id 唯一组合；position_ms、duration_ms、state（in_progress/completed）、updated_at。
- position_ms 不小于零；只能由已认证且有库权限的用户更新；用户之间隔离。
- duration_ms 为 0 表示未知时长；已知时长下 position_ms 不得超过 duration_ms。显式 completed 或到达已知时长末尾时保存 completed；重新播放并提交较早位置可回到 in_progress。未保存过的条目返回零值及 updatedAt=null，不预先创建记录。

## Scan

- id、library_id、status（queued/running/completed/failed/cancelled）。
- started_at、finished_at、files_seen、items_created、items_updated、items_removed、error_summary。
- 状态迁移为 queued → running → completed 或 failed；queued 也可直接进入 failed。已完成或失败的任务不能再次迁移，活动扫描由媒体库级唯一约束保证最多一项 queued/running。
- failed 必须写入 finished_at 和 error_summary，且不会修改上一次成功扫描的 catalog。服务异常退出遗留的 queued/running 扫描在下次启动时转为 failed，并释放活动扫描槽位。扫描列表按 started_at 从新到旧返回。
- 成功扫描在一个事务内 upsert 当前发现结果、删除未发现的文件和空父级、写入统计并将任务标为 completed；可匹配的 MediaItem 保留原 ID。目录变更与 completed 状态原子提交，进程在提交前退出时两者都不可见。

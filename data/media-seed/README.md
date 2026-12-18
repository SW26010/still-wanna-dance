# 预置资源快照

`media-seed.json` 随 Go 程序嵌入，不需要联网。当前快照版本 `20261219000000` 包含 10,598 个资源、10,623 条歌曲映射，其中 10,569 个资源有已知字节数，29 个大小未知。文件只含 MD5、可选大小、歌曲 ID 与来源摘要，没有 URL、文件路径、播放统计或用户偏好。

当前 v9 仅在明确建库时，在建表和设置格式版本的同一事务中导入 `media`、占位 `songs` 和 `song_media`。失败全部回滚；普通打开、选择已有库和软件升级不再注入预置，不保存 media_seed 状态。预置不建立清单成员、水位或 URL，也不表示已有视频；后续 API 观察和备用清单继续按各自规则更新或补缺。

数据库和预置生命周期见[清单版本记录](../../docs/song-catalog-design.md#清单版本记录)。保留构建版本、生成输入来源摘要、生成阶段校验及产物哈希，用于追踪发行材料，不触发已有库更新。

2026-12-19 使用 Udon/Kiva `20261218203602`、WannaInfo `20260215004959` 清单和 v9 参考库的只读脱敏投影生成。Udon 和 Kiva 的 10,621 首歌曲均有映射和已知资源大小，另保留两首历史歌曲的映射。相比 `20261029000000`，新增 152 条映射和 152 个已知大小的资源，原有映射与大小全部保留。

生成器按清单版本降序处理，同版 MD5 冲突时拒绝生成。Udon 不提供 MD5，只记录输入来源。参考库映射优先于备选清单。v9 直接使用 `song_media`，v7/v8 优先取 `song_urls` 中各歌曲最后一次 API 观察。各输入 SHA256 在文件的 `sources` 中。

维护时仅在需要更新发行快照时重新生成，不启动持续同步任务。所有原始输入和本地脱敏投影放在忽略的 `artifacts/`，不提交用户数据库。导出使用正常只读 SQLite 事务，包含已提交 WAL，既不改日志模式也不复制单独主库：

```powershell
python scripts/export-media-seed.py <参考库.sqlite> artifacts/local-media-projection.json --version <采集版本>
go run -mod=readonly scripts/build-media-seed.go -version <发行快照版本> -reference artifacts/local-media-projection.json <udon.json> <kiva.json> <wanna.json>
```

没有参考库时可省略 `-reference`，此时大小未知。生成器只读取显式输入、不联网，固定输入可得到字节相同的输出。修改快照必须提高版本，运行预置加载/重开/补缺测试，并更新资源策略中的精确字节数和 SHA256。旧库投影仅是开发时生成素材，不是产品迁移路径。

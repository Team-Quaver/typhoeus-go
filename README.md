# Typhoeus Server (Go)

Quaver Typhoeus 的 Golang 服务后端。替代 L-1124 版 Python API 服务端与 Typhoeus 1.0 后端

## 功能

- **QQ 音乐集成**
  - **登录**：QQ 二维码 / 微信二维码 / QQ 音乐手机客户端扫码 + 凭证自动刷新 + 登出
  - **账号**：主页信息、VIP 会员信息、我喜欢（红心列表）、自建歌单、收藏歌单
  - **音乐网盘**：GetMatchAudio 分页读取、在线刮削、导入歌词/封面、自定义展示信息
  - **播放流（Typhoeus）**：
    - 明文高阶档解析、播放：标准 128 → HQ → SQ(FLAC/OGG 640) → **臻品音质 2.0 / 全景声 5.1 / 7.1 / 母带 / DTS:X / 杜比全景声(AC-4)**
    
    - 会员门控 + rank 回退 + 回退链降权
    - 首块嗅探防「明文档位偶发下发密文」；加密流解密后嗅探验证 ekey 正确性
    - 标准 Range 中继（206/416/后缀区间），断流自动按已发字节重连续传
    
  - **歌单**：详情、新建/删除/重命名（EditPlaylist 写前读回其他设置、写后回读校验）、加歌/删歌、**全量重排序**（SeqSonglist）、红心收藏/取消、歌单收藏/取消；
    写接口收**读侧 Song.type 原值**，写侧枚举转换收口在 SDK（`modules.ToSonglistWriteType`，
    对齐上游 PR 306：0/1→0；5/111/112/113 原样；其余→1）
  - **每日三十首**：系统虚拟歌单 `dirid=202`（每天由服务端重新生成）
  - **无限电台**：猜你喜欢多轮串行拉取 + 按 mid 去重（上游单次只给 5 首）
  - **其余**：搜索（类型/综合/补全/热搜）、榜单、专辑、歌手、歌词、热评
- **系统集成**： MPRIS/NowPlaying/SMTC、Inhibit/电源断言、XDG 桌面门户与全局快捷键。

> [!CAUTION]
> **Fuck Anthropic, BPC**：
>
> 本项目禁止使用 Claude 系列模型，Claude 家族 Harness 贡献，本项目有权关闭因使用 Claude 的合并请求
>

## 运行

```bash
go build -o typhoeus-go ./cmd/quaver-server
QUAVER_PORT=3200 ./typhoeus-go        # 默认 http://127.0.0.1:3200
```

| 环境变量 | 说明 |
|---|---|
| `QUAVER_PORT` | 监听端口（默认 3200） |
| `QUAVER_CONFIG_DIR` | 配置根目录（Electron 主进程注入） |
| `QUAVER_CACHE_DIR` | 缓存根目录（Electron 主进程注入；音乐缓存落在其 `music/` 下） |
| `QUAVER_CREDENTIAL_MODE=external` | 凭证经 stdin/stdout 交接给主进程加密落盘；未设 = memory 模式（登录只驻内存） |
| `QSG_DEBUG_CGI=1` | （诊断用）向 stderr 打印每条 CGI 请求体——**含凭证，勿在日志中留存** |

**凭证交接**（与 ui/electron/keyring.mjs 的 `QCRED1 ` 前缀逐字兼容）：
- 启动时主进程往 stdin 写一行 `QCRED1 {json}`（或 `QCRED1 null`）；
- 登录/刷新/登出时本进程往 stdout 回写 `QCRED1 {json|null}`，由主进程加密落盘。
- memory 模式绝不读写凭证明文——宁可不持久化。

设备指纹 `device.json`（非密钥）与缓存 `device.cache.json`（QIMEI/匿名会话）存于配置目录。

音乐磁盘缓存（弱网复播，加密落盘 `*.quaverlocalcache`）走**缓存目录**，与配置分家：
Linux `$XDG_CACHE_HOME/quaver-music`、Windows `%LocalAppData%\Quaver Music\Quaver Cache`、
macOS `~/Library/Caches/Quaver Music`；用户可在设置页自定义位置（主进程经 `QUAVER_CACHE_DIR`
注入，或 `POST /cache/music/dir` 热切换，已有缓存随之搬迁）。旧版落在配置目录 `cache/music`
下的缓存，首次打开默认缓存目录时自动搬家。

## HTTP API

统一信封：成功 `{code:0, msg:"ok", data:…}`；失败 `{code:-1|-<status>, msg:…}` + 对应 HTTP 状态码
（401 凭证无效 / 403 会员门控 / 404 流过期 / 422 参数 / 429 风控 / 451 加密档拒绝 / 502 上游）。

| 方法 | 路径 | 说明 |
|---|---|---|
| GET  | `/login/qrcode/{qq\|wx\|mobile}` | 取登录二维码（data=base64 图，img=dataURL） |
| GET  | `/login/qrcode/{type}/status?identifier=` | 轮询状态（mobile 型走 MQTT 后台推送） |
| GET  | `/login/status` / `/login/refresh` | 登录态 / 手动刷新凭证 |
| POST | `/login/logout` | 登出 |
| GET  | `/user/me` `/user/vip` `/user/liked` `/user/created-songlists` `/user/fav-songlists` | 账号信息 |
| GET  | `/user/followed-singers?page=&num=` | 关注的歌手列表（`{singers:[{mid,name,pic}], hasmore}`；page 默认 1，num 默认 20 且上限 100） |
| GET  | `/user/cloud` | 音乐网盘（兼容上游形状；`offset`/`limit`） |
| GET  | `/cloud/library` | 音乐网盘完整快照（条目 + 统计 + 刮削进度） |
| GET/POST | `/cloud/scrape` | 刮削进度 / 开始刮削 `{keys?,all?,force?}` |
| POST | `/cloud/meta/set` | 自定义展示信息 `{key,title?,artist?,album?}` |
| POST | `/cloud/playback` | 回写播放状态 `{key,state,error?}`（matched/resolved/blocked） |
| POST/DELETE | `/cloud/lyric/import` · `/cloud/lyric/import/{key}` | 导入 / 撤销自定义歌词 |
| POST | `/cloud/cover/import` | 导入自定义封面 |
| GET  | `/cloud/lyric/{key}` `/cloud/cover/{key}` | 云盘歌词 / 封面资源 |
| GET/POST/DELETE | `/weiyun/status` · `/weiyun/auth*` | 微云 Skill API Key 状态 / 授权、轮询、撤销 |
| GET  | `/weiyun/music/{file_id}` | 微云兜底中继；正常播放走 `/stream/resolve` |
| GET  | `/stream/tiers` | 会员等级 + 可播/全量档位表（含 `encrypted` 标记） |
| POST | `/stream/resolve` | `{mid, media_mid?, tier, auto?, deprioritize?, cloud_file_id?, cache_seed?}` → 换取中继 token |
| GET  | `/stream/{token}` | Range 透传中继（`<audio>` 的 src 指这里） |
| POST | `/song/urls` | 批量取链（file_type 序号表见 `server/handlers_content.go`） |
| GET  | `/song/{id\|mid}/detail` `/song/{v}/url` `/song/{v}/lyric` `/song/{id}/comments` | 歌曲域 |
| POST | `/song/like` `/song/unlike` | 红心（`{song_id, song_type}`，song_type=**读侧 Song.type 原值**） |
| GET  | `/songlist/{id}/detail` | 歌单详情（每日30首走 `/recommend/daily`） |
| POST/DELETE | `/songlist/{id}/like` | 歌单收藏/取消 |
| POST/DELETE | `/songlist/{dirid}/songs` | 加歌/删歌（`{song_id, song_type, tid?}`） |
| POST | `/songlist/create` | 新建自建歌单（`{name}`） |
| POST | `/songlist/rename` | 重命名自建歌单（`{tid, name}`；校验普通自建归属、只改名称，写后读回不一致时回写失败不重试） |
| POST | `/songlist/{dirid}/order` | 歌单全量重排序（`{tid?, songs:[{song_id, song_type}…]}`；songs 必须是**全部**歌曲的新顺序，部分提交会打乱未提交歌曲） |
| GET  | `/songlist/fav/check` | 已收藏歌单 ID 集合 |
| GET  | `/search` `/search/general` `/search/complete` `/search/hotkey` | 搜索域 |
| GET  | `/recommend/guess` `/recommend/songlist` `/recommend/newsong` `/recommend/daily` | 推荐域 |
| GET  | `/top/category` `/top/{id}/detail?period=` | 榜单（period 可回查历史周/日/实时期次） |
| GET  | `/album/{id\|mid}/detail` `/album/{v}/songs` | 专辑 |
| GET  | `/singer/{mid}/info` `/songs?order=` `/albums` `/similar` `/desc` | 歌手 |
| POST/DELETE | `/singer/{mid}/follow` | 关注 / 取消关注歌手（成功 `data.ok=true`；上游业务码非 0 返回 400 `code:-1`） |

档位 id：`128` `320` `320ogg` `640ogg` `flac` `atmos2` `atmos51` `atmos71` `master` `dts` `atmosdb` `vinyl`。
带 `encrypted: true` 的响应表示该流由后端不落盘解密（仅会员使用）。

## 已知边界

- 匿名搜索（`/search`）可能触发上游风控（429），登录后正常——与上游客户端行为一致。 
- 手机验证码登录（SMS）上游支持但未在本服务暴露，需要时可加


## 许可

LGPLv3

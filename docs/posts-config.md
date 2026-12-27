# 新帖配置规范（v1）

本文件定义 `post-builder/`、`shared/go/postsrewrite`、各端代理与 Android 应用共同使用的
`rhodes-posts.json` 格式与运行行为。

## 1. 配置文件

配置文件是单个 JSON 对象，建议命名为 `rhodes-posts.json`。头像与配图以 base64 内嵌，
不引用外部文件或网络资源。

```json
{
  "version": 1,
  "kind": "rhodes-posts",
  "exportedAt": "2026-01-01T00:00:00.000Z",
  "placement": {
    "officialIndex": 0
  },
  "posts": [
    {
      "id": "AbCdEfGhIjKlMnOpQrStU",
      "mode": "insert",
      "index": 0,
      "time": "2026-01-01T12:00:00+08:00",
      "timestamp": 1767240000000,
      "replacePostId": null,
      "author": {
        "name": "ExampleUser",
        "nameColor": null,
        "avatar": {
          "mime": "image/jpeg",
          "data": "<base64>"
        }
      },
      "content": "[c=#0098dc]示例文案[/c]",
      "images": [
        {
          "mime": "image/png",
          "data": "<base64>",
          "width": 1200,
          "height": 800
        }
      ]
    }
  ]
}
```

### 字段说明

| 字段 | 说明 |
| --- | --- |
| `version` | 固定为 `1` |
| `kind` | 固定为 `"rhodes-posts"` |
| `placement.officialIndex` | 缺少显式 `index` 时的回退索引，默认 `0` |
| `posts[].id` | 本地唯一 ID；新增帖使用 21 位 `[A-Za-z0-9_-]`，替换帖保留官方 ID |
| `posts[].mode` | `insert`、`replace` 或 `replaceById`；缺省时有 `replacePostId` 视为 `replaceById`，否则视为 `insert` |
| `posts[].index` | 非负整数，按官方原始列表从 0 计数；`replaceById` 忽略此字段 |
| `posts[].time` | ISO 8601 时间字符串，用于记录与回退解析 |
| `posts[].timestamp` | 毫秒时间戳；同一索引下多条插入按此倒序、相同时间按配置顺序 |
| `posts[].replacePostId` | 仅 `replaceById` 使用，指定被替换的官方帖子 ID |
| `posts[].author.name` | 昵称 |
| `posts[].author.nameColor` | 可选 `#RRGGBB`，`null` 使用默认颜色 |
| `posts[].author.avatar` | 头像 `{mime, data}` |
| `posts[].content` | 富文本原文，见第 2 节 |
| `posts[].images` | 至少一张配图；第一张为封面；每项含 `mime`、`data`、`width`、`height` |

支持的内嵌图片格式为 PNG、JPEG、WebP 与 GIF。服务端按文件头重新识别 MIME，并在声明值
不准确时自动纠正；其他格式应由构建器在浏览器中转为 PNG 后写入配置。

## 2. 富文本语法

解析最大递归深度为 16，支持以下规则：

- 颜色：`[c=#0098dc]文字[/c]`（3 至 6 位十六进制颜色）
- 加粗：`**文字**`
- 删除线：`~~文字~~`
- 整行居中：`[center]整行文字[/center]`（必须独占一行）
- 表情：`:GsO3:`（代码由 `[A-Za-z0-9_-]{2,32}` 组成）
- 换行：`\n`

不认识的表情代码会被页面显示为 `[code]`。为避免时间、链接等普通文本被误识别，代理与
构建器会把未收录的 `:code:` 字面文本改写为 `:\u200Bcode:`（在起始冒号后插入零宽空格
U+200B）。该处理幂等，不改变可见文本。

构建器内嵌了当前支持的 25 个表情代码及常见 Unicode 别名，用于选择与自动转换。为遵守
第三方素材边界，构建器不包含官方表情图片或 CDN 地址；预览中已知代码显示为代码标签，
实际页面由客户端按代码渲染。未映射到已知代码的 Unicode 字符保持原样。

## 3. 排序与列表规则

- 代理不自行猜测帖子时间；客户端完全按 API 返回数组顺序展示。
- `index` 以官方原始列表为基数：`0` 表示官方第 1 条之前（`insert`）或官方第 1 条（`replace`）。
- `insert`：插在对应官方索引之前；`index >= 官方数量` 的组按索引升序追加到末尾；同一索引
  多条插入按 `timestamp` 倒序排列。
- `replace`：原地替换对应索引的条目，保留原 ID、位置、点赞/收藏、分类等结构字段；越界忽略。
  同一索引不允许多条替换。
- `replaceById`：按 `replacePostId` 原地替换，在所有列表页生效，保留原 ID 与状态字段。
- 按索引的插入/替换只在 `category=all` 且无 `cursor` 的首屏生效；`replaceById` 在所有页面生效。

## 4. 代理端行为

适用于 `windows-proxy`、`android-proxy`、`ios-proxy-on-windows` 与
`ios-proxy-on-linux`，共同复用 `shared/go/postsrewrite`。

### 配置加载

- 代理启动时必须提供有效配置；文件缺失或非法会直接报错退出。
- 运行期间配置按修改时间与大小热加载；新文件非法或暂时缺失时继续使用上一份有效配置。
- 配置热加载后保留当前进程内的合成帖点赞状态与最近官方首帖 ID。
- 未配置任何帖子（`posts: []`）是合法配置，所有内容保持原样。

### Feed 改写

`GET /sub-server/communication-channel/api/posts`：

1. 解析 `{code, data:{posts, nextCursor, hasMore}}`；只处理 `code === 0` 且 `posts` 为数组的响应。
2. 记录原始首条官方帖 ID，用于 `mark-read` 重写。
3. 在所有页面应用 `replaceById`，保留原 ID 与互动字段。
4. 在 `category=all` 首屏应用 `replace` 与 `insert`。
5. 在 `category=favorites` 首屏，将当前已本地点赞的合成帖按最近点赞顺序插入列表前部。
6. 保持 `nextCursor` 与 `hasMore` 不变。

合成帖结构如下：

```json
{
  "id": "<id>",
  "type": "pic",
  "title": null,
  "content": "<content>",
  "coverUrl": "<images[0]>",
  "coverAspectRatio": 1.5,
  "coverParams": null,
  "assets": [
    { "type": "image", "url": "<images[0]>", "width": 1200, "height": 800 }
  ],
  "author": { "name": "<name>", "avatar": "<avatar>" },
  "displayParams": { "authorNameColor": null, "detailAuthorNameColor": null },
  "likedBy": [],
  "categories": [],
  "isFavorited": false,
  "isNew": false
}
```

`coverAspectRatio` 为第一张图片宽高比，四舍五入到 6 位小数。

### 图片资源

- 图片由代理通过同源 `https://<target-host>/__rhodes/assets/<sha256前16位>.<ext>` 提供。
- URL 与内容哈希绑定；配置变更后自动生成新的资源 URL。
- 本地资源按内容类型返回并设置 `X-Content-Type-Options: nosniff`。

### 合成 ID 防护与本地状态

- `POST /api/posts/mark-read`：若 `lastSeenId` 是合成帖 ID，改写为已知的官方首帖 ID；
  尚无官方 ID 时本地返回成功、不发送上游。
- `POST /api/posts/<id>/favorite`：若 ID 属于新增帖，不发送上游；记录 `favorited=true`，
  本地返回 `{"code":0,"msg":"","data":{"favorited":true}}`。
- `DELETE /api/posts/<id>/favorite`：清除本地点赞状态，本地返回对应 `false` 响应。
- 已点赞合成帖会出现在 `category=favorites` 首屏；取消点赞后从该列表消失。
- 本地点赞状态只保存在当前代理进程内，不写入远端，代理重启后重置。
- 替换帖使用官方 ID，上述合成 ID 规则不会介入。

### 刷新与缓存

对 `GET /api/posts`、`/api/categories` 与 `/api/emojis`：

- 转发前设置 `Accept-Encoding: identity`，移除 `If-None-Match`、`If-Modified-Since`、
  `If-Match`、`If-Unmodified-Since` 与 `If-Range`。
- 返回前移除 `Content-Encoding`、`ETag`、`Last-Modified` 与 `Content-MD5`，设置
  `Cache-Control: no-store, max-age=0`。
- 即使正文未改写也执行上述处理，确保分类切换与上滑刷新获得完整 200 正文，而不是空 304。

### 页面与范围

- 页面、脚本与样式始终从真实上游转发，不在仓库或安装包中保存官方页面副本。
- `windows-proxy`、`ios-proxy-on-windows` 与 `ios-proxy-on-linux` 仅拦截指定 SNI；
  Android 通过 hosts 将目标域名导向本地代理。
- 其他域名与其他 TLS 连接保持原始转发/透传，不经过内容改写。

## 5. 构建器要求

`post-builder/post-builder.html` 是可直接通过 `file://` 打开的单文件工具，无外部依赖。

- 每条帖子支持头像、昵称、昵称颜色、操作模式、索引、时间、富文本和多张配图。
- 富文本编辑器提供颜色、加粗、删除线、整行居中、表情代码、清除格式与实时预览。
- Unicode 仅在映射到已知代码时转换为 `:code:`；其他字符保留原样。
- 表情选择器只显示代码与 Unicode 别名，不附带官方素材图片。
- 配图支持多选、拖放、任意尺寸；PNG/JPEG/WebP/GIF 保留原格式，其余浏览器可解码格式转为 PNG。
- 支持多条帖子、复制、删除、排序、导入继续编辑与导出单文件 JSON。
- 导出前校验重复替换索引、重复 ID、空昵称、缺少配图等问题。

重新生成单文件产物：

```powershell
python post-builder\build.py
```

## 6. 典型路径

- Windows：项目根目录 `rhodes-posts.json`，可通过 `start.py --config` 覆盖。
- Android 应用：`/data/local/tmp/rhodes-mitm/posts.json`，由应用校验后原子写入。
- `ios-proxy-on-windows` 与 `ios-proxy-on-linux`：默认读取项目或 Release 解压目录的
  `rhodes-posts.json`，可通过 `--config` 覆盖。

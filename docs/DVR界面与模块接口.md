# DVR 界面与品牌模块接口

本文说明 DVR 本机界面和品牌后端之间的接口，不是厂商记录仪的设备协议，也不是向外网开放的 API。现有界面通过本机 HTTP（`127.0.0.1:18704`）与后端交互；后端按实际已确认的设备会话分发，模块自行转换设备协议。**不同品牌和固件不一定实现所有下列动作。**

## 连接、状态及能力

| 本机请求 | 数据与语义 |
| --- | --- |
| `GET /api/info` | `connected`、`session`、`brand`、`link`（`camera-ap`／`camera-sta`）、设备地址、`writable`；某些媒体类型可返回 `previewFormat`。同品牌若有多种协议，现有 DDPAI 入口还返回协议名、可用文件分类及拍照能力，详见下文。热点提示不代表已连上记录仪。 |
| `GET /api/status?session=<会话>&camMode=<镜头>` | 当前镜头状态、设备实际报告的录像状态、存储卡状态；支持时返回 `rectime`。部分设备只报告正在录像／未在录像，不应补造紧急录像状态或计时。 |
| `GET /api/settings` · `GET /api/storage` | 实际设置值、可选档位、可读／可写能力、设备版本及 SD 卡容量。容量现有通用字段 `usedspace`、`totalspace`（十进制 MB，已用／总量），需根据实际设备单位转换，剩余容量不能直接填为已用容量。当前单存储控件不把多卷容量合并为假 SD 卡。 |

品牌连接确认后建立实际设备会话。切换或断开必须使旧会话和媒体请求失效。统一能力注册仍是接入约定；现版本已有品牌专用实际入口，不能只填一个能力表就宣称模块完成。

## 实时画面

| 控件 | 本机入口或行为 |
| --- | --- |
| 实时播放 | 当前模块提供真实视频源；现有 RTSP 或本机 HTTP 预览入口，例如 `GET /live/preview-{ts,mp4,mjpeg,auto}?session=<会话>`。实际可用媒体取决于当前模块。 |
| 前摄／后摄 | `camMode=0/1`，前摄／后摄；只有确认设备支持后路才启用切换。 |
| 麦克风（录制声音） | `POST /api/action`，语义 `audio`、值 0/1，写入后读取设备结果；不同品牌路由可能有自己的同语义分支。 |
| 拍照／紧急录像 | `POST /api/action`，语义 `photo`／`event`；不支持时禁用。紧急录像不是锁定任意既有文件。 |
| 停止／恢复预览 | DVR 本机播放器动作，不发送记录仪普通录像启停指令。 |

## 我的文件与回放

| 本机入口 | 数据与行为 |
| --- | --- |
| `GET /api/files?path=<分类>&index=0&order=<排序>&count=12&session=<会话>&scope=<浏览标识>` | 现有 DVR 分类编号 5=普通录像、6=紧急录像、7=照片；模块映射自己的设备分类。排序 0/1 对应最新／最早，index 是偏移。按实际返回 `total`、文件项及会话。 |
| 文件条目 | `name`、`time`、`size`、`entryid`、`cammode` 等按设备实际提供；已确认的镜头／类型可用 `filelens`、`filetype` 表示，不根据文件名猜测。可用 `filedelete` 声明能否删除；未知镜头不得推断为前摄。已有特定协议可以用 `cammode=-1` 表示真实未知镜头，只有该协议已明确支持按稳定文件标识删除时，才允许传入该值，其它情况仍需确认镜头。 |
| `GET /media?path=<分类>&name=<文件名>&session=<会话>` | 读取设备文件数据，录像可按需要处理 HTTP Range/206；封面支持时 `coverformat=jpeg`、`cover=1`。不允许越过当前设备会话请求任意媒体地址。 |
| `POST /api/action`（删除） | 语义 `delete`，使用当前文件标识、分类、会话、已确认镜头及 `confirm=true`；取消不发送设备指令。 |

分类切换、选中、多选、全选、取消、播放暂停、进度拖动、查看详情、缩放是本地界面或播放器行为；必要时读取媒体数据，但不改变记录仪录像状态。回到文件页保留原分类、排序与页码。只有首次连接、从其他主页进入、明确刷新排序时重新刷新；翻页／未读分类按需读取，不持续轮询已经浏览的列表。

## 设置和维护

一般写操作通过 `POST /api/action` 表达语义。例如支持通用水印写入的模块，可接收 `action=watermark` 和开关值。字段和写入参数必须与当前品牌实际入口一致，不使用其他品牌的命令。实际端点仍可能有品牌专用语义。

| 设置 | 现有本机语义或字段 |
| --- | --- |
| 录制声音 | `audio`，`audiorecordstatus`，与实时页麦克风共享。 |
| 水印 | `watermark`；多项目设备可通过 `watermarkoptions`（如 `picture:off|date:on`）和 `watermarkwrite` 声明实际选项及写入能力。 |
| 录像分辨率 | `resolutionchoices`（按模块顺序）、`resolutionrow`、前后摄独立设置时的镜头相关字段；界面行号只用于选择已返回的 `resolutiontokens` 对应值，写入按实际设备选项和当前会话。普通录像和特殊录像模式的选项不得混用。 |
| 循环录像时长 | `duration` 或品牌相应语义，档位映射以实际设备为准。 |
| 行驶／停车灵敏度 | `impact`、`parking` 或实际品牌专用设置语义；记录设备实际支持的档位及只读／写入能力。 |
| Wi-Fi 配置 | `GET /api/wifi`、支持时 `POST /api/wifi`，切换 AP/STA 必须确认且不能在断线后重复执行旧请求；不返回或公开密码。 |
| 对时 | 当前模块支持的同步时钟入口，如 `sync-clock`；设备确认后才报告同步成功。 |
| SD 卡格式化／恢复出厂 | 支持时 `format`／`reset`，分别确认。目标是当前记录仪，取消不写入；若设备异步执行，最初的接受回包不代表完成。必须根据同一会话实际完成结果判断，尚未适配该流程时不开放操作。 |

## 界面如何使用回包

1. 读操作返回真实状态；未知、不支持、断线与正常零值不同。
2. 写操作按当前会话和品牌分发，品牌模块用实际厂商授权和协议完成；设置写入后回读，界面只按实际开关或选项显示，不额外添加无意义的成功提示。
3. 当前品牌不支持的功能禁用或不展示；不能借用其他品牌默认档位、伪造成功响应或把热点识别当成会话认证。
4. 原厂控件、字体、日夜主题、动效、手势及行驶限制由 DVR 统一维护；品牌模块提供状态、能力与业务数据，不替换现有界面。

## 新增功能或界面时

优先寻找已有同语义入口，提交品牌映射即可。确实缺少功能时，提供设备官方依据、字段读写语义、支持范围、错误／取消行为、确认方式和测试步骤。图标及交互由 DVR 维护，用相同语义的现有资源优先。


## 按实际请求串联一次对接（以盯盯拍为例）

以下请求描述的是 DVR **已有本机 HTTP 路由**，不是记录仪厂家接口。示例的 IP、会话和文件数据是虚构值；第三方开发者不需要运行私有 DVR 就能对照写模块、模拟设备回包。对于新品牌，要将其新的品牌/session 加入维护者的后端和 Java 绑定后，这些语义才可使用。

### A. 连接 → 页面状态 → 预览

1. 用户通过车机连接相应网络，模块从当前网络确认设备，认证成功后维护者在本机 `GET /api/info` 发布设备状态。
2. DDPAI 已有 info 返回的关键字段：`connected`、`searching`、`detectedBrand`、`brand`、`session`、`link`、`ip`、`model`、`firmware`、`liveFront`、`liveRear`。还有应用版本及 API 合约版本；`writable` 是某些路由的整体权限标志，具体设置仍看各功能实际返回的写权限。例如 DDPAI 即使 info 返回 writable=false，也由 per-setting 的 write 标志确定设置能力。
   当前 DDPAI 后端另返回 `ddpaiProtocol`（`vYou`、`NVT/DOD`、`NPD`、`Car`）、`ddpaiFileMask`（整数位图：1=普通录像、2=紧急录像、4=照片；相加表示组合，例如 5=普通录像＋照片，0=尚无对接分类）、`ddpaiCapture`（布尔值，表示当前协议是否接入公共拍照动作）。界面按这些字段处理可用分类和拍照按钮；仍须以真实设备返回为准，不能把接口存在当作拍照成功或保证设备有文件。这是现有品牌的本机映射，不是新品牌的强制字段名，也不是厂家协议。
3. 未连接时不得发布可用 session 或实时 URL；仅候选品牌不等于连接。连接后界面绑定当前 brand/session，现有绑定要求会话标识为非零十进制数字字符串（最多 20 位），不把厂商自己的认证 token 暴露给界面。
4. 对 DDPAI，前摄的状态读取请求示例：
   
```http
GET /api/status?brand=ddpai&session=10001&camMode=0
```

实际品牌 status 返回字段各有区别，DDPAI 的状态示例是 `{"record_status":"on"}`，只有确认状态才显示正在录像／未在录像；部分协议没有已确认的录像状态读取，此时不显示确定状态。具体 RTSP 地址或本机流由模块按设备确认；不指定未知媒体为 H.264/H.265。已有 DDPAI 预览控制会携带 brand、session、camMode、state 和当前预览 epoch；若新品牌仅需打开流，则不必模仿盯盯拍的设备控制调用。

### B. 文件列表 → 回放/照片 → 删除

示例请求：

```http
GET /api/files?brand=ddpai&session=10001&path=5&index=0&order=0&count=12
```

DDPAI 的成功回包结构示意（字段为现有本机接口的 JSON 标签，值为测试示例）：

```json
{
  "session": "10001",
  "total": 1,
  "file": [
    {
      "name": "example.mp4",
      "entryid": "101",
      "filedelete": true,
      "coverformat": "jpeg",
      "time": "2026-01-01  12:00:00",
      "size": 1048576,
      "cammode": 0,
      "filelens": "front",
      "filetype": "normal"
    }
  ]
}
```

`path` 5/6/7 为普通录像／紧急录像／照片，`index` 为起始偏移，`order` 0 最新／1 最早，`count` 当前列表最多 12。字段 `filelens` 可为已确认的 front/rear，`filetype` 对应实际录像/事件/照片类型，`entryid` 是设备文件稳定标识而非列表序号，`size` 例为字节数。部分正式品牌接收额外的浏览 scope/fresh，按实际分支语义处理，不把这些参数私自加进厂商协议。

```http
GET /media?brand=ddpai&session=10001&path=5&name=example.mp4
Range: bytes=0-1023
```

回放支持 Range 时返回设备真实范围、长度及 206；只读封面（`cover=1`）或原图（`path=7`）返回实际图像；取消、退出及新会话清理本次媒体。DDPAI 的录像回放另外支持当前播放令牌和结束处理，只有具备该语义的品牌才接入。

删除示例（当前会话、当前已有文件、已确认）：

```http
POST /api/action?brand=ddpai&session=10001
Content-Type: application/json

{"action":"delete","path":5,"entry":"101","camMode":0,"session":"10001","confirm":true}
```

确认取消不调用厂家删除命令。成功仅在设备明确确认后返回；失效对象/会话拒绝，文件页按实际结果更新。当前 NVT／DOD 分支的文件列表可能没有镜头元数据；只在该已接入分支中，实际 `cammode=-1` 且无镜头标签的条目可在确认后按文件标识删除，其他分支不得照套。

### C. 设置读取 → 写操作 → 最终回读

例如 DDPAI 的录音开关：

```http
GET /api/settings?brand=ddpai&session=10001&audio=1
```

单项查询按当前设备返回 `{"audiorecordstatus":1}`（1 开、0 关）。完整 settings 可提供 `audiowrite`、`durationoptions`、`durationvalue`、`durationwrite`、`watermarkoptions`、`watermarkwrite`、`resolutionchoices`（显示文本）、`resolutiontokens`（设备实际选项）、`resolutionrow`（当前选中项）、`resolutionwrite` 等。多个选项使用映射约定的分隔方式（如 `|`），不凭空补齐档位。存储容量另用 `GET /api/storage?brand=ddpai&session=10001`，真实单存储设备的成功示例为 `{"usedspace":256,"totalspace":1024}`（MB）；若当前协议不支持、回包不完整或有多个独立存储卷，不能用零值假装有容量，现有分支会报告不可用（501 等）。

```http
POST /api/action?brand=ddpai&session=10001
Content-Type: application/json

{"action":"setting-audio","value":0}
```

设备确认成功后 DDPAI 路由响应 `{"ok":true}`，DVR 随后再次 GET settings audio=1 读取实际状态。**收到 ACK 不直接把开关改为关**，只有回读确认 0 才显示关。不同品牌的请求结构可能有专门映射，以下为 DDPAI 当前已接入的语义，非所有设备必须复制：

| 操作 | DDPAI 当前动作名 | 回读 |
| --- | --- | --- |
| 录音 | setting-audio / audio | settings?audio=1 |
| 水印 | watermark（option、value、session） | settings |
| 录像时长 | setting-duration（option） | settings |
| 分辨率 | setting-resolution（option） | settings?resolution=1 |
| 老式碰撞灵敏度 | setting-impact（value） | settings?impact=1 |
| 百分比灵敏度 | setting-sensitivity（option、value） | settings?sensitivity=1 |
| 对时 | clock-check / clock-sync 按真实确认结果执行 | clock 检查 |

通用界面读写都绑定当前页面、设备 session 和请求代次；切页或断开后旧回包不能修改新界面。现有后端对参数错误、失效会话、明确未支持、设备失败等分别返回相应非 2xx 结果（例如 400、409、501、502）；模块不要将拒绝变成空成功数据。维护者为新品牌选择现有动作语义或补充必要的专用映射，并复用界面回读机制。


[新品牌接入指南](brands/接入新品牌.md) · [返回项目首页](../README.md)

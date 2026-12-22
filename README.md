# wxdl —— 微信视频号下载工具

单文件程序，支持Linux和Windows7及以上系统

## 用法

**交互式界面**，按提示登录、然后输入链接下载：

```bash
> welcome wxdl please login
> copy 'hy_user' here :
> copy 'hy_token' here :
> login successfully
> you can download video now
> Enter the video URL :
> where do you want to download? (Default is out) :
> downloading... /-\|  1.2 MiB / 3.4 MiB
> download successfully !
> here is your video : /abs/path/out/XXXXXXXXXX/标题——作者.mp4
> enter q to exit wxdl
```


```bash
# 下载一条（短链、预览页链接、裸短码、带链接的一段分享文字都行）
wxdl "https://weixin.qq.com/sph/XXXXXXXXXX"
wxdl get "XXXXXXXXXX" --out out --max-mb 300

# 只拿公开元数据和封面，不需要登录
wxdl "https://weixin.qq.com/sph/XXXXXXXXXX" --meta-only

# 登录元宝网页端
wxdl login --cookie 'hy_user=...; hy_token=...'
# 或者从标准输入粘贴，避免 Cookie 进入 shell 历史
wxdl login
wxdl auth-check

# 串行限速批量，中断后重跑同一条命令自动接续
wxdl batch links.txt --out out
```

`links.txt` 每行一个链接或短码，空行和 `#` 开头的行跳过。

下载好的视频在 `<输出目录>/<短码>/` 下，只有三个：

| 文件 | 说明 |
| --- | --- |
| `meta.json` | 文案、作者、发布时间、互动数、时长、分辨率、编码、样本信息 |
| `cover.jpg` | 封面 |
| `{description}——{author}.mp4` | 视频（字段缺失时回退 `video.mp4`） |

## 参数

下载 / 批量通用：

| 参数 | 说明 | 默认 |
| --- | --- | --- |
| `--out 目录` | 输出根目录 | `./out` |
| `--cookie-file 路径` | 登录文件 | `<状态目录>/yuanbao.cookie` |
| `--meta-only` | 只取公开元数据和封面，不需要登录 | 关 |
| `--max-mb N` | 单个文件大小上限（MiB） | 200 |

批量附加：
- `--min-gap N` / `--max-gap N`（每条随机等待，默认 5～10 秒）
- `--per-min N`（每分钟最多开始几条，默认 6）
- `--min-free-mb N`（磁盘最低可用空间 MiB，默认 300）
- `--` 后面的参数透传给每条下载。

## 退出码

| 码 | 含义 |
| --- | --- |
| 0 | 成功 |
| 1 | 输入、网络或文件错误 |
| 2 | 没有配置登录态（只存了 `meta.json` 和 `cover.jpg`） |
| 3 | 登录态失效，需要重新导入 Cookie |
| 4 | 链接有效但拿不到视频（已删除、仅图文、对方限制等） |
| 5 | 批量模式磁盘空间不足 |

## 登录元宝

本来想写一个傻瓜式控制台命令的，但是`hy_token`被保护了，控制台拿不到，得手动找了。

打开https://yuanbao.tencent.com/ ，并按下`F12`开发者工具

<img width="733" height="481" alt="图片" src="https://github.com/user-attachments/assets/2a17d4e5-90a9-45bd-8ba0-c5b32b260215" />

选择应用程序

<img width="507" height="732" alt="图片" src="https://github.com/user-attachments/assets/ad9fe468-3061-4438-8300-c4530d2f88e1" />

在左侧找到Cookie并打开

<img width="570" height="557" alt="图片" src="https://github.com/user-attachments/assets/0222f4ab-2c3e-42c8-bd45-ee2e6a3818ab" />

这里就可以找到`hy_user`和`hy_token`了，直接复制即可，不用解码


## ⚠️ 免责声明

```
本项目为开源项目
仅用于技术交流学习和研究的目的
请遵守法律法规,请勿用作任何非法用途
否则造成一切后果自负
若您下载并使用即视为您知晓并同意
```

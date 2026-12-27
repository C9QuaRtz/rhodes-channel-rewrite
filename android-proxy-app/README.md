# Rhodes Proxy Android 应用

Android 端本机 HTTPS 代理控制应用，包名 `com.rhodes.proxy`。应用负责释放 Go 代理、初始
化本机证书、写入配置并管理当前 Root 会话的代理开关。

## 前置条件

- Android 8.0（API 26）及以上、arm64（`arm64-v8a`）设备；当前 APK 仅内置 arm64 代理。
- KernelSU 或 Magisk Root 权限，并在 Root 管理器中给本应用（`com.rhodes.proxy`）授予
  超级用户权限。
- 从源码构建 APK 需要：Go 1.24+、JDK 17+、Android SDK build-tools 与一个平台
  `android.jar`。

## 构建

```powershell
$env:GO = '<go-executable>'
$env:JAVA_HOME = '<jdk-directory>'
$env:ANDROID_HOME = '<android-sdk-directory>'
python android-proxy-app\build_apk.py
```

输出默认写入 `android-proxy-app/build/RhodesProxy.apk`。如 SDK 目录结构不标准，可改为显式设置
`ANDROID_BUILD_TOOLS` 与 `ANDROID_PLATFORM_JAR`。

## Release 打包

Release 以 `android-proxy-app-arm64-<version>.zip` 发布（`<version>` 为带小写 `v` 前缀的
发布版本，例如 `v1.1.2`），包内 `runtime/RhodesProxy.apk` 为固定签名 APK、
`runtime/README.md` 为本 README，包根另有 `post-builder.html`、配置与故障排查文档及许可
文件；不单独发布 APK。Release 工作流使用固定签名密钥构建 APK，CI 使用 debug 签名 APK
验证同一打包流程。

### 签名

- 本地开发未设置签名变量时，构建脚本在忽略目录中生成临时调试签名库并复用。
- Release 工作流通过以下环境变量使用固定签名库：
  - `ANDROID_KEYSTORE`（签名库文件路径）
  - `ANDROID_KEYSTORE_PASSWORD`
  - `ANDROID_KEY_ALIAS`
  - `ANDROID_KEY_PASSWORD`
- 仓库不保存签名库、密码、构建产物或 `*.idsig`。

## 应用行为

APK 仅内置：

- `rhodes-proxy` Android/arm64 二进制
- 空的默认配置 `posts.default.json`
- `install-ca.sh`、`install-hosts.sh`、`start-proxy.sh`、`cleanup.sh`

不内置官方页面、静态证书、CA 私钥、个人配置或用户图片。

### 开启代理

1. 解压内嵌二进制与脚本到 `/data/local/tmp/rhodes-mitm/`。
2. 运行 `rhodes-proxy -init-certs -cert-dir /data/local/tmp/rhodes-mitm`：
   - 该安装首次生成唯一 CA（10 年）与 180 天目标叶证书；
   - 输出元数据与 CA 文件名哈希（OpenSSL `subject_hash_old` 兼容）。
3. 若不存在 `posts.json`，复制空默认配置；如果已有配置但非法，则启动失败并显示错误。
4. `install-ca.sh` 从元数据读取 8 位哈希，把 CA 写入当前会话的 Android CA 目录。
5. `install-hosts.sh` 为目标域名建立 hosts bind mount，覆盖 `netd`、`dnsresolver`、
   `zygote`、WebView 与游戏进程命名空间。
6. `start-proxy.sh` 启动 `127.0.0.1:443` 本地代理。

### 关闭代理

`cleanup.sh` 会：

- 结束代理进程；
- 卸载各命名空间中的 hosts bind mount；
- 从 CA 目录移除元数据中记录的文件；
- 清理全局 `http_proxy` 覆盖。

系统 CA 与 hosts 挂载只对当前启动会话有效；设备重启后自动恢复，重新使用应用时需再次
点击「开启代理」。

### 配置管理

- 「选择 / 导入配置 JSON」：通过系统文件选择器读取 `rhodes-posts.json`，由内嵌 Go
  二进制校验后原子替换 `posts.json`；代理按文件状态热加载。
- 「恢复默认配置」：恢复为内置空配置。
- 配置缺失、非法或运行中损坏时不会静默覆盖；启动要求有效配置，运行中加载失败保留上一份
  有效配置。

### 代理功能

- 页面与静态资源直接从真实上游转发，不保存官方页面副本。
- `/api/posts` 按共享核心规则改写；`/api/categories` 与 `/api/emojis` 强制完整 200 并禁用缓存。
- 合成帖 `favorite` 在本地响应并保持跨分类点赞态；`mark-read` 改写为真实官方帖子 ID。
- 本地点赞状态只存在于当前代理进程内，重启后重置。

## 权限与安全

- 应用需要 Root 才能操作 CA 临时目录与挂载命名空间。
- 不要在不信任的设备上保留 CA 或开启代理。
- 应用不会上传配置到远端；导入的 JSON 与图片仍可能包含个人隐私，请勿提交到公开仓库。
- 只在本机拥有或获授权的设备与账号上使用。

Root 授权、配置导入、APK 签名冲突与关闭清理问题见
[`../docs/troubleshooting.md`](../docs/troubleshooting.md)。

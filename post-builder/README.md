# 新帖配置构建器

`post-builder.html` 是可直接双击打开的单文件前端工具，用于生成三端代理使用的
`rhodes-posts.json`。

## 功能

- 多条帖子编辑、复制、删除、排序与导入导出。
- 昵称、昵称颜色、头像、文案、多张配图（第一张为封面）。
- 操作模式：插入、按索引替换、按 ID 替换。
- 富文本工具栏：颜色、加粗、删除线、整行居中、表情代码与清除格式。
- 已知表情代码与 Unicode 别名转换；未知 `:code:` 字面文本自动插入 U+200B 保护。
- 预览中已知表情以代码标签显示，不依赖或分发官方表情图。

## 开发与构建

源码文件：`template.html`、`app.js`、`emojis.json` 与 `build.py`。

```powershell
python post-builder\build.py
python -m unittest discover -s post-builder -p "test_*.py" -v
```

构建脚本把模板、脚本和最小表情元数据内嵌为 `post-builder.html`。仓库禁止提交任何图片
资产或官方 CDN 地址。

配置字段与导入校验见 [`../docs/posts-config.md`](../docs/posts-config.md)，常见导入与使用
问题见 [`../docs/troubleshooting.md`](../docs/troubleshooting.md)。

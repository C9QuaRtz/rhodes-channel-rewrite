## 变更摘要

-

## 关联 Issue

Closes #

## 验证

- [ ] 已运行相关 Go 测试与 `go vet`
- [ ] 已运行 `python -m unittest discover -s scripts -p "test_*.py" -v`
- [ ] 如修改配置构建器，已重新构建并运行 `python -m unittest discover -s post-builder -p "test_*.py" -v`
- [ ] 如修改打包/发布逻辑，已验证压缩包名称、`runtime/` 布局和小写 `v` 版本前缀
- [ ] 已运行 `python scripts/check_public_tree.py`
- [ ] 如涉及脚本或路径变更，已核对源码仓库与 Release `runtime/` 两种布局

## 安全、隐私与发布检查

- [ ] 不包含真实 IP/MAC、设备序列号、证书/私钥、`rhodes-posts.json`、完整日志或凭据
- [ ] 不包含官方页面/图片/脚本/feed，也不包含无许可证的第三方参考实现
- [ ] 未削弱默认安全边界（如目标选择、显式确认、清理与回滚逻辑）
- [ ] 已更新受影响文档（README、模块 README、`docs/troubleshooting.md`、`CHANGELOG.md`）
- [ ] 新行为有测试，或已说明无法自动测试的原因

提交前请阅读 [`CONTRIBUTING.md`](../CONTRIBUTING.md) 和 [`SECURITY.md`](../SECURITY.md)。

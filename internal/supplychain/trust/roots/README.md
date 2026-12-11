# 编进二进制的发布根公钥

这个目录里的 `*.pub`（PEM 格式的 ECDSA P-256 公钥，文件名去掉 `.pub` 即钥匙标识，如
`matrspace-root-2026.pub`）由 `internal/supplychain/trust` 用 `go:embed` 编进 `matrctl` 与
`matr-hostagent`，是校验发布版本清单与 `SHA256SUMS` 的信任锚（总体设计 4.10“验签公钥不取自被校验的包”；
实现规格 supplychain §3.1）。

- 只放公钥，任何私钥都不进仓库。
- 项目根钥匙由负责人在离线机器上生成并保管（密钥仪式，计划项 P4.5）。仪式之前这里没有 `.pub`，
  编出来的二进制没有内置根，发布验签一律失败（失败即拒绝）；开发与 CI 用开发构建的 `--dev-trust-root`。
- 指纹的定义：`sha256:` 加公钥 SubjectPublicKeyInfo DER 的 SHA-256 小写十六进制，可用
  `openssl pkey -pubin -in <文件> -outform DER | sha256sum` 复现；链接了本包的二进制在
  `version -o json` 的 `trustRoots` 里列出它们。
- 新增或更换根钥匙时，同时更新 SECURITY.md、官网与发行说明里公布的指纹。

## ① 直接推送、签名、读回

| 仓库 | index 推送后 digest 不变 | 读回的 artifactType | Referrers API | 回退标签 | 签名从哪里取到 | 公钥验签 | 私有 CA 验签 | 目录索引验签 | 标签分页（n=1） |
|---|---|---|---|---|---|---|---|---|---|
| zot | 是 (dd09de52aca4) | `application/vnd.matrspace.extension.v1` | HTTP 200 | 无 | referrers-api | True | True | True | 2 页  |
| zot21 | 是 (dd09de52aca4) | `application/vnd.matrspace.extension.v1` | HTTP 200 | 无 | referrers-api | True | True | True | 2 页  |
| dist | 是 (dd09de52aca4) | `application/vnd.matrspace.extension.v1` | HTTP 404 | 有 | fallback-tag | True | True | True | 5 页  |
| reg2 | 是 (dd09de52aca4) | `application/vnd.matrspace.extension.v1` | HTTP 404 | 有 | fallback-tag | True | True | True | 1 页  |
| harbor | 是 (dd09de52aca4) | `application/vnd.matrspace.extension.v1` | HTTP 200 | 无 | referrers-api | True | True | True | 2 页  |

## ② 镜像后对照（顶层 digest、子项与层、referrer）

| 格子 | 全部通过 | 标签 | digest 相同 | 子项与层（取到/总数） | 源 referrer 数 | 目标 referrer 数 | 缺的 referrer | 目标上签名从哪里取到 |
|---|---|---|---|---|---|---|---|---|
| harbor-pull `ext/catalog=repl/catalog` | False | index | True | 3/3 | 1 | 0 | 1 | none (API 200)  |
| harbor-pull `ext/catalog=repl/catalog` | False | revocations | True | 3/3 | 1 | 0 | 1 | none (API 200)  |
| harbor-pull `ext/widgets=repl/widgets` | False | 0.6.0 | True | 16/16 | 1 | 0 | 1 | none (API 200)  |
| harbor-pull `ext/widgets=repl/widgets` | False | 0.6.1 | True | 16/16 | 2 | 0 | 2 | none (API 200)  |
| harbor-push-dist `ext/catalog=fromharborrepl/catalog` | False | index | True | 3/3 | 1 | 0 | 1 | none (API 404)  |
| harbor-push-dist `ext/catalog=fromharborrepl/catalog` | False | revocations | True | 3/3 | 1 | 0 | 1 | none (API 404)  |
| harbor-push-dist `ext/widgets=fromharborrepl/widgets` | False | 0.6.0 | True | 16/16 | 1 | 0 | 1 | none (API 404)  |
| harbor-push-dist `ext/widgets=fromharborrepl/widgets` | False | 0.6.1 | True | 16/16 | 2 | 0 | 2 | none (API 404)  |
| harbor-push-zot21 `ext/catalog=fromharborrepl/catalog` | True | index | True | 3/3 | 1 | 1 | 0 | referrers-api (API 200)  |
| harbor-push-zot21 `ext/catalog=fromharborrepl/catalog` | True | revocations | True | 3/3 | 1 | 1 | 0 | referrers-api (API 200)  |
| harbor-push-zot21 `ext/widgets=fromharborrepl/widgets` | True | 0.6.0 | True | 16/16 | 1 | 1 | 0 | referrers-api (API 200)  |
| harbor-push-zot21 `ext/widgets=fromharborrepl/widgets` | True | 0.6.1 | True | 16/16 | 2 | 2 | 0 | referrers-api (API 200)  |
| mirror-dist-zot21 `ext/catalog=fromdist/catalog` | True | index | True | 3/3 | 1 | 1 | 0 | referrers-api (API 200)  |
| mirror-dist-zot21 `ext/catalog=fromdist/catalog` | True | revocations | True | 3/3 | 1 | 1 | 0 | referrers-api (API 200)  |
| mirror-dist-zot21 `ext/widgets=fromdist/widgets` | True | 0.6.0 | True | 16/16 | 1 | 1 | 0 | referrers-api (API 200)  |
| mirror-dist-zot21 `ext/widgets=fromdist/widgets` | True | 0.6.1 | True | 16/16 | 2 | 2 | 0 | referrers-api (API 200)  |
| mirror-harbor-dist `ext/catalog=fromharbor/catalog` | True | index | True | 3/3 | 1 | 1 | 0 | fallback-tag (API 404)  |
| mirror-harbor-dist `ext/catalog=fromharbor/catalog` | True | revocations | True | 3/3 | 1 | 1 | 0 | fallback-tag (API 404)  |
| mirror-harbor-dist `ext/widgets=fromharbor/widgets` | True | 0.6.0 | True | 16/16 | 1 | 1 | 0 | fallback-tag (API 404)  |
| mirror-harbor-dist `ext/widgets=fromharbor/widgets` | True | 0.6.1 | True | 16/16 | 2 | 2 | 0 | fallback-tag (API 404)  |
| mirror-layout-reg2 `ext/catalog=fromlayout/catalog` | True | index | True | 3/3 | 1 | 1 | 0 | fallback-tag (API 404)  |
| mirror-layout-reg2 `ext/catalog=fromlayout/catalog` | True | revocations | True | 3/3 | 1 | 1 | 0 | fallback-tag (API 404)  |
| mirror-layout-reg2 `ext/widgets=fromlayout/widgets` | True | 0.6.0 | True | 16/16 | 1 | 1 | 0 | fallback-tag (API 404)  |
| mirror-layout-reg2 `ext/widgets=fromlayout/widgets` | True | 0.6.1 | True | 16/16 | 2 | 2 | 0 | fallback-tag (API 404)  |
| mirror-zot-dist `ext/catalog=ext/catalog` | True | index | True | 3/3 | 1 | 1 | 0 | fallback-tag (API 404)  |
| mirror-zot-dist `ext/catalog=ext/catalog` | True | revocations | True | 3/3 | 1 | 1 | 0 | fallback-tag (API 404)  |
| mirror-zot-dist `ext/widgets=ext/widgets` | True | 0.6.0 | True | 16/16 | 1 | 1 | 0 | fallback-tag (API 404)  |
| mirror-zot-dist `ext/widgets=ext/widgets` | True | 0.6.1 | True | 16/16 | 2 | 2 | 0 | fallback-tag (API 404)  |
| mirror-zot-harbor `ext/catalog=ext/catalog` | True | index | True | 3/3 | 1 | 1 | 0 | referrers-api (API 200)  |
| mirror-zot-harbor `ext/catalog=ext/catalog` | True | revocations | True | 3/3 | 1 | 1 | 0 | referrers-api (API 200)  |
| mirror-zot-harbor `ext/widgets=ext/widgets` | True | 0.6.0 | True | 16/16 | 1 | 1 | 0 | referrers-api (API 200)  |
| mirror-zot-harbor `ext/widgets=ext/widgets` | True | 0.6.1 | True | 16/16 | 2 | 2 | 0 | referrers-api (API 200)  |
| mirror-zot-layout `ext/catalog=ext/catalog` | True | index | True | 3/3 | 1 | 1 | 0 | layout (API 0)  |
| mirror-zot-layout `ext/catalog=ext/catalog` | True | revocations | True | 3/3 | 1 | 1 | 0 | layout (API 0)  |
| mirror-zot-layout `ext/widgets=ext/widgets` | True | 0.6.0 | True | 16/16 | 1 | 1 | 0 | layout (API 0)  |
| mirror-zot-layout `ext/widgets=ext/widgets` | True | 0.6.1 | True | 16/16 | 2 | 2 | 0 | layout (API 0)  |
| mirror-zot-reg2 `ext/catalog=ext/catalog` | True | index | True | 3/3 | 1 | 1 | 0 | fallback-tag (API 404)  |
| mirror-zot-reg2 `ext/catalog=ext/catalog` | True | revocations | True | 3/3 | 1 | 1 | 0 | fallback-tag (API 404)  |
| mirror-zot-reg2 `ext/widgets=ext/widgets` | True | 0.6.0 | True | 16/16 | 1 | 1 | 0 | fallback-tag (API 404)  |
| mirror-zot-reg2 `ext/widgets=ext/widgets` | True | 0.6.1 | True | 16/16 | 2 | 2 | 0 | fallback-tag (API 404)  |
| mirror-zot-zot2 `ext/catalog=ext/catalog` | True | index | True | 3/3 | 1 | 1 | 0 | referrers-api (API 200)  |
| mirror-zot-zot2 `ext/catalog=ext/catalog` | True | revocations | True | 3/3 | 1 | 1 | 0 | referrers-api (API 200)  |
| mirror-zot-zot2 `ext/widgets=ext/widgets` | True | 0.6.0 | True | 16/16 | 1 | 1 | 0 | referrers-api (API 200)  |
| mirror-zot-zot2 `ext/widgets=ext/widgets` | True | 0.6.1 | True | 16/16 | 2 | 2 | 0 | referrers-api (API 200)  |
| mirror-zot-zot21 `ext/catalog=ext/catalog` | True | index | True | 3/3 | 1 | 1 | 0 | referrers-api (API 200)  |
| mirror-zot-zot21 `ext/catalog=ext/catalog` | True | revocations | True | 3/3 | 1 | 1 | 0 | referrers-api (API 200)  |
| mirror-zot-zot21 `ext/widgets=ext/widgets` | True | 0.6.0 | True | 16/16 | 1 | 1 | 0 | referrers-api (API 200)  |
| mirror-zot-zot21 `ext/widgets=ext/widgets` | True | 0.6.1 | True | 16/16 | 2 | 2 | 0 | referrers-api (API 200)  |
| sync-dist-zotsync `ext/catalog=fromdist/ext/catalog` | True | index | True | 3/3 | 1 | 1 | 0 | referrers-api (API 200)  |
| sync-dist-zotsync `ext/catalog=fromdist/ext/catalog` | True | revocations | True | 3/3 | 1 | 1 | 0 | referrers-api (API 200)  |
| sync-dist-zotsync `ext/widgets=fromdist/ext/widgets` | True | 0.6.0 | True | 16/16 | 1 | 1 | 0 | referrers-api (API 200)  |
| sync-dist-zotsync `ext/widgets=fromdist/ext/widgets` | True | 0.6.1 | True | 16/16 | 2 | 2 | 0 | referrers-api (API 200)  |
| sync-dist-zotsync21 `ext/catalog=fromdist/ext/catalog` | True | index | True | 3/3 | 1 | 1 | 0 | referrers-api (API 200)  |
| sync-dist-zotsync21 `ext/catalog=fromdist/ext/catalog` | True | revocations | True | 3/3 | 1 | 1 | 0 | referrers-api (API 200)  |
| sync-dist-zotsync21 `ext/widgets=fromdist/ext/widgets` | True | 0.6.0 | True | 16/16 | 1 | 1 | 0 | referrers-api (API 200)  |
| sync-dist-zotsync21 `ext/widgets=fromdist/ext/widgets` | True | 0.6.1 | True | 16/16 | 2 | 2 | 0 | referrers-api (API 200)  |
| sync-zot-zotsync `ext/catalog=ext/catalog` | True | index | True | 3/3 | 1 | 1 | 0 | referrers-api (API 200)  |
| sync-zot-zotsync `ext/catalog=ext/catalog` | True | revocations | True | 3/3 | 1 | 1 | 0 | referrers-api (API 200)  |
| sync-zot-zotsync `ext/widgets=ext/widgets` | True | 0.6.0 | True | 16/16 | 1 | 1 | 0 | referrers-api (API 200)  |
| sync-zot-zotsync `ext/widgets=ext/widgets` | True | 0.6.1 | True | 16/16 | 2 | 2 | 0 | referrers-api (API 200)  |
| sync-zot-zotsync21 `ext/catalog=ext/catalog` | True | index | True | 3/3 | 1 | 1 | 0 | referrers-api (API 200)  |
| sync-zot-zotsync21 `ext/catalog=ext/catalog` | True | revocations | True | 3/3 | 1 | 1 | 0 | referrers-api (API 200)  |
| sync-zot-zotsync21 `ext/widgets=ext/widgets` | True | 0.6.0 | True | 16/16 | 1 | 1 | 0 | referrers-api (API 200)  |
| sync-zot-zotsync21 `ext/widgets=ext/widgets` | True | 0.6.1 | True | 16/16 | 2 | 2 | 0 | referrers-api (API 200)  |

## ③ 断网验签

| 位置 | 符合预期 | 不符合预期 | 出网探测 |
|---|---|---|---|
| harbor-pull | 8 | 16 ocisign trust=key-pub1 ref=0.6.0 time=current expect=pass rc=1; ocisign trust=key-pub1 ref=0.6.1 time=current expect=pass rc=1; ocisign trust=key-pub2-pub1 ref=0.6.0 time=current expect=pass rc=1; ocisign trust=key-pub1-expired ref=0.6.0 time=none expect=pass rc=1; ocisign trust=key-pub1-window ref=0.6.0 time=current expect=pass rc=1; ocisign trust=ca ref=0.6.1 time=current expect=pass rc=1; ocisign catalog=index expect=pass rc=1; ocisign catalog=revocations expect=pass rc=1; ocisign-sg130 trust=key-pub1 ref=0.6.0 time=current expect=pass rc=1; ocisign-sg130 trust=key-pub1 ref=0.6.1 time=current expect=pass rc=1; ocisign-sg130 trust=key-pub2-pub1 ref=0.6.0 time=current expect=pass rc=1; ocisign-sg130 trust=key-pub1-expired ref=0.6.0 time=none expect=pass rc=1; ocisign-sg130 trust=key-pub1-window ref=0.6.0 time=current expect=pass rc=1; ocisign-sg130 trust=ca ref=0.6.1 time=current expect=pass rc=1; ocisign-sg130 catalog=index expect=pass rc=1; ocisign-sg130 catalog=revocations expect=pass rc=1 | egress-tuf rc=1 egress-ghcr rc=1 |
| harbor-push-dist | 8 | 16 ocisign trust=key-pub1 ref=0.6.0 time=current expect=pass rc=1; ocisign trust=key-pub1 ref=0.6.1 time=current expect=pass rc=1; ocisign trust=key-pub2-pub1 ref=0.6.0 time=current expect=pass rc=1; ocisign trust=key-pub1-expired ref=0.6.0 time=none expect=pass rc=1; ocisign trust=key-pub1-window ref=0.6.0 time=current expect=pass rc=1; ocisign trust=ca ref=0.6.1 time=current expect=pass rc=1; ocisign catalog=index expect=pass rc=1; ocisign catalog=revocations expect=pass rc=1; ocisign-sg130 trust=key-pub1 ref=0.6.0 time=current expect=pass rc=1; ocisign-sg130 trust=key-pub1 ref=0.6.1 time=current expect=pass rc=1; ocisign-sg130 trust=key-pub2-pub1 ref=0.6.0 time=current expect=pass rc=1; ocisign-sg130 trust=key-pub1-expired ref=0.6.0 time=none expect=pass rc=1; ocisign-sg130 trust=key-pub1-window ref=0.6.0 time=current expect=pass rc=1; ocisign-sg130 trust=ca ref=0.6.1 time=current expect=pass rc=1; ocisign-sg130 catalog=index expect=pass rc=1; ocisign-sg130 catalog=revocations expect=pass rc=1 | egress-tuf rc=1 egress-ghcr rc=1 |
| harbor-push-zot21 | 24 | 0  | egress-tuf rc=1 egress-ghcr rc=1 |
| mirror-dist-zot21 | 24 | 0  | egress-tuf rc=1 egress-ghcr rc=1 |
| mirror-dist | 24 | 0  | egress-tuf rc=1 egress-ghcr rc=1 |
| mirror-harbor-dist | 24 | 0  | egress-tuf rc=1 egress-ghcr rc=1 |
| mirror-harbor | 24 | 0  | egress-tuf rc=1 egress-ghcr rc=1 |
| mirror-layout-reg2 | 24 | 0  | egress-tuf rc=1 egress-ghcr rc=1 |
| mirror-layout | 24 | 0  | egress-tuf rc=1 egress-ghcr rc=1 |
| mirror-reg2 | 24 | 0  | egress-tuf rc=1 egress-ghcr rc=1 |
| mirror-zot2 | 24 | 0  | egress-tuf rc=1 egress-ghcr rc=1 |
| mirror-zot21 | 24 | 0  | egress-tuf rc=1 egress-ghcr rc=1 |
| src-zot | 24 | 0  | egress-tuf rc=1 egress-ghcr rc=1 |
| sync-dist-zotsync | 24 | 0  | egress-tuf rc=1 egress-ghcr rc=1 |
| sync-dist-zotsync21 | 24 | 0  | egress-tuf rc=1 egress-ghcr rc=1 |
| sync-zot-zotsync | 24 | 0  | egress-tuf rc=1 egress-ghcr rc=1 |
| sync-zot-zotsync21 | 24 | 0  | egress-tuf rc=1 egress-ghcr rc=1 |

## ④ Helm

- dist: pull hub by digest rc=0 show hub rc=0 pull agent by digest rc=0 show agent rc=0 pull by tag (index) rc=0
- harbor-pull: pull hub by digest rc=0 show hub rc=0 pull agent by digest rc=0 show agent rc=0 pull by tag (index) rc=0
- harbor: pull hub by digest rc=0 show hub rc=0 pull agent by digest rc=0 show agent rc=0 pull by tag (index) rc=0
- reg2: pull hub by digest rc=0 show hub rc=0 pull agent by digest rc=0 show agent rc=0 pull by tag (index) rc=0
- src-zot: pull hub by digest rc=0 show hub rc=0 pull agent by digest rc=0 show agent rc=0 pull by tag (index) rc=0
- zot21: pull hub by digest rc=0 show hub rc=0 pull agent by digest rc=0 show agent rc=0 pull by tag (index) rc=0
- zotsync: pull hub by digest rc=0 show hub rc=0 pull agent by digest rc=0 show agent rc=0 pull by tag (index) rc=0

## 代码签名用途与证书身份

| 叶证书 | 信任根 | 方式 | v1.4.0 | v1.3.0 | 错误（v1.4.0） |
|---|---|---|---|---|---|
| codesign | ca | plain | True | True |  |
| codesign | ca | eku | True | True |  |
| codesign | ca | sigstoreid | True | True |  |
| codesign | ca-sanre | plain | True | True |  |
| codesign | ca-subject | plain | True | True |  |
| codesign | ca-noint | plain | False | False | failed to verify leaf certificate: leaf certificate verification failed |
| codesign | ca | allowchain | True | True |  |
| codesign | ca-noint | allowchain | False | False | failed to verify leaf certificate: leaf certificate verification failed |
| serverauth | ca | plain | False | False | failed to verify leaf certificate: leaf certificate verification failed |
| serverauth | ca | eku | False | False | failed to verify leaf certificate: leaf certificate verification failed |
| serverauth | ca | sigstoreid | False | False | failed to verify leaf certificate: leaf certificate verification failed |
| serverauth | ca-sanre | plain | False | False | failed to verify leaf certificate: leaf certificate verification failed |
| serverauth | ca-subject | plain | False | False | failed to verify leaf certificate: leaf certificate verification failed |
| serverauth | ca-noint | plain | False | False | failed to verify leaf certificate: leaf certificate verification failed |
| serverauth | ca | allowchain | False | False | failed to verify leaf certificate: leaf certificate verification failed |
| serverauth | ca-noint | allowchain | False | False | failed to verify leaf certificate: leaf certificate verification failed |
| noeku | ca | plain | True | True |  |
| noeku | ca | eku | False | False | controller EKU check: leaf certificate lacks codeSigning (none) |
| noeku | ca | sigstoreid | True | True |  |
| noeku | ca-sanre | plain | True | True |  |
| noeku | ca-subject | plain | False | False | controller identity check: identity mismatch: subject="CN=acme noeku,O=Acme Spike" sans=[release@acme.example] |
| noeku | ca-noint | plain | False | False | failed to verify leaf certificate: leaf certificate verification failed |
| noeku | ca | allowchain | True | True |  |
| noeku | ca-noint | allowchain | False | False | failed to verify leaf certificate: leaf certificate verification failed |
| anyeku | ca | plain | True | True |  |
| anyeku | ca | eku | False | False | controller EKU check: leaf certificate lacks codeSigning (any) |
| anyeku | ca | sigstoreid | True | True |  |
| anyeku | ca-sanre | plain | True | True |  |
| anyeku | ca-subject | plain | False | False | controller identity check: identity mismatch: subject="CN=acme anyeku,O=Acme Spike" sans=[release@acme.example |
| anyeku | ca-noint | plain | False | False | failed to verify leaf certificate: leaf certificate verification failed |
| anyeku | ca | allowchain | True | True |  |
| anyeku | ca-noint | allowchain | False | False | failed to verify leaf certificate: leaf certificate verification failed |
| other | ca | plain | False | False | controller identity check: identity mismatch: subject="CN=acme other,O=Acme Spike" sans=[intern@acme.example] |
| other | ca | eku | False | False | controller identity check: identity mismatch: subject="CN=acme other,O=Acme Spike" sans=[intern@acme.example] |
| other | ca | sigstoreid | False | False | failed to verify certificate identity: no matching CertificateIdentity found, last error: expected SAN value " |
| other | ca-sanre | plain | True | True |  |
| other | ca-subject | plain | False | False | controller identity check: identity mismatch: subject="CN=acme other,O=Acme Spike" sans=[intern@acme.example] |
| other | ca-noint | plain | False | False | failed to verify leaf certificate: leaf certificate verification failed |
| other | ca | allowchain | False | False | controller identity check: identity mismatch: subject="CN=acme other,O=Acme Spike" sans=[intern@acme.example] |
| other | ca-noint | allowchain | False | False | failed to verify leaf certificate: leaf certificate verification failed |
| expired | ca | plain | False | False | failed to verify leaf certificate: leaf certificate verification failed |
| expired | ca | eku | False | False | failed to verify leaf certificate: leaf certificate verification failed |
| expired | ca | sigstoreid | False | False | failed to verify leaf certificate: leaf certificate verification failed |
| expired | ca-sanre | plain | False | False | failed to verify leaf certificate: leaf certificate verification failed |
| expired | ca-subject | plain | False | False | failed to verify leaf certificate: leaf certificate verification failed |
| expired | ca-noint | plain | False | False | failed to verify leaf certificate: leaf certificate verification failed |
| expired | ca | allowchain | False | False | failed to verify leaf certificate: leaf certificate verification failed |
| expired | ca-noint | allowchain | False | False | failed to verify leaf certificate: leaf certificate verification failed |
| dnsonly | ca | plain | False | False | failed to summarize certificate: no Subject Alternative Name found |
| dnsonly | ca | eku | False | False | failed to summarize certificate: no Subject Alternative Name found |
| dnsonly | ca | sigstoreid | False | False | failed to summarize certificate: no Subject Alternative Name found |
| dnsonly | ca-sanre | plain | False | False | failed to summarize certificate: no Subject Alternative Name found |
| dnsonly | ca-subject | plain | False | False | failed to summarize certificate: no Subject Alternative Name found |
| dnsonly | ca-noint | plain | False | False | failed to summarize certificate: no Subject Alternative Name found |
| dnsonly | ca | allowchain | False | False | failed to summarize certificate: no Subject Alternative Name found |
| dnsonly | ca-noint | allowchain | False | False | failed to summarize certificate: no Subject Alternative Name found |
| rogue | ca | plain | False | False | failed to verify leaf certificate: leaf certificate verification failed |
| rogue | ca | eku | False | False | failed to verify leaf certificate: leaf certificate verification failed |
| rogue | ca | sigstoreid | False | False | failed to verify leaf certificate: leaf certificate verification failed |
| rogue | ca-sanre | plain | False | False | failed to verify leaf certificate: leaf certificate verification failed |
| rogue | ca-subject | plain | False | False | failed to verify leaf certificate: leaf certificate verification failed |
| rogue | ca-noint | plain | False | False | failed to verify leaf certificate: leaf certificate verification failed |
| rogue | ca | allowchain | False | False | failed to verify leaf certificate: leaf certificate verification failed |
| rogue | ca-noint | allowchain | False | False | failed to verify leaf certificate: leaf certificate verification failed |
| chain | ca | plain | False | False | parse bundle: verification material cannot be X.509 certificate chain (for bundle v0.3) |
| chain | ca | eku | False | False | parse bundle: verification material cannot be X.509 certificate chain (for bundle v0.3) |
| chain | ca | sigstoreid | False | False | parse bundle: verification material cannot be X.509 certificate chain (for bundle v0.3) |
| chain | ca-sanre | plain | False | False | parse bundle: verification material cannot be X.509 certificate chain (for bundle v0.3) |
| chain | ca-subject | plain | False | False | parse bundle: verification material cannot be X.509 certificate chain (for bundle v0.3) |
| chain | ca-noint | plain | False | False | parse bundle: verification material cannot be X.509 certificate chain (for bundle v0.3) |
| chain | ca | allowchain | True | True |  |
| chain | ca-noint | allowchain | True | True |  |

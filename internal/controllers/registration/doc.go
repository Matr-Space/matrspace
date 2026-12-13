/*
Copyright 2026 The MatrSpace Authors.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

// Package registration 放注册控制器（多集群规格 MC-05；v0.3.0 计划 P1.1 后半）：
//
//   - EnrollmentReconciler：集群命名空间 matr-cluster-<名> 里 agent 的 Enrollment——凭 join token 的首次入网
//     （Initial）、凭恢复令牌的恢复（Recovery，RFC 0002 §4.6 路径二）与凭持有证明的续期（Renewal，§4.4）。令牌以
//     常数时间比对、带 resourceVersion 前置条件原子地消费（消费绑定到请求 ID、公钥与 Enrollment 的 UID，并记下上报
//     事实的摘要与当时的批准方式）、失败计数，吊销之前签出的（已消费的也一样）作废，吊销之前到达的请求不再签发；
//     消费之后的结果（Issued 或 Denied）先记在令牌上，回收后按同一名字重建的请求先验 CSR（证明持有消费记录里的
//     钥匙，没验过的不碰令牌），只在原请求已签发、证书从未被用过时才当作 agent 的重试，被拒绝过的不再受理，重建的
//     请求只有平台管理员的拒绝记在令牌上；按 Cluster 的批准方式批准（Manual 停在 AwaitingApproval 等平台
//     管理员，改成 Automatic 不追溯已在等的请求；吊销后的第一次重新入网一律人工）；只取 CSR 的公钥按签发模板签发；
//     在身份 Secret matr-agent-identity 里记签发记录（RFC 0002 §4.2 第 7–9 步）。status.message 会返回给请求方，
//     不写 hub 记下的事实（kube-system UID 只进 Warning 事件）。Enrollment 的 status 网关也能写，不当凭据：status
//     里的证书核对过才用来改正记录。完结的 Enrollment 留 1 小时；没证明过凭据就被拒的只留一分钟，集群命名空间里
//     的 Enrollment 到了给续期留余量的门槛时当场删除（集群命名空间的 Enrollment 配额由入网与续期共用）。受限档
//     v0.3.0 不提供，一律拒绝。
//   - TokenReconciler：matr-registration 里令牌 Secret 的回收——到期、失败满 5 次、被新令牌取代、Cluster 已删除、
//     吊销之前签出；已消费的等消费它的请求完结之后再删。
//   - PKIPublisher：由 matr-pki 里的根与 agent、主机、网关中间 CA 派生公开的 matr-pki-public（信任包、中间 CA
//     的证书、根证书），内容变了才升版本，版本单调递增（RFC 0002 §4.3）。
//   - GatewayCertRotator：网关的隧道客户端证书 matr-gateway-certs/matr-gateway-tunnel-tls，网关中间 CA 签发，
//     剩一半时换新（RFC 0002 §4.3 证书表）。
//
// 注册控制器是 hub 上唯一能读 agent、主机、网关中间 CA 私钥的身份；凡决定“签不签”的核对都在这里做，网关只转交
// （RFC 0002 §5.1“签名在控制器，端点在网关”）。令牌与续期证明的线格式在 internal/registration/token，网关、
// agent 与这里共用。主机的 Enrollment（matr-hosts，spec.subject.kind: Host）归主机注册控制器（计划 XK38、
// 生命周期规格 §7.2），这里只导出它要复用的 ValidateCSR 与 VerifyRenewalProof。
//
// 依赖的权限：集群级的部分写在各文件的 +kubebuilder:rbac 标记里（make generate 生成
// charts/matrspace/files/controller-manager-rules.yaml）；集群命名空间里的写（Enrollment、身份 Secret）经集群
// 控制器建的 RoleBinding matr:controller-manager 授予，matr-pki、matr-registration、matr-gateway-certs 与内核
// 命名空间里的读写按 resourceNames 逐个授予（chart 的 multicluster-rbac.yaml，多集群规格 MC-03）。所以这些
// Secret 一律不经 Manager 的缓存读（APIReader），只有 matr-registration 里的令牌 Secret 有一个只缓存该命名空间
// 的 informer（setup.go）。
//
// 设计依据：总体设计 3.2、4.4；RFC 0002 §4.2–§4.6、§5.1、§5.3、§5.5、§5.7、§16；决定 K-3、K-73、K-75；检查点 1 的
// 复核 S1–S5、S7。
package registration

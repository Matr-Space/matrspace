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

// Package assertiontest 放请求绑定 rth 的黄金测试向量，网关一侧（签发）与 agent 一侧（校验）的测试
// 共用同一份，免得两侧各算各的。只用于测试。
//
// 第一条是 RFC 0001 §6.6 正文里的例子；RFC 只给了输入，没有给摘要值，摘要值按 §6.6 的编码算出。
// TODO(RFC 0001 §6.6)：编码以 RFC 0001 §6.6 定稿文本为准；实现签发与校验时核对这些摘要值。
package assertiontest

import "matrspace.com/matrspace/internal/assertion"

// Vector 是一条测试向量：网关写在出站请求行上的目标、Content-Type 与请求体，以及期望的请求目标与 rth。
type Vector struct {
	Name string
	// Method 是请求方法。
	Method string
	// RequestURI 是网关写在出站请求行上的目标，即 agent 收到的原始请求行目标。
	RequestURI string
	// ContentType 是 Content-Type；没有时为空串。
	ContentType string
	// Body 是请求体；没有时为 nil。
	Body []byte
	// WantTarget 是去掉 agent 端点前缀之后的请求目标。
	WantTarget string
	// WantHash 是期望的 rth。
	WantHash string
}

// Binding 按向量构造 RequestBinding（请求目标取 WantTarget）。
func (v Vector) Binding() assertion.RequestBinding {
	b := assertion.RequestBinding{Method: v.Method, ContentType: v.ContentType, Target: v.WantTarget}
	if v.Body != nil {
		b.BodySHA256 = assertion.BodyDigest(v.Body)
	}
	return b
}

// Vectors 是全部测试向量。
var Vectors = []Vector{
	{
		// RFC 0001 §6.6：用户请求 /clusters/<名>/api/v1/namespaces/a/pods?limit=50，网关写出
		// /k8s/api/v1/namespaces/a/pods?limit=50。
		Name:       "RFC 0001 §6.6 的例子",
		Method:     "GET",
		RequestURI: "/k8s/api/v1/namespaces/a/pods?limit=50",
		WantTarget: "/api/v1/namespaces/a/pods?limit=50",
		WantHash:   "sha256:a44aab42a0f3d00984529cb3ef0bf2282995ac9945afcba1c72a134cfd4aae19",
	},
	{
		Name:        "带请求体的写请求",
		Method:      "POST",
		RequestURI:  "/k8s/api/v1/namespaces/a/configmaps",
		ContentType: "application/json",
		Body:        []byte(`{"kind":"ConfigMap"}`),
		WantTarget:  "/api/v1/namespaces/a/configmaps",
		WantHash:    "sha256:2675da8f5c046edae8892a0cbce4e5dbbc415044b02c2ef10d000b47eb283a70",
	},
	{
		// /query 端点去掉 /query/v1；路径保持原始编码，查询串不重排。
		Name:       "查询端点",
		Method:     "GET",
		RequestURI: "/query/v1/namespaces/shop/core/v1/pods?sort=name&page=1",
		WantTarget: "/namespaces/shop/core/v1/pods?sort=name&page=1",
		WantHash:   "sha256:a06cae28f7c64e735169151035d7ea7acc5b581fcb39b7ebbdfb64f1d26fd38f",
	},
}

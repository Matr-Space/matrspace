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

package gateway

import (
	"errors"
	"flag"
)

// TLSOptions 是业务端口的服务端证书。
//
// v0.3.0 计划 P2.1 在这一组里加机器端点要的参数：客户端证书的信任包（matr-pki-public）、入口证书的
// 热加载与隧道证书。
type TLSOptions struct {
	// TLSCertFile 与 TLSKeyFile 是服务端证书，必须给出：这个入口承载会话 cookie、API 令牌与 OAuth
	// 授权码，默认值不能是明文。
	TLSCertFile string
	TLSKeyFile  string
	// InsecureServePlaintext 为真时允许不给证书、以明文 HTTP 提供服务。只用于开发与测试，默认 false；
	// 开发环境本身也走 TLS（hack/devpki）。
	InsecureServePlaintext bool
}

func (o *TLSOptions) setDefaults() {}

func (o *TLSOptions) bindFlags(fs *flag.FlagSet) {
	fs.StringVar(&o.TLSCertFile, "tls-cert-file", o.TLSCertFile, "服务端证书（PEM），必填（除非 --insecure-serve-plaintext）")
	fs.StringVar(&o.TLSKeyFile, "tls-private-key-file", o.TLSKeyFile, "服务端证书的私钥（PEM）")
	fs.BoolVar(&o.InsecureServePlaintext, "insecure-serve-plaintext", o.InsecureServePlaintext,
		"不给证书时以明文 HTTP 提供服务。只用于开发与测试，切勿在任何共享环境使用")
}

func (o *TLSOptions) validate() error {
	if (o.TLSCertFile == "") != (o.TLSKeyFile == "") {
		return errors.New("--tls-cert-file and --tls-private-key-file must be set together")
	}
	if o.TLSCertFile == "" && !o.InsecureServePlaintext {
		return errors.New("--tls-cert-file and --tls-private-key-file are required " +
			"(use --insecure-serve-plaintext only for development)")
	}
	if o.TLSCertFile != "" && o.InsecureServePlaintext {
		return errors.New("--insecure-serve-plaintext conflicts with --tls-cert-file")
	}
	return nil
}

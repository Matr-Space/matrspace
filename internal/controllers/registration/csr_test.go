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

package registration

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/asn1"
	"encoding/pem"
	"net"
	"net/url"
	"strings"
	"testing"

	"matrspace.com/matrspace/internal/pki"
	"matrspace.com/matrspace/internal/registration/token"
)

const agentURI = "matr:agent:" + testClusterID

func TestValidateCSRAccepts(t *testing.T) {
	key := newKey(t)
	csrPEM, pubPEM := makeCSR(t, key, csrTemplate())
	if err := ValidateCSR(csrPEM, pubPEM, agentURI); err != nil {
		t.Fatalf("plain CSR: %v", err)
	}
	if err := ValidateCSR(csrPEM, pubPEM, ""); err != nil {
		t.Fatalf("plain CSR without a wanted URI: %v", err)
	}
	withURI := csrTemplate()
	withURI.URIs = []*url.URL{mustURL(t, agentURI)}
	csrPEM, pubPEM = makeCSR(t, key, withURI)
	if err := ValidateCSR(csrPEM, pubPEM, agentURI); err != nil {
		t.Fatalf("CSR with exactly the agent URI: %v", err)
	}
	// 前后的空白不算多余内容。
	if err := ValidateCSR("\n"+csrPEM+"\n\n", pubPEM+"\n", agentURI); err != nil {
		t.Fatalf("surrounding whitespace: %v", err)
	}
	// 主机注册以 matr:host:<ID> 调用。
	hostURI := pki.MachineURI(pki.KindHost, "h-1")
	withHost := csrTemplate()
	withHost.URIs = []*url.URL{mustURL(t, hostURI)}
	csrPEM, pubPEM = makeCSR(t, key, withHost)
	if err := ValidateCSR(csrPEM, pubPEM, hostURI); err != nil {
		t.Fatalf("host CSR: %v", err)
	}
}

// 多集群规格 MC-05 的 CSR 拒绝表：额外的主体备用名与扩展、别的公钥算法、公钥与 spec 不符、格式不对。
func TestValidateCSRRejects(t *testing.T) {
	key := newKey(t)
	other := newKey(t)
	_, otherPub := makeCSR(t, other, csrTemplate())
	goodCSR, goodPub := makeCSR(t, key, csrTemplate())

	withTemplate := func(mut func(*x509.CertificateRequest)) (string, string) {
		tmpl := csrTemplate()
		mut(tmpl)
		return makeCSR(t, key, tmpl)
	}
	type input struct{ csr, pub, want string }
	cases := map[string]func() input{
		"DNS name": func() input {
			c, p := withTemplate(func(r *x509.CertificateRequest) { r.DNSNames = []string{"hub.example.com"} })
			return input{c, p, agentURI}
		},
		"IP address": func() input {
			c, p := withTemplate(func(r *x509.CertificateRequest) { r.IPAddresses = []net.IP{net.IPv4(10, 0, 0, 1)} })
			return input{c, p, agentURI}
		},
		"email": func() input {
			c, p := withTemplate(func(r *x509.CertificateRequest) { r.EmailAddresses = []string{"a@example.com"} })
			return input{c, p, agentURI}
		},
		"other cluster URI": func() input {
			c, p := withTemplate(func(r *x509.CertificateRequest) {
				r.URIs = []*url.URL{mustURL(t, "matr:agent:00000000-0000-4000-8000-000000000000")}
			})
			return input{c, p, agentURI}
		},
		"gateway URI": func() input {
			c, p := withTemplate(func(r *x509.CertificateRequest) { r.URIs = []*url.URL{mustURL(t, "matr:gateway")} })
			return input{c, p, agentURI}
		},
		"two URIs": func() input {
			c, p := withTemplate(func(r *x509.CertificateRequest) {
				r.URIs = []*url.URL{mustURL(t, agentURI), mustURL(t, agentURI)}
			})
			return input{c, p, agentURI}
		},
		"URI when none wanted": func() input {
			c, p := withTemplate(func(r *x509.CertificateRequest) { r.URIs = []*url.URL{mustURL(t, agentURI)} })
			return input{c, p, ""}
		},
		"basic constraints extension": func() input {
			c, p := withTemplate(func(r *x509.CertificateRequest) {
				val, _ := asn1.Marshal(struct{ IsCA bool }{true})
				r.ExtraExtensions = []pkix.Extension{{Id: asn1.ObjectIdentifier{2, 5, 29, 19}, Critical: true, Value: val}}
			})
			return input{c, p, agentURI}
		},
		"extended key usage extension": func() input {
			c, p := withTemplate(func(r *x509.CertificateRequest) {
				val, _ := asn1.Marshal([]asn1.ObjectIdentifier{{1, 3, 6, 1, 5, 5, 7, 3, 3}})
				r.ExtraExtensions = []pkix.Extension{{Id: asn1.ObjectIdentifier{2, 5, 29, 37}, Value: val}}
			})
			return input{c, p, agentURI}
		},
		"public key differs from spec": func() input { return input{goodCSR, otherPub, agentURI} },
		"RSA key": func() input {
			rk, err := rsa.GenerateKey(rand.Reader, 2048)
			if err != nil {
				t.Fatal(err)
			}
			der, err := x509.CreateCertificateRequest(rand.Reader, csrTemplate(), rk)
			if err != nil {
				t.Fatal(err)
			}
			spki, _ := x509.MarshalPKIXPublicKey(&rk.PublicKey)
			return input{string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE REQUEST", Bytes: der})),
				string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: spki})), agentURI}
		},
		"P-384 key": func() input {
			k, _ := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
			c, p := makeCSR(t, k, csrTemplate())
			return input{c, p, agentURI}
		},
		"tampered signature": func() input {
			block, _ := pem.Decode([]byte(goodCSR))
			der := append([]byte{}, block.Bytes...)
			der[len(der)-1] ^= 0x01
			return input{string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE REQUEST", Bytes: der})), goodPub, agentURI}
		},
		"not PEM":            func() input { return input{"MIIB", goodPub, agentURI} },
		"certificate block":  func() input { return input{strings.Replace(goodCSR, "CERTIFICATE REQUEST", "CERTIFICATE", 2), goodPub, agentURI} },
		"two CSR blocks":     func() input { return input{goodCSR + goodCSR, goodPub, agentURI} },
		"trailing garbage":   func() input { return input{goodCSR + "junk", goodPub, agentURI} },
		"public key garbage": func() input { return input{goodCSR, "-----BEGIN PUBLIC KEY-----\nAAAA\n-----END PUBLIC KEY-----\n", agentURI} },
		"too long":           func() input { return input{goodCSR + strings.Repeat(" ", MaxCSRLength), goodPub, agentURI} },
		"PEM headers": func() input {
			block, _ := pem.Decode([]byte(goodCSR))
			block.Headers = map[string]string{"Proc-Type": "4,ENCRYPTED"}
			return input{string(pem.EncodeToMemory(block)), goodPub, agentURI}
		},
	}
	for name, mk := range cases {
		in := mk()
		if err := ValidateCSR(in.csr, in.pub, in.want); err == nil {
			t.Errorf("%s: ValidateCSR succeeded", name)
		}
	}
}

func TestVerifyRenewalProof(t *testing.T) {
	current, next, other := newKey(t), newKey(t), newKey(t)
	e := renewalEnrollment(t, requestID(1), current, next)
	csr, err := parseCSR(e.Spec.CSR, e.Spec.PublicKey, agentURI)
	if err != nil {
		t.Fatal(err)
	}
	pubPEM := func(k *ecdsa.PrivateKey) string {
		spki, _ := x509.MarshalPKIXPublicKey(&k.PublicKey)
		return string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: spki}))
	}
	if err := VerifyRenewalProof(pubPEM(current), csr.Raw, e.Name, e.Spec.Proof); err != nil {
		t.Fatalf("proof by the current key: %v", err)
	}
	for what, err := range map[string]error{
		"new key":          VerifyRenewalProof(pubPEM(next), csr.Raw, e.Name, e.Spec.Proof),
		"unrelated key":    VerifyRenewalProof(pubPEM(other), csr.Raw, e.Name, e.Spec.Proof),
		"other enrollment": VerifyRenewalProof(pubPEM(current), csr.Raw, e.Name+"-x", e.Spec.Proof),
		"other csr":        VerifyRenewalProof(pubPEM(current), append([]byte{0}, csr.Raw...), e.Name, e.Spec.Proof),
		"bad recorded key": VerifyRenewalProof("not a key", csr.Raw, e.Name, e.Spec.Proof),
	} {
		if err == nil {
			t.Errorf("%s: VerifyRenewalProof succeeded", what)
		}
	}
	// 证明签的是 token.ProofMessage：agent 与控制器用同一个线格式。
	if string(token.ProofMessage(csr.Raw, e.Name)) == "" {
		t.Fatal("empty proof message")
	}
}

// FuzzValidateCSR：CSR 与公钥来自 agent，是不可信输入。ValidateCSR 不 panic；接受的 CSR 一定满足签发前提：P-256、
// 没有 DNS/IP/邮箱名、URI 至多是要求的那一个、只有主体备用名扩展。
func FuzzValidateCSR(f *testing.F) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		f.Fatal(err)
	}
	csrPEM, pubPEM := makeCSR(f, key, csrTemplate())
	f.Add(csrPEM, pubPEM)
	f.Add("", "")
	f.Add("-----BEGIN CERTIFICATE REQUEST-----\nMA==\n-----END CERTIFICATE REQUEST-----\n", pubPEM)
	f.Fuzz(func(t *testing.T, csrIn, pubIn string) {
		csr, err := parseCSR(csrIn, pubIn, agentURI)
		if err != nil {
			return
		}
		pub, ok := csr.PublicKey.(*ecdsa.PublicKey)
		if !ok || pub.Curve != elliptic.P256() {
			t.Fatal("accepted a non-P-256 key")
		}
		if len(csr.DNSNames)+len(csr.IPAddresses)+len(csr.EmailAddresses) > 0 {
			t.Fatal("accepted extra names")
		}
		if len(csr.URIs) > 1 || (len(csr.URIs) == 1 && csr.URIs[0].String() != agentURI) {
			t.Fatal("accepted a foreign URI")
		}
		if err := csr.CheckSignature(); err != nil {
			t.Fatal("accepted a bad signature")
		}
	})
}

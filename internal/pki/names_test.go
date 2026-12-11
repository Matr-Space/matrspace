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

package pki

import (
	"bytes"
	"maps"
	"testing"
)

func TestCASecretNames(t *testing.T) {
	want := map[Kind][2]string{
		KindServer:  {"matr-pki-server", "matr-ca-server"},
		KindAgent:   {"matr-pki", "matr-ca-agent"},
		KindHost:    {"matr-pki", "matr-ca-host"},
		KindGateway: {"matr-pki", "matr-ca-gateway"},
		KindExt:     {"matr-pki-ext", "matr-ca-ext"},
	}
	for _, k := range Kinds {
		ns, name := CASecret(k)
		if [2]string{ns, name} != want[k] {
			t.Errorf("CASecret(%s) = %s/%s, want %s/%s", k, ns, name, want[k][0], want[k][1])
		}
	}
}

// 注册控制器从 Secret 读回中间 CA：种类、根、私钥都要对得上。
func TestCASecretDataRoundTrip(t *testing.T) {
	p := newTestPKI(t, testNow)
	for _, k := range Kinds {
		data, err := CASecretData(p.ints[k])
		if err != nil {
			t.Fatal(err)
		}
		if got := len(data); got != 3 {
			t.Fatalf("%s: %d keys", k, got)
		}
		if !bytes.Equal(data[KeyCACert], EncodeCertsPEM(p.root.Cert)) {
			t.Errorf("%s: ca.crt is not the root", k)
		}
		ca, err := CAFromSecretData(k, data)
		if err != nil {
			t.Fatalf("%s: %v", k, err)
		}
		if !ca.Cert.Equal(p.ints[k].Cert) || !keyMatches(ca.Key, ca.Cert) || ca.Kind != k {
			t.Fatalf("%s: round trip mismatch", k)
		}
	}
	agent, _ := CASecretData(p.ints[KindAgent])
	if _, err := CAFromSecretData(KindHost, agent); err == nil {
		t.Error("agent CA data read as the host CA should fail (extended key usages differ)")
	}
	if _, err := CAFromSecretData(KindServer, agent); err == nil {
		t.Error("agent CA data read as the server CA should fail")
	}
	swapped := maps.Clone(agent)
	host, _ := CASecretData(p.ints[KindHost])
	swapped[KeyTLSKey] = host[KeyTLSKey]
	if _, err := CAFromSecretData(KindAgent, swapped); err == nil {
		t.Error("a key that does not match the certificate should fail")
	}
	foreign := maps.Clone(agent)
	foreign[KeyCACert] = EncodeCertsPEM(newTestPKI(t, testNow).root.Cert)
	if _, err := CAFromSecretData(KindAgent, foreign); err == nil {
		t.Error("an intermediate that does not chain to ca.crt should fail")
	}
	if _, err := CASecretData(&CA{Kind: KindAgent, Cert: p.ints[KindAgent].Cert}); err == nil {
		t.Error("a CA without key cannot be written to a Secret")
	}

	l, err := IssueLeaf(p.ints[KindServer], IngressTemplate(mustNames(t, "hub.example.test"), Names{}), testNow)
	if err != nil {
		t.Fatal(err)
	}
	data, err := LeafSecretData(l, p.root.Cert)
	if err != nil {
		t.Fatal(err)
	}
	certs, err := ParseCertsPEM(data[KeyTLSCert])
	if err != nil || len(certs) != 2 || !certs[0].Equal(l.Cert) || !certs[1].Equal(p.ints[KindServer].Cert) {
		t.Fatal("tls.crt must be the leaf followed by the server intermediate")
	}
}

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

package token

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"strings"
	"testing"
)

func TestProofMessage(t *testing.T) {
	der := []byte("csr-der")
	sum := sha256.Sum256(der)
	want := "matr-renew\n" + hex.EncodeToString(sum[:]) + "\nprod-2-renewal-0123456789"
	if got := string(ProofMessage(der, "prod-2-renewal-0123456789")); got != want {
		t.Fatalf("ProofMessage = %q, want %q", got, want)
	}
}

func TestProofSignVerify(t *testing.T) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	other, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, name := []byte("csr-der"), "prod-2-renewal-0123456789"
	proof, err := SignProof(key, der, name)
	if err != nil {
		t.Fatal(err)
	}
	if err := VerifyProof(&key.PublicKey, der, name, proof); err != nil {
		t.Fatalf("VerifyProof of a good proof: %v", err)
	}
	sig, _ := base64.StdEncoding.DecodeString(proof)
	tampered := append([]byte{}, sig...)
	tampered[len(tampered)-1] ^= 1
	for what, tc := range map[string]struct {
		pub   *ecdsa.PublicKey
		der   []byte
		name  string
		proof string
	}{
		"other key":         {&other.PublicKey, der, name, proof},
		"other csr":         {&key.PublicKey, []byte("csr-der2"), name, proof},
		"other enrollment":  {&key.PublicKey, der, name + "x", proof},
		"tampered":          {&key.PublicKey, der, name, base64.StdEncoding.EncodeToString(tampered)},
		"empty":             {&key.PublicKey, der, name, ""},
		"not base64":        {&key.PublicKey, der, name, "!!!"},
		"url alphabet":      {&key.PublicKey, der, name, base64.URLEncoding.EncodeToString(sig) + "-_"},
		"unpadded":          {&key.PublicKey, der, name, strings.TrimRight(proof, "=") + "A"},
		"too long":          {&key.PublicKey, der, name, strings.Repeat("A", MaxProofLength+4)},
		"raw r||s encoding": {&key.PublicKey, der, name, base64.StdEncoding.EncodeToString(make([]byte, 64))},
	} {
		err := VerifyProof(tc.pub, tc.der, tc.name, tc.proof)
		if err == nil {
			t.Errorf("%s: VerifyProof succeeded", what)
			continue
		}
		if !errors.Is(err, ErrProofInvalid) {
			t.Errorf("%s: error %v does not wrap ErrProofInvalid", what, err)
		}
	}
	p384, _ := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	if err := VerifyProof(&p384.PublicKey, der, name, proof); err == nil {
		t.Error("VerifyProof accepted a P-384 key")
	}
	if _, err := SignProof(p384, der, name); err == nil {
		t.Error("SignProof accepted a P-384 key")
	}
	rsaKey, _ := rsa.GenerateKey(rand.Reader, 2048)
	if _, err := SignProof(rsaKey, der, name); err == nil {
		t.Error("SignProof accepted an RSA key")
	}
	if err := VerifyProof(nil, der, name, proof); err == nil {
		t.Error("VerifyProof accepted a nil key")
	}
}

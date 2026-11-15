// Package keys 是网关的密钥环（RFC 0001 §7.2、§7.4）：每种用途一个环，环里若干把密钥，各带状态。
//
// 生产实现由 informer 读 matr-keys 里的 Secret；原型由测试进程生成，写成一个文件交给各副本进程读取，
// 与“各副本读同一个 Secret”等价。签名一律经 crypto.Signer 接口，库拿不到私钥（验证 ④）。
package keys

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"sync"
	"sync/atomic"

	jose "github.com/go-jose/go-jose/v4"
)

// State 是密钥的状态。
type State string

const (
	Standby State = "standby" // 已发布公钥，不用来签名
	Active  State = "active"  // 在用
	Retired State = "retired" // 只验证，不签名
)

// Key 是一把 ES256 密钥。
type Key struct {
	ID     string
	State  State
	Signer crypto.Signer // 一律是 *Remote：私钥不交给库
	Public *ecdsa.PublicKey
	priv   *ecdsa.PrivateKey
}

// Ring 是一种用途的密钥环。
type Ring struct {
	Purpose string
	mu      sync.RWMutex
	keys    []*Key
}

// NewRing 新建一个环，带一把在用的密钥。
func NewRing(purpose string) *Ring {
	r := &Ring{Purpose: purpose}
	r.Add(Active)
	return r
}

func newKey(purpose string, st State, priv *ecdsa.PrivateKey) *Key {
	der, _ := x509.MarshalPKIXPublicKey(&priv.PublicKey)
	sum := sha256.Sum256(der)
	return &Key{
		ID: purpose + "-" + hex.EncodeToString(sum[:6]), State: st,
		Signer: &Remote{priv: priv}, Public: &priv.PublicKey, priv: priv,
	}
}

// Add 生成一把新密钥。状态为在用时，原来在用的改为已退役。
func (r *Ring) Add(st State) *Key {
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		panic(err)
	}
	k := newKey(r.Purpose, st, priv)
	r.mu.Lock()
	defer r.mu.Unlock()
	if st == Active {
		for _, o := range r.keys {
			if o.State == Active {
				o.State = Retired
			}
		}
	}
	r.keys = append(r.keys, k)
	return k
}

// Promote 把一把密钥改为在用，原来在用的改为已退役。
func (r *Ring) Promote(id string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	var found *Key
	for _, k := range r.keys {
		if k.ID == id {
			found = k
		}
	}
	if found == nil {
		return fmt.Errorf("key %s not found", id)
	}
	for _, k := range r.keys {
		if k.State == Active {
			k.State = Retired
		}
	}
	found.State = Active
	return nil
}

// Delete 删除一把密钥（紧急轮换）。
func (r *Ring) Delete(id string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := r.keys[:0]
	for _, k := range r.keys {
		if k.ID != id {
			out = append(out, k)
		}
	}
	r.keys = out
}

// Active 返回在用的密钥。
func (r *Ring) Active() *Key {
	r.mu.RLock()
	defer r.mu.RUnlock()
	for _, k := range r.keys {
		if k.State == Active {
			return k
		}
	}
	return nil
}

// Lookup 按 kid 找密钥（三种状态都算）。
func (r *Ring) Lookup(kid string) *Key {
	r.mu.RLock()
	defer r.mu.RUnlock()
	for _, k := range r.keys {
		if k.ID == kid {
			return k
		}
	}
	return nil
}

// Keys 返回全部密钥的快照。
func (r *Ring) Keys() []*Key {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return append([]*Key(nil), r.keys...)
}

// JWKS 返回公钥集：待用、在用、已退役的公钥全部发布。
func (r *Ring) JWKS() jose.JSONWebKeySet {
	set := jose.JSONWebKeySet{}
	for _, k := range r.Keys() {
		set.Keys = append(set.Keys, jose.JSONWebKey{Key: k.Public, KeyID: k.ID, Algorithm: string(jose.ES256), Use: "sig"})
	}
	return set
}

// Remote 是“外部签名”的替身：调用方只拿到 crypto.Signer，拿不到私钥。Calls 记录签名次数。
type Remote struct {
	priv  *ecdsa.PrivateKey
	Calls atomic.Int64
}

// Public 实现 crypto.Signer。
func (r *Remote) Public() crypto.PublicKey { return &r.priv.PublicKey }

// Sign 实现 crypto.Signer（ASN.1 DER 格式的 ECDSA 签名）。
func (r *Remote) Sign(rnd io.Reader, digest []byte, opts crypto.SignerOpts) ([]byte, error) {
	r.Calls.Add(1)
	return r.priv.Sign(rnd, digest, opts)
}

// Set 是按用途分开的全部密钥（RFC 0001 §7.1，取与选库相关的几种）。
type Set struct {
	OIDC, Assertion, Direct, Ext *Ring
	// Workload 是“成员集群 ServiceAccount 签发方”的替身，用来签助手的工作负载令牌（RFC 0001 §6.5 第 3 步）。
	// 它不是平台的密钥用途。
	Workload *Ring
	// Session 是浏览器会话 cookie 的认证加密密钥（对称，RFC 0001 §6.2）。
	Session []byte
	// AuthReq 是授权服务器库要的对称密钥，两个原型都用，各副本必须相同（RFC 0001 §7.1 的八种用途之外）：
	//   - zitadel：作 op.Config.CryptoKey（库用它加密授权码，code 即加密后的授权请求 ID），适配层另用它加密进行中的授权请求；
	//   - authelia：取 SHA-256 作 oauth2.Config.GlobalSecret（库的 HMAC 策略签授权码；DPoP nonce、设备授权用户码也用它）。
	AuthReq []byte
}

// NewSet 新建全部密钥。
func NewSet() *Set {
	return &Set{
		OIDC: NewRing("oidc"), Assertion: NewRing("assertion"), Direct: NewRing("direct"), Ext: NewRing("ext"),
		Workload: NewRing("workload"),
		Session:  randBytes(32), AuthReq: randBytes(32),
	}
}

func randBytes(n int) []byte {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return b
}

// ---- 序列化：测试进程写文件，副本进程读文件 ----

type fileKey struct {
	ID    string `json:"id"`
	State State  `json:"state"`
	DER   []byte `json:"der"`
}

type fileSet struct {
	Rings   map[string][]fileKey `json:"rings"`
	Session []byte               `json:"session"`
	AuthReq []byte               `json:"authreq"`
}

func (s *Set) rings() map[string]*Ring {
	return map[string]*Ring{"oidc": s.OIDC, "assertion": s.Assertion, "direct": s.Direct, "ext": s.Ext, "workload": s.Workload}
}

// Save 把全部密钥写进文件（含私钥，只用于本地原型）。
func (s *Set) Save(path string) error {
	fs := fileSet{Rings: map[string][]fileKey{}, Session: s.Session, AuthReq: s.AuthReq}
	for name, r := range s.rings() {
		for _, k := range r.Keys() {
			der, err := x509.MarshalECPrivateKey(k.priv)
			if err != nil {
				return err
			}
			fs.Rings[name] = append(fs.Rings[name], fileKey{ID: k.ID, State: k.State, DER: der})
		}
	}
	b, err := json.Marshal(fs)
	if err != nil {
		return err
	}
	return os.WriteFile(path, b, 0o600)
}

// Load 从文件读出全部密钥。
func Load(path string) (*Set, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	fs := fileSet{}
	if err := json.Unmarshal(b, &fs); err != nil {
		return nil, err
	}
	s := &Set{Session: fs.Session, AuthReq: fs.AuthReq}
	mk := func(name string) (*Ring, error) {
		r := &Ring{Purpose: name}
		for _, fk := range fs.Rings[name] {
			priv, err := x509.ParseECPrivateKey(fk.DER)
			if err != nil {
				return nil, err
			}
			k := newKey(name, fk.State, priv)
			k.ID = fk.ID
			r.keys = append(r.keys, k)
		}
		return r, nil
	}
	var err2 error
	for name, dst := range map[string]**Ring{"oidc": &s.OIDC, "assertion": &s.Assertion, "direct": &s.Direct, "ext": &s.Ext, "workload": &s.Workload} {
		if *dst, err2 = mk(name); err2 != nil {
			return nil, err2
		}
	}
	return s, nil
}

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
	"archive/tar"
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"time"
)

// archivePrefix 是 PKI 归档的文件名前缀：pki-archive-<UTC 时刻>.tar。
const archivePrefix = "pki-archive-"

// maxArchiveMember 是读回归档时单个成员的上限：根与中间 CA 的 PEM 只有几 KiB。
const maxArchiveMember = 1 << 20

// WriteArchive 把 dir 里的根 CA 与中间 CA（证书与私钥，有什么写什么）打成一个 tar 写进 archiveDir
// （RFC 0002 §4.7 的 PKI 归档；多集群规格 MC-02）。archiveDir 里已有内容完全相同的归档时不再写，返回空串；
// 否则返回新归档的路径。归档与目录都只有属主可读写（0600、0700）。
//
// v0.3.0 只落盘：归档的加密与外送归备份规格（总体设计 4.6）。服务端证书不进归档，它们随时可以重签。
func WriteArchive(dir, archiveDir string, now time.Time) (string, error) {
	members, err := archiveMembers(dir)
	if err != nil {
		return "", err
	}
	return writeArchiveMembers(members, archiveDir, now)
}

// WriteArchiveWithRootKey 同 WriteArchive，根私钥取自 rootKeyPEM 而不是 dir（pki import：根私钥离线保管，
// 不在目录里）。私钥只从内存写进归档，不在任何地方另落一份明文；它必须与 dir 里的 ca.crt 成对。
func WriteArchiveWithRootKey(dir, archiveDir string, rootKeyPEM []byte, now time.Time) (string, error) {
	members, err := archiveMembers(dir)
	if err != nil {
		return "", err
	}
	key, err := ParseKeyPEM(rootKeyPEM)
	if err != nil {
		return "", fmt.Errorf("root private key: %w", err)
	}
	root, err := parseOneCert(filepath.Join(dir, RootCertFile), members[RootCertFile])
	if err != nil {
		return "", err
	}
	if !keyMatches(key, root) {
		return "", fmt.Errorf("the root private key does not match %s", filepath.Join(dir, RootCertFile))
	}
	members[RootKeyFile] = rootKeyPEM
	return writeArchiveMembers(members, archiveDir, now)
}

// archiveMembers 读出 dir 里要进归档的文件：根与五个中间 CA 的证书与私钥，缺的跳过，但必须有根证书。
func archiveMembers(dir string) (map[string][]byte, error) {
	members := map[string][]byte{}
	names := []string{RootCertFile, RootKeyFile}
	for _, k := range Kinds {
		names = append(names, IntermediateCertFile(k), IntermediateKeyFile(k))
	}
	for _, n := range names {
		data, err := os.ReadFile(filepath.Join(dir, n))
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		members[n] = data
	}
	if _, ok := members[RootCertFile]; !ok {
		return nil, fmt.Errorf("%s has no %s to archive", dir, RootCertFile)
	}
	return members, nil
}

// writeArchiveMembers 把 members 写成 archiveDir 里的一个新归档；已有内容完全相同的归档时不写，返回空串。
func writeArchiveMembers(members map[string][]byte, archiveDir string, now time.Time) (string, error) {
	if err := os.MkdirAll(archiveDir, dirMode); err != nil {
		return "", err
	}
	existing, err := filepath.Glob(filepath.Join(archiveDir, archivePrefix+"*.tar"))
	if err != nil {
		return "", err
	}
	for _, p := range existing {
		got, err := readArchive(p)
		if err != nil {
			continue // 读不出的旧归档不当作相同，照写新的
		}
		if maps.EqualFunc(got, members, bytes.Equal) {
			return "", nil
		}
	}

	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	for _, n := range slices.Sorted(maps.Keys(members)) {
		hdr := &tar.Header{Name: n, Mode: 0o600, Size: int64(len(members[n])), ModTime: now.UTC(), Typeflag: tar.TypeReg}
		if err := tw.WriteHeader(hdr); err != nil {
			return "", err
		}
		if _, err := tw.Write(members[n]); err != nil {
			return "", err
		}
	}
	if err := tw.Close(); err != nil {
		return "", err
	}
	base := archivePrefix + now.UTC().Format("20060102T150405Z")
	path := filepath.Join(archiveDir, base+".tar")
	for i := 1; ; i++ {
		if _, err := os.Lstat(path); errors.Is(err, fs.ErrNotExist) {
			break
		}
		path = filepath.Join(archiveDir, fmt.Sprintf("%s-%d.tar", base, i))
	}
	if err := writeFileAtomic(path, buf.Bytes(), 0o600); err != nil {
		return "", err
	}
	return path, nil
}

// readArchive 读回一个归档的成员。
func readArchive(path string) (map[string][]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	out := map[string][]byte{}
	tr := tar.NewReader(f)
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return out, nil
		}
		if err != nil {
			return nil, err
		}
		if hdr.Typeflag != tar.TypeReg || hdr.Size > maxArchiveMember {
			return nil, fmt.Errorf("unexpected member %q in %s", hdr.Name, path)
		}
		data, err := io.ReadAll(io.LimitReader(tr, maxArchiveMember))
		if err != nil {
			return nil, err
		}
		out[hdr.Name] = data
	}
}

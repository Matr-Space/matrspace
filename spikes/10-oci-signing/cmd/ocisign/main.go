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

// ocisign 是验证 10 的原型命令：构建扩展包、镜像（`matrctl ext mirror` 最小形态）、检查与离线验签。
// 签名本身用 cosign v3.1.4 命令行完成（RFC 0003 §4.1：发布者用与 cosign v3 相同的库）。
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"strings"
	"time"

	ocispec "github.com/opencontainers/image-spec/specs-go/v1"

	"spike.local/ocisign/internal/oci"
)

func usage() {
	fmt.Fprintln(os.Stderr, `usage: ocisign <build|sign|mirror|compare|inspect|verify|tags|tagspage|pki> [flags]`)
	os.Exit(2)
}

func endpointFlags(fs *flag.FlagSet, prefix string) (*string, *string) {
	reg := fs.String(prefix+"reg", "", "registry host:port")
	lay := fs.String(prefix+"layout", "", "OCI layout directory (one sub-directory per repository)")
	return reg, lay
}

func ep(reg, lay string) oci.Endpoint {
	if reg == "" && lay == "" {
		fmt.Fprintln(os.Stderr, "need -reg or -layout")
		os.Exit(2)
	}
	return oci.EndpointFromEnv(reg, lay)
}

func printJSON(v any) {
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	_ = enc.Encode(v)
}

func die(err error) {
	fmt.Fprintln(os.Stderr, "error:", err)
	os.Exit(1)
}

func main() {
	if len(os.Args) < 2 {
		usage()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	args := os.Args[2:]
	switch os.Args[1] {
	case "build":
		fs := flag.NewFlagSet("build", flag.ExitOnError)
		reg, lay := endpointFlags(fs, "")
		prefix := fs.String("prefix", "ext", "catalog prefix")
		name := fs.String("name", "widgets", "extension name")
		versions := fs.String("versions", "0.6.0,0.6.1", "versions to build")
		agentChart := fs.String("agent-chart-name", "", "agent chart name (default <name>-agent)")
		gen := fs.Int64("generation", 1, "catalog generation")
		_ = fs.Parse(args)
		e := ep(*reg, *lay)
		repo := *prefix + "/" + *name
		t, _, err := e.Repo(repo)
		if err != nil {
			die(err)
		}
		entry := oci.CatalogEntry{Name: *name, Repository: repo, Versions: map[string]string{}}
		out := map[string]any{}
		for _, v := range strings.Split(*versions, ",") {
			d, err := oci.BuildExtension(ctx, t, oci.BuildOptions{Name: *name, Version: v, AgentChartName: *agentChart,
				Images: []string{"registry.example.com/acme/widgets-controller:" + v}})
			if err != nil {
				die(err)
			}
			entry.Versions[v] = d.Digest.String()
			out[repo+":"+v] = d
		}
		ct, _, err := e.Repo(*prefix + "/catalog")
		if err != nil {
			die(err)
		}
		now := time.Now().UTC().Truncate(time.Second)
		vs := strings.Split(*versions, ",")
		first := vs[0]
		ci := oci.CatalogIndex{Generation: *gen, GeneratedAt: now, Extensions: []oci.CatalogEntry{entry},
			Revoked: []oci.Revocation{{Name: *name, Version: first, Digest: entry.Versions[first], Reason: "spike: superseded", Action: "Warn"}}}
		rl := oci.RevocationList{Generation: *gen, GeneratedAt: now,
			Revoked: []oci.Revocation{{Name: *name, Version: first, Digest: entry.Versions[first], Reason: "spike: test revocation", Action: "Disable"}}}
		d1, d2, err := oci.BuildCatalog(ctx, ct, ci, rl)
		if err != nil {
			die(err)
		}
		out[*prefix+"/catalog:index"] = d1
		out[*prefix+"/catalog:revocations"] = d2
		printJSON(out)

	case "mirror":
		fs := flag.NewFlagSet("mirror", flag.ExitOnError)
		sreg, slay := endpointFlags(fs, "src-")
		dreg, dlay := endpointFlags(fs, "dst-")
		repos := fs.String("repos", "", "comma separated src=dst repository pairs")
		tags := fs.String("tags", "", "only these tags (default: all except fallback tags)")
		_ = fs.Parse(args)
		src, dst := ep(*sreg, *slay), ep(*dreg, *dlay)
		var only []string
		if *tags != "" {
			only = strings.Split(*tags, ",")
		}
		var reps []oci.MirrorReport
		for _, pair := range strings.Split(*repos, ",") {
			s, d, ok := strings.Cut(pair, "=")
			if !ok {
				d = s
			}
			rep, err := oci.Mirror(ctx, src, dst, s, d, only, os.Stderr)
			reps = append(reps, rep)
			if err != nil {
				printJSON(reps)
				die(err)
			}
		}
		printJSON(reps)

	case "sign":
		fs := flag.NewFlagSet("sign", flag.ExitOnError)
		reg, lay := endpointFlags(fs, "")
		repo := fs.String("repo", "", "repository")
		ref := fs.String("ref", "", "tag or digest")
		key := fs.String("key", "", "PKCS#8 private key")
		cert := fs.String("cert", "", "leaf certificate (private CA); empty = key-only bundle")
		chain := fs.String("chain", "", "intermediate certificates to put into the bundle")
		_ = fs.Parse(args)
		d, _, err := oci.SignIndex(ctx, ep(*reg, *lay), *repo, *ref, oci.SignOptions{Key: *key, Cert: *cert, Chain: *chain})
		if err != nil {
			die(err)
		}
		printJSON(d)

	case "compare":
		fs := flag.NewFlagSet("compare", flag.ExitOnError)
		sreg, slay := endpointFlags(fs, "src-")
		dreg, dlay := endpointFlags(fs, "dst-")
		repos := fs.String("repos", "", "comma separated src=dst repository pairs")
		tags := fs.String("tags", "", "comma separated tags")
		_ = fs.Parse(args)
		src, dst := ep(*sreg, *slay), ep(*dreg, *dlay)
		out := map[string]any{}
		allOK := true
		for _, pair := range strings.Split(*repos, ",") {
			s, d, ok := strings.Cut(pair, "=")
			if !ok {
				d = s
			}
			tl := strings.Split(*tags, ",")
			if *tags == "" {
				st, _, err := src.Repo(s)
				if err != nil {
					die(err)
				}
				all, err := oci.Tags(ctx, st)
				if err != nil {
					die(err)
				}
				tl = nil
				for _, t := range all {
					if !oci.FallbackTagRE.MatchString(t) {
						tl = append(tl, t)
					}
				}
			}
			res, err := oci.Compare(ctx, src, dst, s, d, tl)
			if err != nil {
				die(err)
			}
			for _, r := range res {
				allOK = allOK && r.OK
			}
			out[pair] = res
		}
		out["allOK"] = allOK
		printJSON(out)
		if !allOK {
			os.Exit(1)
		}

	case "tagspage":
		fs := flag.NewFlagSet("tagspage", flag.ExitOnError)
		reg, lay := endpointFlags(fs, "")
		repo := fs.String("repo", "", "repository")
		n := fs.Int("n", 1, "page size")
		_ = fs.Parse(args)
		pages, err := ep(*reg, *lay).TagsPaged(ctx, *repo, *n)
		printJSON(map[string]any{"pages": pages, "error": fmt.Sprint(err)})
		if err != nil {
			os.Exit(1)
		}

	case "tags":
		fs := flag.NewFlagSet("tags", flag.ExitOnError)
		reg, lay := endpointFlags(fs, "")
		repo := fs.String("repo", "", "repository")
		_ = fs.Parse(args)
		t, _, err := ep(*reg, *lay).Repo(*repo)
		if err != nil {
			die(err)
		}
		tags, err := oci.Tags(ctx, t)
		if err != nil {
			die(err)
		}
		printJSON(tags)

	case "inspect":
		fs := flag.NewFlagSet("inspect", flag.ExitOnError)
		reg, lay := endpointFlags(fs, "")
		repo := fs.String("repo", "", "repository")
		ref := fs.String("ref", "", "tag or digest")
		_ = fs.Parse(args)
		e := ep(*reg, *lay)
		t, _, err := e.Repo(*repo)
		if err != nil {
			die(err)
		}
		desc, err := t.Resolve(ctx, *ref)
		if err != nil {
			die(err)
		}
		raw, err := oci.FetchJSON(ctx, t, desc, nil)
		if err != nil {
			die(err)
		}
		rr, err := e.Discover(ctx, *repo, desc)
		if err != nil {
			die(err)
		}
		tags, _ := oci.Tags(ctx, t)
		printJSON(map[string]any{"descriptor": desc, "manifest": json.RawMessage(raw), "referrers": rr, "source": rr.Source(), "tags": tags})

	case "verify":
		fs := flag.NewFlagSet("verify", flag.ExitOnError)
		reg, lay := endpointFlags(fs, "")
		repo := fs.String("repo", "", "repository")
		ref := fs.String("ref", "", "tag or digest")
		trust := fs.String("trust", "", "TrustRoot yaml")
		tm := fs.String("time", "current", "current | none")
		idm := fs.String("identity-mode", "controller", "controller | sigstore")
		eku := fs.Bool("controller-eku", false, "controller checks codeSigning EKU after sigstore-go")
		allowChain := fs.Bool("allow-chain", false, "parse bundles with bundle.AllowCertificateChain()")
		expect := fs.String("expect", "pass", "pass | fail (exit code reflects whether the expectation held)")
		_ = fs.Parse(args)
		tr, err := oci.LoadTrustRoot(*trust)
		if err != nil {
			die(err)
		}
		res, err := oci.VerifyIndex(ctx, ep(*reg, *lay), *repo, *ref, tr, oci.VerifyOptions{Time: *tm, IdentityMode: *idm, ControllerEKU: *eku, AllowChain: *allowChain})
		if err != nil {
			printJSON(res)
			die(err)
		}
		printJSON(res)
		pass := res.Verified && res.ChildrenOK
		if (*expect == "pass") != pass {
			fmt.Fprintf(os.Stderr, "UNEXPECTED: expect=%s verified=%v childrenOK=%v\n", *expect, res.Verified, res.ChildrenOK)
			os.Exit(1)
		}

	case "pki":
		fs := flag.NewFlagSet("pki", flag.ExitOnError)
		out := fs.String("out", "pki", "output dir")
		_ = fs.Parse(args)
		if err := oci.GeneratePKI(*out); err != nil {
			die(err)
		}
	default:
		usage()
	}
	_ = ocispec.MediaTypeImageIndex
}
